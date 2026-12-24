package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"stele/internal/guard"
	"stele/internal/store"
)

// 单条记忆的体积分档（只报告，不阻止写入）。
// 成本不是磁盘而是 cat 时的上下文占用：中文 8KB 已接近 3k token。
const (
	warnMemoryBytes = 8 * 1024
	hugeMemoryBytes = 32 * 1024
)

type doctorIssue struct {
	Scope    string `json:"scope"`
	File     string `json:"file"`
	Kind     string `json:"kind"`
	Detail   string `json:"detail"`
	Advisory bool   `json:"advisory,omitempty"`
}

// advisoryKinds 是提示级问题：值得看一眼，但不该让 CI 或脚本把仓库判为不健康。
var advisoryKinds = map[string]bool{
	"no_when":          true, // 降级值仍可检索
	"large":            true, // 8KB 一档，只是成本提示
	"bad_name":         true, // 空格提示，明说「无需处理」
	"when_not_trigger": true,
	// 跨仓库/跨作用域的同名条目是受支持的状态（DESIGN §5）：读会要求消歧、
	// 写必须显式指定作用域，数据本身没坏。多仓库装机下它们必然出现，
	// 算阻断会让 doctor 对健康装机恒 exit 1，健康检查就失去区分能力。
	"cross_scope_dup": true,
	// 别的仓库的记忆目录：只要当前仓库的目录没问题，别人的目录不是健康问题。
	"orphan_project": true,
	// 读不动的记忆文件与目录：体检没覆盖到它们（密钥扫描也扫不到），
	// 但这不是「记忆坏了」——报出来让人修权限即可，不该让 doctor 恒红。
	"unreadable":     true,
	"dir_unreadable": true,
	"diverged_trash": true, // 目标还在但残留内容不同：先 diff 再决定，不阻断健康检查
	// 目录权限过宽（本机其他用户可读）：写操作会把已存在的目录收紧回 0700，
	// 这里报出来让人知道该 chmod；但数据本身没坏，不该让体检恒红。
	"dir_perm": true,
}

func (c *ctx) runDoctor(argv []string) int {
	p, err := parseFlags(flagSpec{"scope": true, "json": false}, argv)
	if err != nil {
		return c.usage("%v", err)
	}
	if len(p.pos) > 0 {
		return c.usage("doctor 不接受位置参数（收到了 %q）", strings.Join(p.pos, " "))
	}
	scopes, err := c.scopesFor(p.str("scope", "all"))
	c.noteNoProject()
	if err != nil {
		if errors.Is(err, errBadScope) {
			return c.usage("%v", err)
		}
		return c.fail("%v", err)
	}

	issues := make([]doctorIssue, 0)
	for _, sc := range scopes {
		items, err := c.checkScope(sc)
		if err != nil {
			return c.fail("%v", err)
		}
		issues = append(issues, items...)
	}

	issues = append(issues, c.crossScopeDuplicates(scopes)...)
	issues = append(issues, c.orphanProjects()...)

	blockingCount := 0
	for _, it := range issues {
		if !advisoryKinds[it.Kind] {
			blockingCount++
		}
	}
	for i := range issues {
		issues[i].Advisory = advisoryKinds[issues[i].Kind]
	}

	if p.boolean("json") {
		// 退出码不能随输出格式变化（ADR 0005）：文本模式有问题返回 1，json 一样。
		if code := c.writeJSON(map[string]any{"ok": blockingCount == 0, "issues": issues}); code != 0 {
			return code
		}
		if blockingCount > 0 {
			return 1
		}
		return 0
	}
	for _, item := range issues {
		line := fmt.Sprintf("%s/%s: %s", item.Scope, item.File, item.Detail)
		if filepath.IsAbs(item.File) {
			// 目录读不了时 File 是绝对路径，拼成 global//tmp/... 不好看也没意义。
			line = fmt.Sprintf("%s: %s", item.File, item.Detail)
		}
		// 整行转义：文件名、标题都来自用户写的内容，可能带 ANSI 序列。
		fmt.Fprintln(c.out, displayName(line))
	}
	if len(issues) == 0 {
		fmt.Fprintln(c.out, "记忆目录健康")
		return 0
	}
	var blocking, advisory int
	for _, it := range issues {
		if advisoryKinds[it.Kind] {
			advisory++
		} else {
			blocking++
		}
	}
	if advisory > 0 {
		fmt.Fprintf(c.out, "提示 %d 条；", advisory)
	}
	fmt.Fprintf(c.out, "问题 %d 条\n", blocking)
	if blocking > 0 {
		return 1
	}
	return 0
}

