package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"stele/internal/guard"
	"stele/internal/store"
)

// syncTimeout 给每条 git 子命令设上限：本地操作远小于这个值，
// push 遇到网络问题也不会无限挂住。
const syncTimeout = 60 * time.Second

// syncResult 是 stele sync 的 JSON 形态。
type syncResult struct {
	Dir       string `json:"dir"`
	Init      bool   `json:"init"`
	Remote    string `json:"remote,omitempty"`
	Committed bool   `json:"committed"`
	Commit    string `json:"commit,omitempty"`
	Pushed    bool   `json:"pushed"`
	Files     int    `json:"files"`
	DryRun    bool   `json:"dry_run"`
}

// runSync 把 global 作用域同步到一个私有 Git 仓库。
// 只碰 global 目录：project 记忆属于具体仓库，不该进个人同步仓库。
// 提交前对全部文件做密钥扫描——CLI 写入已经拦过，但人手改的文件绕过了那条路。
func (c *ctx) runSync(argv []string) int {
	p, err := parseFlags(flagSpec{
		"push": false, "dry-run": false, "json": false,
		"remote": true, "message": true, "scope": true,
	}, argv)
	if err != nil {
		return c.usage("%v", err)
	}
	if len(p.pos) > 0 {
		return c.usage("sync 不接受位置参数")
	}
	if sc := p.str("scope", "global"); sc != "global" {
		return c.usage("sync 只同步 global 作用域（project 记忆属于具体仓库，不放进个人同步仓库）")
	}
	dir := c.store.GlobalDir()
	dry := p.boolean("dry-run")
	releaseLock := func() {}

	if !dry {
		// 真跑要写（.gitignore、.git、git 索引），必须与 add/edit/rm 共用同一把
		// 目录锁：并发 sync 会在首次初始化时互撞（git init 复制模板报 File exists），
		// 与写入并发时扫描到的清单也可能过期。dry-run 不锁（锁会创建 .stele.lock，
		// 而 dry-run 承诺不写盘）。
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return c.fail("创建全局目录失败: %v", err)
		}
		// 已存在的目录也收紧到 0700（与 add/edit/rm 的写路径同一承诺）。
		store.TightenDirMode(dir)
		unlock, err := c.store.GlobalScope().Lock()
		if err != nil {
			return c.fail("获取目录锁失败: %v", err)
		}
		// push 是网络操作（最长 60s），不该让写记忆的 add/edit/rm 陪着等：
		// 提交完成、真实索引对齐后就解锁（见第 6 步之前）。这里用闭包而不是
		// 直接 defer unlock()，因为提前解锁后 defer 不能再解一次。
		released := false
		releaseLock = func() {
			if !released {
				released = true
				unlock()
			}
		}
		defer func() { releaseLock() }()
	}

	// 1. 密钥扫描：人手改的文件不受写入守卫保护，提交前必须再扫一遍。
	// 放在锁内（真跑时）：扫描清单与随后提交的内容必须是同一份快照。
	files, secretHits, scanErr := scanSyncSources(dir)
	if scanErr != nil {
		return c.fail("%v", scanErr)
	}
	if len(secretHits) > 0 {
		fmt.Fprintln(c.errw, "错误: 拒绝同步，以下文件命中密钥规则（原文不展示）：")
		for _, h := range secretHits {
			fmt.Fprintf(c.errw, "  %s: %s（第 %d 行）\n", displayName(h.file), h.rule, h.line)
		}
		fmt.Fprintln(c.errw, "先处理这些文件（移除凭证或改用手写占位），再重试。")
		return 1
	}

	// dry-run 不写盘：一个「只是看看」的命令不该在用户家目录里建出
	// ~/.stele/global（连目录都不该有），所以建目录只在上面真跑的分支里做。
	// 2. 先只读确认已有 .git 可用（坏仓库在写入 .gitignore 之前就报错），再决定是否初始化。
	repoExists, hasOrigin, repoErr := syncRepoState(dir)
	if repoErr != nil {
		return c.fail("%v", repoErr)
	}
	res := syncResult{Dir: dir, Files: len(files), DryRun: dry}
	if !repoExists {
		res.Init = true
		if dry {
			c.syncNote(p, "[dry-run] 将在 %s 初始化 git 仓库\n", dir)
		} else {
			if _, err := git(dir, "init", "-q"); err != nil {
				return c.fail("git init 失败: %v", err)
			}
		}
	}
	ignore := filepath.Join(dir, ".gitignore")
	// 只读检查放在 dry-run 之外：真跑会因 .gitignore 不是普通文件硬失败，
	// dry-run 说「将提交」就是假绿（写入仍只在非 dry-run 做）。
	if info, err := os.Lstat(ignore); err == nil && !info.Mode().IsRegular() {
		return c.fail("%s 不是普通文件（软链或目录），拒绝改写；先处理它再同步", ignore)
	}
	if !dry {
		// 前缀要与实现对齐：原子写的临时文件是 .stele-tmp-*（store/atomic.go），
		// 改名中间态是 .stele-trash-*。原来的 "*.tmp" 一条都匹配不到真正的
		// 临时文件。
		//
		// 老安装已经有 .gitignore 了（内容是旧的三行），只在不存在时写的话
		// 他们永远拿不到修复。识别出旧版本就重写为正确内容；用户自己改过的
		// 其它内容不动（只在这三行是「已知旧版」时替换）。
		want := ".stele.lock\n.stele-tmp-*\n.stele-trash-*\n"
		old := ".stele.lock\n*.tmp\n.stele-trash-*\n"
		cur, err := os.ReadFile(ignore)
		if errors.Is(err, os.ErrNotExist) || (err == nil && string(cur) == old) {
			if err := os.WriteFile(ignore, []byte(want), 0o600); err != nil {
				return c.fail("写 .gitignore 失败: %v", err)
			}
		} else if err != nil {
			return c.fail("读取 .gitignore 失败: %v", err)
		}
		// 用户自定义 .gitignore 时不会包含我们的三行，锁文件就会显示成未跟踪的
		// `?? .stele.lock`（锁在 sync 里就会创建）。仓库本地的 .git/info/exclude
		// 只影响这台机器上的这个克隆，不动用户的 .gitignore，也不进提交。
		if err := ensureGitExclude(dir); err != nil {
			return c.fail("写 .git/info/exclude 失败: %v", err)
		}
	}

	// 3. --remote：没有就加，已有就改。
	remoteURL := strings.TrimSpace(p.str("remote", ""))
	if remoteURL != "" {
		res.Remote = remoteURL
		if !dry {
			if out, err := git(dir, "remote", "get-url", "origin"); err == nil {
				if strings.TrimSpace(out) != remoteURL {
					if _, err := git(dir, "remote", "set-url", "origin", remoteURL); err != nil {
						return c.fail("设置 remote 失败: %v", err)
					}
				}
			} else if _, err := git(dir, "remote", "add", "origin", remoteURL); err != nil {
				return c.fail("添加 remote 失败: %v", err)
			}
		}
	}

	// 4. 暂存并判断有没有变更。
	if dry {
		c.syncNote(p, "[dry-run] 将提交 %d 个文件到 %s 的 git 仓库\n", len(files), dir)
		if p.boolean("push") {
			if remoteURL == "" && !hasOrigin {
				return c.fail("--push 需要先配置 remote：stele sync --remote <私有仓库地址>")
			}
			c.syncNote(p, "[dry-run] 将推送到 origin\n")
		}
		return c.finishSync(res, p)
	}
	// 显式列出要提交的文件：与扫描清单严格一致，未扫描的内容进不了提交。
	//
	// 用独立的临时索引 add + commit：git commit 默认提交整个暂存区，用户（或别的
	// 工具）预先 git add 进 .git/index 的文件会连同未扫描的内容一起进提交——「只提交
	// 扫描清单」的承诺就破了。临时索引从 HEAD 起头、只加清单里的文件，提交后把真实
	// 索引里对应这几个路径同步到新 HEAD（不碰用户自己暂存的其它内容）。
	paths := append(append([]string{}, files...), ".gitignore")
	// 注意要一个「还不存在」的路径：git 把已存在的空文件当坏索引
	// （index file smaller than expected），所以借临时目录放路径，不建文件。
	idxDir, err := os.MkdirTemp("", "stele-sync-idx-*")
	if err != nil {
		return c.fail("创建临时索引失败: %v", err)
	}
	idxPath := filepath.Join(idxDir, "index")
	defer func() { _ = os.RemoveAll(idxDir) }()
	idxEnv := []string{"GIT_INDEX_FILE=" + idxPath}
	if _, err := gitWithEnv(dir, idxEnv, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		if _, err := gitWithEnv(dir, idxEnv, "read-tree", "HEAD"); err != nil {
			return c.fail("初始化临时索引失败: %v", err)
		}
	}
	// 已跟踪但磁盘上已经没了的记忆（被 rm 或手工删掉）：不进 add 清单，但删除本身
	// 也该进提交——否则同步仓库里永远留着旧版本，而工作区显示「 D」。只认 .md 且
	// 不碰用户暂存区里的其它路径。
	var gone []string
	if out, err := gitWithEnv(dir, idxEnv, "ls-files", "-z", "--", "."); err == nil {
		for _, f := range strings.Split(out, "\x00") {
			if f == "" || f == ".gitignore" {
				continue
			}
			if !guard.IsMemoryName(filepath.Base(f)) {
				continue
			}
			if _, statErr := os.Lstat(filepath.Join(dir, f)); os.IsNotExist(statErr) {
				gone = append(gone, f)
			}
		}
	}
	if len(gone) > 0 {
		rmArgs := append([]string{"rm", "-q", "--cached", "--"}, gone...)
		if _, err := gitWithEnv(dir, idxEnv, rmArgs...); err != nil {
			return c.fail("git rm --cached 失败: %v", err)
		}
	}
	args := append([]string{"add", "--"}, paths...)
	if _, err := gitWithEnv(dir, idxEnv, args...); err != nil {
		return c.fail("git add 失败: %v", err)
	}
	if _, err := gitWithEnv(dir, idxEnv, "diff", "--cached", "--quiet"); err == nil {
		// 没有新变更不等于「不用同步」：上一次 push 可能失败，本地提交还在。
		// 直接报成功会让远端永远缺这些记忆，而每次重跑都报「无需同步」。
		if !p.boolean("push") {
			c.syncNote(p, "没有变更，无需同步。\n")
			return c.finishSync(res, p)
		}
		ahead, hasUpstream := unpushedCount(dir)
		if ahead == 0 {
			c.syncNote(p, "没有变更，远端已是最新。\n")
			return c.finishSync(res, p)
		}
		switch {
		case !hasUpstream:
			c.syncNote(p, "没有新变更，但还没有上游分支，继续推送。\n")
		case ahead > 0:
			c.syncNote(p, "没有新变更，但本地有 %d 个未推送提交，继续推送。\n", ahead)
		default:
			c.syncNote(p, "没有新变更；读不出上游状态（rev-list 失败），仍继续尝试推送。\n")
		}
		releaseLock()
		if code := c.pushOrigin(p, dir); code != 0 {
			return code
		}
		res.Pushed = true
		if !p.boolean("json") {
			// 这条路径没有新提交（committed=false），别复用主路径的「已同步」文案。
			fmt.Fprintf(c.out, "已把本地已有的提交推送到 origin（%s 下 %d 个受管文件）\n", dir, res.Files)
		}
		return c.finishSync(res, p)
	}

	// 5. 提交。
	msg := strings.TrimSpace(p.str("message", ""))
	if msg == "" {
		msg = "stele sync " + time.Now().Format("2006-01-02 15:04")
	}
	if _, err := gitWithEnv(dir, idxEnv, "commit", "-q", "-m", msg); err != nil {
		return c.fail("git commit 失败（可能需要先配置 git user.name / user.email）: %v", err)
	}
	// 真实索引里这几个路径对齐到新 HEAD；用户自己暂存的其它内容不动。
	// 已删的记忆用 reset 去掉索引项（新 HEAD 里它已经不存在）。
	syncPaths := append(append([]string{}, paths...), gone...)
	if _, err := git(dir, append([]string{"reset", "-q", "--"}, syncPaths...)...); err != nil {
		return c.fail("同步 git 索引失败: %v", err)
	}
	res.Committed = true
	if out, err := git(dir, "rev-parse", "--short", "HEAD"); err == nil {
		res.Commit = strings.TrimSpace(out)
	}

	// 网络推送前先放锁：add/edit/rm 不该被一次 push 卡住 60 秒。
	releaseLock()

	// 6. 推送（显式 --push 才做，永不 force）。
	if p.boolean("push") {
		if code := c.pushOrigin(p, dir); code != 0 {
			return code
		}
		res.Pushed = true
	}

	if !p.boolean("json") {
		fmt.Fprintf(c.out, "已同步 %d 个文件到 %s（commit %s）\n", res.Files, dir, res.Commit)
		if res.Pushed {
			fmt.Fprintln(c.out, "已推送到 origin。")
		} else if remoteURL == "" {
			fmt.Fprintln(c.out, "尚未推送；加 --push 可推到 origin。")
		}
	}
	return c.finishSync(res, p)
}

