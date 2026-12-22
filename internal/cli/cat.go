package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

	"stele/internal/guard"
	"stele/internal/store"
)

const maxCatFiles = 5

// idCandidates 返回一个 id 可能指向的文件名的有序候选。
//
// 顺序：字面原样 → 字面补 .md → 还原 `\xNN` 转义 → 补 .md → 去首尾空格（复制粘贴
// 常见）→ 其 .md。第一项能命中就用它，所以「字面文件名」永远优先：既有物理文件
// `a\x41.md`、又有把 `\x41` 当转义写法的人，前者不会被后者顶掉。
func idCandidates(raw string) []string {
	var bases []string
	addBase := func(s string) {
		if s == "" {
			return
		}
		for _, b := range bases {
			if b == s {
				return
			}
		}
		bases = append(bases, s)
	}
	addBase(raw)
	addBase(unescapeID(raw))
	addBase(strings.TrimSpace(raw))
	addBase(unescapeID(strings.TrimSpace(raw)))

	var out []string
	add := func(s string) {
		if s == "" {
			return
		}
		push := func(x string) {
			// 只收 store 认作合法记忆文件名的候选：裸名（没有 .md）会直接被
			// ValidateReadName 拒，不该混进候选里让读路径报「非法文件名」。
			if store.ValidateReadName(x) != nil {
				return
			}
			for _, y := range out {
				if y == x {
					return
				}
			}
			out = append(out, x)
		}
		push(s)
		push(s + ".md")
	}
	for _, b := range bases {
		add(b)
	}
	return out
}

// primaryName 返回 id 归一化后的主文件名（去首尾空格、还原 \xNN、补 .md）。
// 只用于「id 是否合法」的校验与错误提示；真正查找按 idCandidates 的顺序逐个试，
// 所以字面存在的怪文件名仍然是可达的。
func primaryName(raw string) string {
	return fileNameOf(unescapeID(strings.TrimSpace(raw)))
}

// fileNameOf 把用户输入的 ID 归一成文件名：去首尾空格，没带 .md 后缀就补上。
func fileNameOf(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	if strings.EqualFold(filepath.Ext(id), ".md") {
		return id
	}
	return id + ".md"
}