// parentIsNotDir 判断记忆目录的上级路径是否存在但不是目录。
// 这时 stat 记忆目录本身会失败，且错误常常被映射成「不存在」（Windows 上尤其如此）。
func parentIsNotDir(dir string) bool {
	parent := filepath.Dir(dir)
	fi, err := os.Stat(parent)
	if err != nil {
		return false
	}
	return !fi.IsDir()
}

// checkScope 只读地检查一个作用域：不落盘、不加锁、不改任何东西。
func (c *ctx) checkScope(sc *store.Scope) ([]doctorIssue, error) {
	issues := make([]doctorIssue, 0)
	report := func(file, kind, detail string) {
		issues = append(issues, doctorIssue{Scope: string(sc.Kind), File: file, Kind: kind, Detail: detail})
	}

	if fi, err := os.Stat(sc.Dir); err != nil {
		// 目录读不了（权限不足、路径不是目录等）不是「目录不存在」——此前一律
		// 当成没有记忆目录，体检报「记忆目录健康」，实际上一条都没扫。
		switch {
		case !os.IsNotExist(err):
			report(sc.Dir, "dir_unreadable", fmt.Sprintf("记忆目录读不了：%v（这一范围没被体检覆盖）", err))
		case parentIsNotDir(sc.Dir):
			// Windows 上 stat("<普通文件>/global") 报的是 ERROR_PATH_NOT_FOUND，
			// Go 把它映射成 ErrNotExist——只看错误码会漏掉「上级路径不是目录」
			// 这种真实故障（父路径存在但不是目录）。
			report(sc.Dir, "dir_unreadable", "记忆目录读不了：上级路径不是目录（这一范围没被体检覆盖）")
		}
		return issues, nil
	} else if !fi.IsDir() {
		report(sc.Dir, "dir_unreadable", "记忆目录路径不是目录")
		return issues, nil
	} else if store.PermIsPOSIX && fi.Mode().Perm()&0o077 != 0 {
		// SECURITY/DESIGN 承诺记忆目录是 0700；与 tightenDirMode 共用同一平台判断。
		report(sc.Dir, "dir_perm", fmt.Sprintf("目录权限过宽（%04o）：本机其他用户可读；建议 chmod 700 %s（下次写入也会自动收紧）",
			fi.Mode().Perm(), sc.Dir))
	}
	res, err := sc.ListDetailed()
	if err != nil {
		// 目录读不了（权限掉了、信任坏了）不能让体检整体失败：其它作用域
		// 还没查，提示级报出来才算「体检做完了」。
		report(sc.Dir, "dir_unreadable", fmt.Sprintf("记忆目录读不了：%v（这一范围没被体检覆盖）", err))
		return issues, nil
	}
	entries := res.Entries
	// 锁文件必须与真跑同口径：stele 的写入只接受普通文件锁，且不跟随软链。
	// 这里用 Lstat 而不是 Stat，否则指向普通文件的软链会被误判为健康。
	// bad_lock 不在 advisoryKinds，按阻断级处理：锁异常会让这一作用域的写入全部失败。
	lockPath := filepath.Join(sc.Dir, store.LockFileName)
	if lfi, lerr := os.Lstat(lockPath); lerr != nil {
		if !os.IsNotExist(lerr) {
			report(store.LockFileName, "bad_lock", fmt.Sprintf("无法检查锁文件：%v；stele 取锁前无法确认它是常规文件，先修好这一路径的权限或形态再写入", lerr))
		}
	} else if !lfi.Mode().IsRegular() {
		report(store.LockFileName, "bad_lock", fmt.Sprintf("锁文件不是常规文件（%s）：stele 会拒绝取锁，这一范围的写入都会失败；先确认没有正在进行的写入，再移走或删除（%s）", lfi.Mode(), lockRemediation(lockPath, lfi.IsDir())))
	}

	// 读不动的文件：内容没被体检覆盖（密钥扫描也扫不到），要报出来。
	for _, name := range res.Unreadable {
		report(name, "unreadable", "记忆文件读不动（权限或内容损坏）；它的内容没被体检覆盖，先修好权限再体检")
	}

	// 保留名与改名残留不会被 List 收录，这里单独点出来。
	if dirents, derr := os.ReadDir(sc.Dir); derr == nil {
		for _, de := range dirents {
			if de.IsDir() {
				continue
			}
			// 与 stele clean 同口径：只有普通文件才算改名/原子写残留。软链、FIFO 这些
			// 不是 stele 的中间态，clean 不会动它们——报了又说「clean 会清掉」就是假话。
			if !de.Type().IsRegular() {
				continue
			}
			if strings.HasPrefix(de.Name(), store.TrashPrefix) {
				if store.IsOrphanTrash(sc.Dir, de.Name()) {
					// 改名先移走旧文件、再写新文件；这中间被强杀时，这份 trash 就是
					// 该记忆唯一的一份内容。删掉就真没了，必须点名让人先救。
					report(de.Name(), "orphan_trash", "改名中断，且目标记忆已不存在：这可能是它唯一的一份内容；先把它 mv 回原文件名确认，确认不要了再用 stele clean --force 删（默认不删这类）")
					continue
				}
				if store.IsDivergedTrash(sc.Dir, de.Name()) {
					report(de.Name(), "diverged_trash", "改名中断，残留内容与当前记忆不同（可能是未合并的旧版本），或读不出来（权限/形态异常）；内容不同时先 diff 确认，确认不要了再用 stele clean --force 删（默认不删这类）")
					continue
				}
				report(de.Name(), "unfinished_rename", "改名中断留下的残留文件；确认无正在进行的写入后可删（stele clean 会清掉它们）")
				continue
			}
			if strings.HasPrefix(de.Name(), store.TmpPrefix) {
				report(de.Name(), "unfinished_write", "原子写中断留下的临时文件；确认无正在进行的写入后可删（stele clean 会清掉它们）")
				continue
			}
			if !strings.EqualFold(filepath.Ext(de.Name()), ".md") {
				continue
			}
			if guard.IsReservedName(de.Name()) {
				report(de.Name(), "reserved", "文件名是 v0.1 的索引保留名，不会被当作记忆")
			}
		}
	}
	// id 撞车：大小写敏感文件系统上 foo.md 与 foo.MD 会映射成同一个 id，
	// 后一条会静默遮蔽前一条。
	byID := make(map[string][]string, len(entries))
	for _, e := range entries {
		byID[strings.ToLower(e.ID())] = append(byID[strings.ToLower(e.ID())], e.File)
	}
	for id, files := range byID {
		if len(files) > 1 {
			report(files[0], "id_collision", fmt.Sprintf("这些文件映射到同一个 id %q：%s（只改一条时另一条会被遮蔽）", id, strings.Join(files, ", ")))
		}
	}

	for _, e := range entries {
		stem := strings.TrimSuffix(e.File, filepath.Ext(e.File))
		raw, rawErr := sc.Raw(e.File)
		hasSecret := rawErr == nil && func() bool {
			_, hit := guard.ScanSecrets(string(raw))
			return hit
		}()
		if e.Doc.StoredTitle == "" && store.HeadingText(e.Doc.Body) == "" {
			report(e.File, "no_title", "缺标题：没有 frontmatter title，也没有 `# 标题` 行（当前回退到文件名）")
		}
		// 判 StoredWhen 而不是生效值：降级值会让「从没写过 when」看起来正常。
		// 密钥命中的文件不回显任何原文（包括降级值预览）。
		if e.Doc.StoredWhen == "" {
			if e.Doc.When == "" {
				report(e.File, "no_when", "缺 when：没有 frontmatter when，正文里也没有可用行")
			} else if hasSecret {
				report(e.File, "no_when", "缺 when（回退值不展示：该文件命中密钥规则，先处理密钥）")
			} else {
				report(e.File, "no_when", fmt.Sprintf("缺 when（当前回退到正文首行：%s）；写「涉及…时/在…之前」这类场景", truncateForReport(e.Doc.When, 40)))
			}
		} else if strings.HasPrefix(e.Doc.StoredWhen, "**") || strings.HasPrefix(e.Doc.StoredWhen, "```") ||
			strings.HasPrefix(e.Doc.StoredWhen, ">") || strings.HasPrefix(e.Doc.StoredWhen, "|") {
			report(e.File, "when_not_trigger", fmt.Sprintf("when 不像触发条件（以 %q 开头）：写「涉及…时/在…之前」这类场景", truncateForReport(e.Doc.StoredWhen, 12)))
		}
		switch {
		case e.Size > hugeMemoryBytes:
			report(e.File, "oversize", fmt.Sprintf("过大（%s）：cat 一次约占 %s token，考虑拆分或删减", humanBytes(e.Size), approxTokens(e.Size)))
		case e.Size > warnMemoryBytes:
			report(e.File, "large", fmt.Sprintf("偏大（%s ≈ %s token）：记忆放结论和指针，长内容放 docs/ 并在记忆里写路径", humanBytes(e.Size), approxTokens(e.Size)))
		}
		if reason := badNameReason(e.File, stem); reason != "" {
			report(e.File, "bad_name", reason)
		}
		if finding, hit := guard.ScanSecrets(string(raw)); hit {
			report(e.File, "secret", fmt.Sprintf("命中密钥规则 %s（第 %d 行）", finding.Rule, finding.Line))
		}
	}
	return issues, nil
}