// syncNote 打印进度说明：--json 时 stdout 必须是纯 JSON，说明文字走 stderr。
func (c *ctx) syncNote(p *parsed, format string, args ...any) {
	if p.boolean("json") {
		fmt.Fprintf(c.errw, format, args...)
		return
	}
	fmt.Fprintf(c.out, format, args...)
}

// syncRepoState 只读判定 global sync 仓库状态：
//   - 缺 .git：exists=false，首次真跑会先初始化；
//   - .git 存在但不可用：返回错误（不能误指成缺 remote，也不能让 git 向上发现祖先仓库）；
//   - 仓库可用：exists=true，remote get-url 失败按 hasOrigin=false 处理。
func syncRepoState(dir string) (exists, hasOrigin bool, err error) {
	gitDir := filepath.Join(dir, ".git")
	if _, err := os.Lstat(gitDir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, false, nil
		}
		return false, false, fmt.Errorf("检查 global git 仓库失败: %w", err)
	}
	readOnly := []string{"GIT_OPTIONAL_LOCKS=0"}
	if _, err := gitWithEnv(dir, readOnly, "rev-parse", "--git-dir"); err != nil {
		return false, false, fmt.Errorf("检查 global git 仓库失败: %w", err)
	}
	if _, err := gitWithEnv(dir, readOnly, "remote", "get-url", "origin"); err != nil {
		// rev-parse 已成功时，remote get-url 的非零退出通常就是 origin 尚未配置。
		// 其它查询异常也保守报「没有 origin」；不把它伪装成成功。
		return true, false, nil
	}
	return true, true, nil
}