// unescapeID 把列表里显示的 \xNN 转义还原回原字符。
//
// ls/find/cat 打印带控制字符的文件名时会转成 \xNN（防终端注入），用户照着列表粘进
// cat/edit/rm 的就是这个转义形式。这里把它还原回原字符；具体用哪个候选由
// idCandidates 决定（字面存在的文件优先，所以还原不会顶掉真叫 `a\x41.md` 的文件）。
//
// 只认 \x 后跟两位十六进制；不认识的 \ 原样留着。
func unescapeID(s string) string {
	if !strings.Contains(s, `\x`) && !strings.Contains(s, `\X`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && (s[i+1] == 'x' || s[i+1] == 'X') {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteRune(rune(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

type catItem struct {
	itemJSON
	Body string `json:"body"`
}

func (c *ctx) runCat(argv []string) int {
	p, err := parseFlags(flagSpec{"scope": true, "json": false}, argv)
	if err != nil {
		return c.usage("%v", err)
	}
	if len(p.pos) == 0 {
		return c.usage("cat 需要至少一个 ID")
	}
	if len(p.pos) > maxCatFiles {
		return c.usage("一次最多读取 %d 条（收到 %d 个）", maxCatFiles, len(p.pos))
	}
	scopes, err := c.scopesFor(p.str("scope", "all"))
	c.noteNoProject()
	if err != nil {
		if errors.Is(err, errBadScope) {
			return c.usage("%v", err)
		}
		return c.fail("%v", err)
	}

	hits := make([]found, 0, len(p.pos))
	missing := make([]string, 0)
	flagScope := p.str("scope", "all")
	for _, arg := range p.pos {
		wantScope, file := parseRef(arg)
		// ID 不合法是用法错误（2）：拼路径的输入、空串都不该报「记忆不存在」（1）。
		if err := store.ValidateReadName(primaryName(file)); err != nil {
			return c.usage("ID 不合法: %v", err)
		}
		// --scope 与 id 前缀矛盾时是用法错误，不是「作用域不可用」的运行时失败。
		if wantScope != "" && wantScope != "all" && p.has("scope") && flagScope != "all" && flagScope != wantScope {
			return c.usage("--scope %s 与 id 里的 %s/ 冲突", flagScope, wantScope)
		}
		use, code := c.pickReadScopes(scopes, wantScope)
		if code != 0 {
			return code
		}
		got, err := collectHits(use, file)
		if err != nil {
			return c.fail("%v", err)
		}
		switch len(got) {
		case 0:
			missing = append(missing, fmt.Sprintf("%s（%s 现有：%s）%s", displayName(arg), describeScopes(use), listFiles(use),
				leftoverHint(use, idCandidates(file))))
		case 1:
			hits = append(hits, got[0])
		default:
			return c.ambiguous(arg, got)
		}
	}
	// 缺失逐条报，不影响读到的条目输出（先输出再报错，让一次多读不白跑）。
	defer func() {
		for _, m := range missing {
			fmt.Fprintf(c.errw, "记忆不存在：%s\n", m)
		}
	}()

	if p.boolean("json") {
		items := make([]catItem, 0, len(hits))
		for _, hit := range hits {
			item := catItem{itemJSON: itemFor(hit.scope, hit.entry), Body: hit.entry.Doc.Body}
			items = append(items, item)
		}
		if code := c.writeJSON(items); code != 0 {
			return code
		}
		// 与文本模式一致：有缺失就 exit 1，别让脚本拿不到失败信号。
		if len(missing) > 0 {
			return 1
		}
		return 0
	}

	for i, hit := range hits {
		if i > 0 {
			fmt.Fprint(c.out, "\n---\n")
		}
		doc := hit.entry.Doc
		fmt.Fprintf(c.out, "# %s (%s/%s)\n", displayName(doc.Title), hit.scope.Kind, displayName(hit.entry.ID()))
		fmt.Fprintf(c.out, "etag: %s | age: %s\n", hit.entry.ETag, ageOf(hit.entry.MTime))
		if doc.When != "" {
			fmt.Fprintf(c.out, "when: %s\n", displayName(doc.When))
		}
		if doc.Body != "" {
			fmt.Fprint(c.out, "\n"+doc.Body+"\n")
		}
	}
	if len(missing) > 0 {
		return 1
	}
	return 0
}

type found struct {
	scope *store.Scope
	entry store.Entry
}

// collectHits 收集某个文件名在所有给定作用域里的命中。不做「取第一个」——
// 跨作用域同名并存时必须让调用方看见，而不是替它选一条。
func collectHits(scopes []*store.Scope, raw string) ([]found, error) {
	for _, name := range idCandidates(raw) {
		out, err := collectExact(scopes, name)
		if err != nil {
			return nil, err
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	// add 会把标题里的空格转成下划线落盘，而用户手里拿到的常常是标题原文。
	// 候选名都找不到时再按标题形式试一次，避免「ls 看着有、cat 说没有」。
	for _, name := range idCandidates(raw) {
		base := strings.TrimSuffix(name, filepath.Ext(name))
		if slug := guard.Slug(base); slug != "" && slug != base {
			out, err := collectExact(scopes, slug+".md")
			if err != nil {
				return nil, err
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
	return nil, nil
}

func collectExact(scopes []*store.Scope, name string) ([]found, error) {
	var out []found
	for _, sc := range scopes {
		entry, err := sc.Read(name)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		out = append(out, found{scope: sc, entry: *entry})
	}
	return out, nil
}

// pickReadScopes 按 id 里显式写的作用域过滤；与 --scope 冲突时算用法错误。
func (c *ctx) pickReadScopes(scopes []*store.Scope, want string) ([]*store.Scope, int) {
	if want == "" || want == "all" {
		return scopes, 0
	}
	for _, sc := range scopes {
		if string(sc.Kind) == want {
			return []*store.Scope{sc}, 0
		}
	}
	return nil, c.fail("id 里的作用域 %s 不可用（当前可用：%s）", want, describeScopes(scopes))
}

// ambiguous 在跨作用域同名并存时报错，并给出可直接粘贴的两条命令。
func (c *ctx) ambiguous(id string, hits []found) int {
	names := make([]string, 0, len(hits))
	for _, h := range hits {
		names = append(names, string(h.scope.Kind))
	}
	fmt.Fprintf(c.errw, "错误: %s 在 %s 里都有，不能自动选一条：\n", displayName(id), strings.Join(names, " 和 "))
	for _, h := range hits {
		fmt.Fprintf(c.errw, "  %s/%s  etag %s  %s  %s\n", h.scope.Kind, displayName(h.entry.ID()), h.entry.ETag, ageOf(h.entry.MTime), displayName(h.entry.Doc.Title))
	}
	qual := make([]string, 0, len(hits))
	for _, h := range hits {
		qual = append(qual, displayName(string(h.scope.Kind)+"/"+h.entry.ID()))
	}
	fmt.Fprintf(c.errw, "读其中一条: %s stele cat %s\n", "", qual[0])
	fmt.Fprintf(c.errw, "两条都要看:   stele cat %s\n", strings.Join(qual, " "))
	// ADR 0005：跨作用域歧义需要显式指定作用域，属用法错误（2），不是运行时失败。
	return ExitUsage
}

func listFiles(scopes []*store.Scope) string {
	var names []string
	var unreadable []string
	for _, sc := range scopes {
		res, err := sc.ListDetailed()
		if err != nil {
			continue
		}
		for _, e := range res.Entries {
			names = append(names, displayName(e.ID()))
		}
		for _, f := range res.Unreadable {
			unreadable = append(unreadable, string(sc.Kind)+"/"+displayName(f))
		}
	}
	if len(names) == 0 && len(unreadable) == 0 {
		return "（暂无记忆）"
	}
	parts := []string{}
	if len(names) > 0 {
		parts = append(parts, strings.Join(names, ", "))
	}
	if len(unreadable) > 0 {
		// 读不动的文件也要说：漏掉它们会让人以为「就这些了」。
		parts = append(parts, fmt.Sprintf("（另有 %d 个读不动：%s）", len(unreadable), strings.Join(unreadable, ", ")))
	}
	return strings.Join(parts, "；")
}

// leftoverHint 在「记忆不存在」时补一句该 id 的孤儿改名残留。崩溃落在「移走旧文件 → 写新
// 文件」之间时，`.stele-trash-<id>.md` 可能是这条记忆唯一的一份内容；不提示的话用户只会
// 看到「不存在」，以为它从来没写过。
//
// 两条口径要守住：只报孤儿态（目标还在就别谎称「唯一一份」），且**只指 doctor 与 mv**——
// 在这条消息里教用户 `clean --force` 等于教他把唯一副本删掉。提示拼在既有缺失消息尾部走
// stderr，不改退出码，也不碰 stdout/JSON 结构。
func leftoverHint(scopes []*store.Scope, names []string) string {
	if len(names) == 0 {
		return ""
	}
	var hits []string
	hidden := 0
	for _, sc := range scopes {
		var found []string
		for _, name := range names {
			found = append(found, sc.OrphanTrashFor(name)...)
		}
		found = uniqueStrings(found)
		if len(found) == 0 {
			continue
		}
		// 每个作用域只点一份名，避免把别的线索挤掉；多出来的计数说出来。
		if len(hits) >= 2 {
			hidden += len(found)
			continue
		}
		label := string(sc.Kind) + "/" + displayName(found[0])
		if len(found) > 1 {
			label += fmt.Sprintf("（等 %d 份）", len(found))
			hidden += len(found) - 1
		}
		hits = append(hits, label)
	}
	if len(hits) == 0 {
		return ""
	}
	tail := ""
	if hidden > 0 {
		tail = fmt.Sprintf("；另有 %d 份同名残留，详见 stele doctor", hidden)
	}
	return fmt.Sprintf("；注意这个 id 还有孤儿改名残留 %s：这条记忆很可能只剩这一份内容，先 stele doctor 看详情，要找回就把它 mv 回原文件名%s",
		strings.Join(hits, "、"), tail)
}

// uniqueStrings 去重且保持顺序：两个候选名（字面 / 归一）可能命中同一份残留。
func uniqueStrings(in []string) []string {
	if len(in) < 2 {
		return in
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func describeScopes(scopes []*store.Scope) string {
	parts := make([]string, 0, len(scopes))
	for _, sc := range scopes {
		parts = append(parts, string(sc.Kind))
	}
	return strings.Join(parts, "/")
}