// badNameReason 判断文件名是否符合 <slug>.md，返回一句人话或空串。
func badNameReason(name, stem string) string {
	switch {
	case guard.IsReservedName(name):
		return "文件名是 v0.1 的索引保留名，不会被当作记忆"
	case guard.IsWindowsDeviceName(name):
		return "文件名是 Windows 保留设备名：在 Unix 上能用，拿到 Windows 上用不了（建议改名）"
	case guard.HasControlChar(name):
		return "文件名含控制字符：终端里会显示成乱码或被注入转义序列（建议改名）"
	case len([]rune(stem)) > guard.SlugLimit:
		return fmt.Sprintf("文件名超过 %d 字（当前 %d 字）", guard.SlugLimit, len([]rune(stem)))
	case strings.ContainsAny(stem, " \t"):
		// 带空格的 id 在命令行里会被拆成多个参数，且 shell 补全/复制粘贴都容易出错。
		// 只提示，不建议自动改名——文件名就是 ID，改名会断掉别处的引用。
		return "文件名含前导/尾随空格：ls 打印的形式（带空格）能直接当 ID 用，手工输入时注意别把空格漏掉或多加（无需处理）"
	}

	return ""
}

func truncateForReport(s string, n int) string {
	return store.TruncateRunes(s, n)
}