// unpushedCount 返回本地领先上游的提交数与「是否有上游」。
// 没有上游（首次推送）时返回 (-1, false)；有上游但读不出计数时返回 (-1, true)。
func unpushedCount(dir string) (int, bool) {
	if _, err := git(dir, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); err != nil {
		return -1, false
	}
	out, err := git(dir, "rev-list", "--count", "@{upstream}..HEAD")
	if err != nil {
		return -1, true
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return -1, true
	}
	return n, true
}

// pushOrigin 推送当前分支到 origin（显式 --push 才调用，永不 force）。
func (c *ctx) pushOrigin(p *parsed, dir string) int {
	if _, err := git(dir, "remote", "get-url", "origin"); err != nil {
		return c.fail("--push 需要先配置 remote：stele sync --remote <私有仓库地址>")
	}
	args := []string{"push"}
	if branch, err := git(dir, "symbolic-ref", "--short", "HEAD"); err == nil && strings.TrimSpace(branch) != "" {
		// 首次推送需要建立上游跟踪，否则 git 会要求先 --set-upstream。
		args = append(args, "--set-upstream", "origin", strings.TrimSpace(branch))
	}
	if _, err := git(dir, args...); err != nil {
		return c.fail("git push 失败: %v", err)
	}
	return 0
}

func (c *ctx) finishSync(res syncResult, p *parsed) int {
	if p.boolean("json") {
		return c.writeJSON(res)
	}
	return 0
}

// scanSyncSources 列出 global 作用域要提交的文件，并做密钥扫描。
// 只认顶层的 .md：sync 提交范围与扫描范围必须一致——
// 若用 git add -A，则 notes.txt、子目录里未经扫描的文件会被一并提交。
func scanSyncSources(dir string) ([]string, []secretHit, error) {
	var files []string
	var hits []secretHit
	var unreadable []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil // 还没建过全局目录：runSync 随后会 MkdirAll 建它（首次 sync 落一个只含 .gitignore 的初始提交，既有行为）
		}
		return nil, nil, fmt.Errorf("读取 %s 失败: %w", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") || !guard.IsMemoryName(e.Name()) {
			continue
		}
		// 与 ls / 写路径同口径：软链等非普通文件不当作记忆，既不扫描也不提交。
		if info, err := os.Lstat(filepath.Join(dir, e.Name())); err != nil || !info.Mode().IsRegular() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			// 读不动就报出来：静默跳过会让「已同步 N 个文件」变成假话，
			// 而且这份文件从此既不提交也不扫描。
			unreadable = append(unreadable, e.Name())
			continue
		}
		files = append(files, e.Name())
		if f, hit := guard.ScanSecrets(string(raw)); hit {
			hits = append(hits, secretHit{file: e.Name(), rule: f.Rule, line: f.Line})
		}
	}
	if len(unreadable) > 0 {
		sort.Strings(unreadable)
		return nil, nil, fmt.Errorf("有 %d 个记忆文件读不动，先修权限再同步：%s",
			len(unreadable), strings.Join(unreadable, "、"))
	}
	sort.Strings(files)
	return files, hits, nil
}