func humanBytes(n int) string {
	if n >= 1024 {
		return fmt.Sprintf("%.1fKB", float64(n)/1024)
	}
	return fmt.Sprintf("%dB", n)
}

// approxTokens 粗估 cat 这条记忆要花多少 token（中文约 1 字 ≈ 1 token，保守按 1:1 起算）。
func approxTokens(n int) string {
	t := n // 保守：不区分中英文，按字节上界
	if t >= 1000 {
		return fmt.Sprintf("%.1fk", float64(t)/1000)
	}
	return fmt.Sprintf("%d", t)
}

// lockRemediation 给当前平台的 shell 一条带正确引号的修复命令。
// 路径可能含空格，裸拼 rm/rmdir 会误伤前面的词；这里只做提示，不代替用户执行删除。
func lockRemediation(path string, isDir bool) string {
	if runtime.GOOS == "windows" {
		quoted := `"` + path + `"`
		if isDir {
			return "rmdir " + quoted
		}
		return "del " + quoted
	}
	// POSIX 单引号里只有单引号本身需要特殊处理。
	quoted := "'" + strings.ReplaceAll(path, "'", "'\\''") + "'"
	if isDir {
		return "rmdir -- " + quoted
	}
	return "rm -- " + quoted
}

// crossScopeDuplicates 报告跨作用域同名条目——歧义的制造者，必须能被发现。
func (c *ctx) crossScopeDuplicates(scopes []*store.Scope) []doctorIssue {
	type key struct{ id string }
	seen := make(map[key]map[store.Kind]store.Entry)
	for _, sc := range scopes {
		res, err := sc.ListDetailed()
		if err != nil {
			continue
		}
		entries := res.Entries
		for _, e := range entries {
			k := key{strings.ToLower(e.ID())}
			if seen[k] == nil {
				seen[k] = make(map[store.Kind]store.Entry, 2)
			}
			seen[k][sc.Kind] = e
		}
	}
	var out []doctorIssue
	for _, byKind := range seen {
		if len(byKind) < 2 {
			continue
		}
		detail := "跨作用域同名会强制消歧（cat 报歧义，写操作必须指定作用域）"
		sameContent := true
		var etags []string
		// 用磁盘上的真实文件名与真实 id：此前报的是小写 id，在大小写敏感的
		// 文件系统上照着它找不到文件（文件叫 T.md，id 是 T）。
		realFile := ""
		for _, kind := range []store.Kind{store.KindProject, store.KindGlobal} {
			if e, ok := byKind[kind]; ok {
				etags = append(etags, string(kind)+"/"+e.File+" etag "+e.ETag)
				if realFile == "" {
					realFile = e.File
				}
			}
		}
		for i := 1; i < len(etags); i++ {
			if !strings.HasSuffix(etags[i], strings.SplitN(etags[0], " etag ", 2)[1]) {
				sameContent = false
			}
		}
		if sameContent && len(etags) > 1 {
			detail = "两份内容相同（etag 一致），建议删掉一份以免下次写入时歧义"
		}
		out = append(out, doctorIssue{
			Scope:  "all",
			File:   realFile,
			Kind:   "cross_scope_dup",
			Detail: detail + "：" + strings.Join(etags, "；"),
		})
	}
	return out
}

// orphanProjects 列出 projects/ 下不属于当前仓库的记忆目录。
// 仓库删除、改名或换 remote 后 id 会变，旧目录会永久孤儿——不自动删，但必须看得见。
func (c *ctx) orphanProjects() []doctorIssue {
	root := filepath.Join(c.store.Root, "projects")
	dirents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	cur := ""
	inRepo := false
	// 当前仓库的 id 要与「这次检查了哪些 scope」无关：--scope global 时请求里
	// 没有 project scope，但当前仓库自己的目录仍然不该被报成孤儿。
	if all, err := c.scopesFor("all"); err == nil {
		for _, sc := range all {
			if sc.Kind == store.KindProject && sc.Repo != nil {
				cur = sc.Repo.ID
				inRepo = true
			}
		}
	}
	var out []doctorIssue
	for _, de := range dirents {
		if !de.IsDir() || de.Name() == cur {
			continue
		}
		dir := filepath.Join(root, de.Name())
		entries, _ := os.ReadDir(dir)
		count := 0
		var newest int64
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			count++
			if fi, err := e.Info(); err == nil && fi.ModTime().Unix() > newest {
				newest = fi.ModTime().Unix()
			}
		}
		// 文案要说真话：不在仓库里时无从判断是不是孤儿，就别断言「不属于当前仓库」。
		var detail string
		if inRepo {
			detail = fmt.Sprintf("不属于当前仓库 %s 的记忆目录（%d 条）；仓库删除或换 remote 后会变孤儿，确认后可 rm -rf", cur, count)
		} else {
			detail = fmt.Sprintf("当前目录不在 git 仓库里，无法判断这个项目目录是不是孤儿（%d 条记忆）", count)
		}
		out = append(out, doctorIssue{Scope: "projects", File: de.Name(), Kind: "orphan_project", Detail: detail})
	}
	return out
}