// secretHit 是一条密钥命中（只记规则与行号，绝不带原文）。
type secretHit struct {
	file, rule string
	line       int
}

// redirectingGitVars 是会把 git 子命令指向「别的仓库/索引/对象库」的环境变量。
// 它们的优先级高于 cmd.Dir：只设工作目录挡不住。git hook、部分 CI 与 agent 封装
// 会导出这些变量，stele 必须自己清掉。
//
// 实测事故：带着指向用户仓库的 GIT_DIR/GIT_WORK_TREE 跑 stele sync，它会以
// 「stele sync <时间>」为信息提交用户的无关仓库，还返回成功（越界 + 静默）。
// 身份类变量（GIT_AUTHOR_* / GIT_COMMITTER_*）不清——那是用户想要的。
var redirectingGitVars = map[string]bool{
	"GIT_DIR":                          true,
	"GIT_WORK_TREE":                    true,
	"GIT_INDEX_FILE":                   true,
	"GIT_COMMON_DIR":                   true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_NAMESPACE":                    true,
	"GIT_PREFIX":                       true,
	"GIT_CONFIG":                       true,
	// config 注入家族：能把 core.hooksPath 之类指到外部目录，sync 时会执行
	// 别人的钩子（任意代码执行）——和 GIT_DIR 是同一类优先级问题。
	"GIT_CONFIG_COUNT":      true,
	"GIT_CONFIG_PARAMETERS": true,
	// 指向别处的全局/系统配置：能设 core.hooksPath，让 sync 的 commit 执行外部钩子
	// （与 GIT_CONFIG_COUNT/PARAMETERS 是同一类注入）。
	"GIT_CONFIG_GLOBAL":     true,
	"GIT_CONFIG_SYSTEM":     true,
	"GIT_TERMINAL_PROMPT":   true, // 下面统一追加成 0，先剔掉用户那份
	"GIT_LITERAL_PATHSPECS": true, // 下面统一追加成 1，先剔掉用户那份
}

// redirectingGitVarPrefixes 是带序号后缀的 config 注入变量
// （GIT_CONFIG_KEY_0 / GIT_CONFIG_VALUE_0 ...）。
var redirectingGitVarPrefixes = []string{"GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"}

func isRedirectingGitVar(name string) bool {
	if redirectingGitVars[name] {
		return true
	}
	for _, pre := range redirectingGitVarPrefixes {
		if strings.HasPrefix(name, pre) {
			return true
		}
	}
	return false
}

// syncGitEnv 组装 git 子进程的环境：去掉重定向变量，并保持非交互。
//
// GIT_LITERAL_PATHSPECS=1 是安全要求，不是便利选项：提交清单里的文件名原样传给
// git，不能当 glob / magic pathspec 展开——名为 `*.md` 的记忆会让
// `git add -- '*.md'` 跨目录递归匹配（`*` 能匹配 `/`），把子目录里从未经过密钥扫描
// 的文件一起提交；`:(…)` / `:/` 这类 magic 前缀会让 add 直接失败（`?`、`[` 会按
// glob 展开出别的顶层名字）。用户的同名变量先剔掉再统一设。
func syncGitEnv() []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if isRedirectingGitVar(name) {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_LITERAL_PATHSPECS=1")
}

// git 在 dir 里跑一条 git 子命令，带超时。
func git(dir string, args ...string) (string, error) {
	return gitWithEnv(dir, nil, args...)
}

// syncGitArgs 组装 sync 的 git 参数：除 init 外都显式钉住
// --git-dir=<dir>/.git 与 --work-tree=<dir>，防止无效 .git 让 git 向上发现祖先仓库。
// 调用方若要传 --git-dir/--work-tree/-C/--namespace 必须改走这里，避免静默覆盖钉死值。
func syncGitArgs(dir string, args []string) (string, []string, error) {
	if dir == "" {
		return "", nil, errors.New("git 工作目录为空")
	}
	if len(args) == 0 {
		return "", nil, errors.New("git 命令为空")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, fmt.Errorf("解析 git 工作目录失败: %w", err)
	}
	cmdArgs := append([]string{}, args...)
	if cmdArgs[0] == "init" {
		return abs, cmdArgs, nil
	}
	// git 全局选项必须在子命令前；首参以 - 开头说明调用方想自带 -C/--git-dir/
	// --work-tree/--namespace 等，直接拒绝。子命令自己的同名选项（如
	// `rev-parse --git-dir`）不在此列，不会覆盖这里钉死的仓库。
	if strings.HasPrefix(cmdArgs[0], "-") {
		return "", nil, fmt.Errorf("sync git 首个参数不应是全局选项 %s；仓库由 --git-dir 钉死在 global/.git", cmdArgs[0])
	}
	cmdArgs = append([]string{"--git-dir", filepath.Join(abs, ".git"), "--work-tree", abs}, cmdArgs...)
	return abs, cmdArgs, nil
}

// gitWithEnv 同 git，但允许追加环境变量（例如 GIT_INDEX_FILE 指向临时索引）。
func gitWithEnv(dir string, extra []string, args ...string) (string, error) {
	workDir, cmdArgs, err := syncGitArgs(dir, args)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), syncTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", cmdArgs...)
	cmd.Dir = workDir
	cmd.Env = append(syncGitEnv(), extra...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return "", err
		}
		return string(out), errors.New(msg)
	}
	return string(out), nil
}

// syncExcludeLines 是 stele 在同步仓库里绝不提交的东西（与 .gitignore 的三行一致）。
var syncExcludeLines = []string{".stele.lock", ".stele-tmp-*", ".stele-trash-*"}

// ensureGitExclude 把 stele 的忽略项补进仓库本地的 .git/info/exclude：
// 用户自定义了 .gitignore 时，锁文件不该显示成未跟踪文件；写在这里只影响本克隆。
// 已存在的不重复追加；文件不存在就建（git init 一般已建好 info/ 目录）。
func ensureGitExclude(dir string) error {
	infoDir := filepath.Join(dir, ".git", "info")
	path := filepath.Join(infoDir, "exclude")
	cur, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	have := make(map[string]bool)
	for _, line := range strings.Split(string(cur), "\n") {
		have[strings.TrimSpace(line)] = true
	}
	var add []string
	for _, line := range syncExcludeLines {
		if !have[line] {
			add = append(add, line)
		}
	}
	if len(add) == 0 {
		return nil
	}
	if err := os.MkdirAll(infoDir, 0o700); err != nil {
		return err
	}
	out := string(cur)
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	if out == "" {
		out = "# 由 stele sync 维护（只影响本克隆）\n"
	}
	out += strings.Join(add, "\n") + "\n"
	return os.WriteFile(path, []byte(out), 0o600)
}
