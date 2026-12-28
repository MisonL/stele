package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"stele/internal/store"
)

// 本地 git 环境：避免污染真实配置，全部显式指定身份。
func gitEnv(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("本机没有 git，跳过 sync 测试")
	}
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

func TestSyncCommitsGlobalMemory(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	_, _, _ = runCLI(t, "", "add", "--scope", "global", "--title", "发版审批", "--when", "涉及生产发布时", "找小周。")

	code, out, errOut := runCLI(t, "", "sync", "--scope", "global")
	if code != 0 {
		t.Fatalf("sync 失败: code=%d out=%s err=%s", code, out, errOut)
	}
	// git 仓库在 global 目录里，锁文件必须被忽略。
	gdir := filepath.Join(home, "global")
	if _, err := os.Stat(filepath.Join(gdir, ".git")); err != nil {
		t.Fatal("sync 后应在 global 目录里存在 .git")
	}
	status := exec.Command("git", "status", "--porcelain")
	status.Dir = gdir
	status.Env = append(os.Environ(), "HOME="+home)
	if b, err := status.CombinedOutput(); err != nil || strings.TrimSpace(string(b)) != "" {
		t.Fatalf("sync 后工作区应干净: %v %s", err, b)
	}
	if !strings.Contains(out, "已同步") {
		t.Fatalf("输出应说明已同步:\n%s", out)
	}

	// 第二次没有变更。
	code, out, _ = runCLI(t, "", "sync", "--scope", "global")
	if code != 0 || !strings.Contains(out, "没有变更") {
		t.Fatalf("无变更时应提示: code=%d\n%s", code, out)
	}
}

func TestSyncRefusesSecrets(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	// 绕过 CLI 直接手写一个带密钥的文件（模拟人改的 / 别的工具写的）。
	dir := filepath.Join(home, "global")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "泄漏.md"), []byte("token ghp_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := runCLI(t, "", "sync", "--scope", "global")
	if code != 1 {
		t.Fatalf("带密钥应拒绝同步，code=%d", code)
	}
	if !strings.Contains(errOut, "泄漏.md") || !strings.Contains(errOut, "github_token") {
		t.Fatalf("应指出文件与规则名:\n%s", errOut)
	}
	if strings.Contains(errOut, "ghp_AbCdEf") {
		t.Fatalf("不应回显密钥原文:\n%s", errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Fatal("拒绝时不应初始化 git 仓库")
	}
}

func TestSyncPushToLocalBareRemote(t *testing.T) {
	gitEnv(t)
	_, _ = setup(t)
	// 本地裸仓库作为 remote，不触网。
	remote := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", remote).CombinedOutput(); err != nil {
		t.Fatalf("init bare: %v %s", err, out)
	}
	_, _, _ = runCLI(t, "", "add", "--scope", "global", "--title", "同步条目", "--when", "同步测试", "内容")

	code, _, errOut := runCLI(t, "", "sync", "--scope", "global", "--remote", remote, "--push")
	if code != 0 {
		t.Fatalf("sync --remote --push 失败: %s", errOut)
	}
	out, err := exec.Command("git", "--git-dir", remote, "log", "--oneline").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "stele sync") {
		t.Fatalf("remote 应有提交: err=%v out=%s", err, out)
	}
}

// 上次 push 失败后，本地提交还在；再跑 sync --push 不能因为「没有变更」就报成功
// 并永远不重试（远端会安静地缺这些记忆）。
func TestSyncPushRetriesUnpushedCommits(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", remote).CombinedOutput(); err != nil {
		t.Fatalf("init bare: %v %s", err, out)
	}
	_, _, _ = runCLI(t, "", "add", "--scope", "global", "--title", "第一次", "--when", "测试", "一")
	code, _, errOut := runCLI(t, "", "sync", "--scope", "global", "--remote", remote, "--push")
	if code != 0 {
		t.Fatalf("首次 sync 失败: %s", errOut)
	}

	dir := filepath.Join(home, "global")
	// 让 push 失败：把 origin 指向不存在的路径。
	if out, err := exec.Command("git", "-C", dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git")).CombinedOutput(); err != nil {
		t.Fatalf("set-url: %v %s", err, out)
	}
	_, _, _ = runCLI(t, "", "add", "--scope", "global", "--title", "第二次", "--when", "测试", "二")
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global", "--push"); code != 1 || !strings.Contains(errOut, "git push 失败") {
		t.Fatalf("push 失败应 exit 1 并说明: code=%d %s", code, errOut)
	}
	// 本地提交必须还在。
	if out, err := exec.Command("git", "-C", dir, "log", "--oneline").CombinedOutput(); err != nil || strings.Count(string(out), "\n") < 2 {
		t.Fatalf("本地提交应保留: err=%v out=%s", err, out)
	}

	// 修好 origin 后再跑：应把未推送的提交补推上去，而不是报「无需同步」。
	if out, err := exec.Command("git", "-C", dir, "remote", "set-url", "origin", remote).CombinedOutput(); err != nil {
		t.Fatalf("set-url: %v %s", err, out)
	}
	code, out, errOut := runCLI(t, "", "sync", "--scope", "global", "--push")
	if code != 0 {
		t.Fatalf("重试 push 失败: %s", errOut)
	}
	if !strings.Contains(out, "未推送") || !strings.Contains(out, "已把本地已有的提交推送到 origin") {
		t.Fatalf("应说明补推了未推送提交:\n%s", out)
	}
	// 远端应拿到两次提交，且本地不再领先。
	remoteLog, err := exec.Command("git", "--git-dir", remote, "log", "--oneline").CombinedOutput()
	if err != nil || strings.Count(string(remoteLog), "\n") < 2 {
		t.Fatalf("远端应有两次提交: err=%v out=%s", err, remoteLog)
	}
	ahead, err := exec.Command("git", "-C", dir, "rev-list", "--count", "@{upstream}..HEAD").CombinedOutput()
	if err != nil || strings.TrimSpace(string(ahead)) != "0" {
		t.Fatalf("补齐后本地不该领先: err=%v out=%s", err, ahead)
	}
}

func TestSyncDryRunDoesNotTouchRepo(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	_, _, _ = runCLI(t, "", "add", "--scope", "global", "--title", "干跑条目", "--when", "干跑测试", "内容")

	code, out, _ := runCLI(t, "", "sync", "--scope", "global", "--dry-run")
	if code != 0 || !strings.Contains(out, "dry-run") {
		t.Fatalf("dry-run 应成功且说明: code=%d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(home, "global", ".git")); !os.IsNotExist(err) {
		t.Fatal("dry-run 不应创建仓库")
	}
}

// --dry-run --push 不能承诺一个真跑必然失败的推送：缺 remote 要在 dry-run 就报错。
func TestSyncDryRunChecksPushRemote(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "---\ntitle: 同步干跑\nwhen: 同步测试\n---\n\n内容\n"
	if err := os.WriteFile(filepath.Join(gdir, "同步干跑.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	remote := filepath.Join(t.TempDir(), "remote.git")

	// syncGitEnv 会剔除 GIT_DIR/GIT_WORK_TREE；外来仓库有 origin 也不能让 global 的 dry-run 误报可推送。
	external := filepath.Join(t.TempDir(), "external")
	if err := os.MkdirAll(external, 0o700); err != nil {
		t.Fatal(err)
	}
	initExternal := exec.Command("git", "init", "-q", external)
	initExternal.Env = append(syncGitEnv(), "HOME="+home)
	if b, err := initExternal.CombinedOutput(); err != nil {
		t.Fatalf("git init external: %v\n%s", err, b)
	}
	addExternal := exec.Command("git", "-C", external, "remote", "add", "origin", remote)
	addExternal.Env = initExternal.Env
	if b, err := addExternal.CombinedOutput(); err != nil {
		t.Fatalf("git remote add external: %v\n%s", err, b)
	}
	t.Setenv("GIT_DIR", filepath.Join(external, ".git"))
	t.Setenv("GIT_WORK_TREE", external)

	code, out, errOut := runCLI(t, "", "sync", "--scope", "global", "--dry-run", "--push")
	if code != 1 || !strings.Contains(errOut, "--push 需要先配置 remote") {
		t.Fatalf("无仓库无 remote 的 dry-run --push 应失败: code=%d out=%s err=%s", code, out, errOut)
	}
	if strings.Contains(out, "将推送到 origin") {
		t.Fatalf("remote 检查失败前不该承诺推送:\n%s", out)
	}
	code, out, errOut = runCLI(t, "", "sync", "--scope", "global", "--dry-run", "--push", "--json")
	if code != 1 || strings.TrimSpace(out) != "" || !strings.Contains(errOut, "--push 需要先配置 remote") {
		t.Fatalf("--json 失败路径不能输出半截 JSON: code=%d out=%s err=%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(gdir, ".git")); !os.IsNotExist(err) {
		t.Fatal("dry-run 不应创建 git 仓库")
	}
	if _, err := os.Stat(filepath.Join(gdir, ".stele.lock")); !os.IsNotExist(err) {
		t.Fatal("dry-run 不应创建锁文件")
	}

	// 祖先目录是带 origin 的仓库时，无效的 global/.git 不能让 git 向上发现祖先仓库；
	// --git-dir 必须钉死在 global/.git。
	parentInit := exec.Command("git", "init", "-q", home)
	parentInit.Env = append(syncGitEnv(), "HOME="+home)
	if b, err := parentInit.CombinedOutput(); err != nil {
		t.Fatalf("git init parent: %v\n%s", err, b)
	}
	parentRemote := exec.Command("git", "-C", home, "remote", "add", "origin", remote)
	parentRemote.Env = parentInit.Env
	if b, err := parentRemote.CombinedOutput(); err != nil {
		t.Fatalf("git remote add parent: %v\n%s", err, b)
	}
	if err := os.MkdirAll(filepath.Join(gdir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runCLI(t, "", "sync", "--scope", "global", "--dry-run", "--push"); code != 1 || !strings.Contains(errOut, "检查 global git 仓库失败") || strings.Contains(errOut, "需要先配置 remote") {
		t.Fatalf("坏 .git 应报仓库检查失败而不是误指 remote: code=%d out=%s err=%s", code, out, errOut)
	}
	// 显式 --remote 也不能跳过仓库可用性检查。
	if code, out, errOut := runCLI(t, "", "sync", "--scope", "global", "--dry-run", "--push", "--remote", remote); code != 1 || !strings.Contains(errOut, "检查 global git 仓库失败") {
		t.Fatalf("坏 .git 配显式 --remote 仍应失败: code=%d out=%s err=%s", code, out, errOut)
	}
	if err := os.RemoveAll(filepath.Join(gdir, ".git")); err != nil {
		t.Fatal(err)
	}

	// 悬空软链 .git 也是不可用仓库，不能误报缺 remote。软链失败只跳过子用例，
	// 后面的显式 --remote / origin 断言仍要在 Windows 上跑。
	t.Run("dangling .git symlink", func(t *testing.T) {
		dangling := filepath.Join(t.TempDir(), "missing-gitdir")
		if err := os.Symlink(dangling, filepath.Join(gdir, ".git")); err != nil {
			t.Skipf("当前环境不支持软链: %v", err)
		}
		if code, out, errOut := runCLI(t, "", "sync", "--scope", "global", "--dry-run", "--push"); code != 1 || !strings.Contains(errOut, "检查 global git 仓库失败") {
			t.Fatalf("悬空 .git 软链应报仓库检查失败: code=%d out=%s err=%s", code, out, errOut)
		}
		if err := os.Remove(filepath.Join(gdir, ".git")); err != nil {
			t.Fatal(err)
		}
	})

	// 显式 --remote 时，dry-run 可以把「初始化后设置 origin」视为可完成。
	if code, out, errOut := runCLI(t, "", "sync", "--scope", "global", "--dry-run", "--push", "--remote", remote); code != 0 || !strings.Contains(out, "将推送到 origin") {
		t.Fatalf("无仓库但显式 --remote 应成功: code=%d out=%s err=%s", code, out, errOut)
	}

	initCmd := exec.Command("git", "init", "-q", gdir)
	initCmd.Env = append(syncGitEnv(), "HOME="+home)
	if b, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, b)
	}
	// 此时 global 仓库有效但无 origin；即使外部 GIT_DIR 指向带 origin 的仓库，
	// 显式 --git-dir 也只会检查 global/.git，仍应报缺 remote。
	if code, out, errOut := runCLI(t, "", "sync", "--scope", "global", "--dry-run", "--push"); code != 1 || !strings.Contains(errOut, "--push 需要先配置 remote") {
		t.Fatalf("已有仓库但没有 origin 时 dry-run --push 应失败: code=%d out=%s err=%s", code, out, errOut)
	}

	addCmd := exec.Command("git", "-C", gdir, "remote", "add", "origin", remote)
	addCmd.Env = append(syncGitEnv(), "HOME="+home)
	if b, err := addCmd.CombinedOutput(); err != nil {
		t.Fatalf("git remote add: %v\n%s", err, b)
	}
	if code, out, errOut := runCLI(t, "", "sync", "--scope", "global", "--dry-run", "--push"); code != 0 || !strings.Contains(out, "将推送到 origin") {
		t.Fatalf("已有 origin 的 dry-run --push 应成功: code=%d out=%s err=%s", code, out, errOut)
	}
}

// 真跑遇到无效 global/.git 时，绝不能向上发现并提交/推送到祖先仓库。
func TestSyncInvalidGitDirDoesNotTouchAncestor(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "---\ntitle: 坏仓库\nwhen: 测试\n---\n\n内容\n"
	if err := os.WriteFile(filepath.Join(gdir, "坏仓库.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	remote := filepath.Join(t.TempDir(), "remote.git")
	cleanEnv := append(syncGitEnv(), "HOME="+home)
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = cleanEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v 失败: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("", "init", "-q", "--bare", remote)
	runGit(home, "init", "-q")
	if err := os.WriteFile(filepath.Join(home, "parent.txt"), []byte("parent\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".gitignore"), []byte(".stele.lock\n.stele-tmp-*\n.stele-trash-*\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(home, "add", "parent.txt", "global", ".gitignore")
	runGit(home, "commit", "-qm", "parent")
	if got := runGit(home, "status", "--porcelain"); got != "" {
		t.Fatalf("测试祖先仓库初始应干净: %q", got)
	}
	runGit(home, "remote", "add", "origin", remote)
	before := runGit(home, "rev-parse", "HEAD")

	if err := os.MkdirAll(filepath.Join(gdir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, "", "sync", "--scope", "global", "--remote", remote, "--push")
	if code != 1 || !strings.Contains(errOut, "检查 global git 仓库失败") {
		t.Fatalf("坏 global/.git 真跑应在写入前失败: code=%d out=%s err=%s", code, out, errOut)
	}
	if got := runGit(home, "rev-parse", "HEAD"); got != before {
		t.Fatalf("祖先仓库 HEAD 被改动: %s -> %s", before, got)
	}
	if got := runGit(home, "status", "--porcelain"); got != "" {
		t.Fatalf("sync 失败不应污染祖先工作区: %q", got)
	}
	if got := runGit(home, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("sync 失败不应污染祖先暂存区: %q", got)
	}
	if _, err := os.Stat(filepath.Join(gdir, ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf("仓库校验失败前不应写 .gitignore: %v", err)
	}
	refs := runGit("", "--git-dir", remote, "for-each-ref", "--format=%(refname)")
	if refs != "" {
		t.Fatalf("坏仓库失败时远端不该有 ref: %q", refs)
	}
}

func TestSyncGitArgsPinsAndRejectsGlobalOptions(t *testing.T) {
	dir := t.TempDir()
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	work, argv, err := syncGitArgs(dir, []string{"remote", "get-url", "origin"})
	if err != nil {
		t.Fatalf("syncGitArgs: %v", err)
	}
	if work != abs {
		t.Fatalf("workDir = %q, want %q", work, abs)
	}
	want := []string{"--git-dir", filepath.Join(abs, ".git"), "--work-tree", abs, "remote", "get-url", "origin"}
	if len(argv) != len(want) {
		t.Fatalf("argv = %v", argv)
	}
	for i := range want {
		if argv[i] != want[i] {
			t.Fatalf("argv[%d] = %q, want %q", i, argv[i], want[i])
		}
	}
	if _, _, err := syncGitArgs(dir, []string{"init", "-q"}); err != nil {
		t.Fatalf("init 不应钉 git-dir: %v", err)
	}
	for _, argv := range [][]string{{"--git-dir", "rev-parse"}, {"--git-dir=/tmp/other", "status"}, {"--work-tree=/tmp/other", "commit"}, {"-C", "/tmp/other", "status"}} {
		if _, _, err := syncGitArgs(dir, argv); err == nil {
			t.Fatalf("应拒绝全局参数 %v", argv)
		}
	}
	if _, _, err := syncGitArgs("", []string{"status"}); err == nil || !strings.Contains(err.Error(), "git 工作目录为空") {
		t.Fatalf("空工作目录应报错: %v", err)
	}
	if _, _, err := syncGitArgs(dir, nil); err == nil || !strings.Contains(err.Error(), "git 命令为空") {
		t.Fatalf("空命令应报错: %v", err)
	}
	if _, got, err := syncGitArgs(dir, []string{"rev-parse", "--git-dir"}); err != nil || got[4] != "rev-parse" || got[5] != "--git-dir" {
		t.Fatalf("rev-parse 的子命令 --git-dir 不应误杀: err=%v argv=%v", err, got)
	}
}

func TestSyncGitEnvStripsRedirectingVars(t *testing.T) {
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_COUNT"} {
		switch name {
		case "GIT_CONFIG_COUNT":
			t.Setenv(name, "1")
		default:
			t.Setenv(name, "/tmp/other-repo")
		}
	}
	env := syncGitEnv()
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_COUNT":
			t.Fatalf("syncGitEnv 不应保留 %s: %q", name, kv)
		}
	}
	want := map[string]bool{"GIT_TERMINAL_PROMPT=0": false, "GIT_LITERAL_PATHSPECS=1": false}
	for _, kv := range env {
		if _, ok := want[kv]; ok {
			want[kv] = true
		}
	}
	for kv, ok := range want {
		if !ok {
			t.Fatalf("syncGitEnv 缺少 %s", kv)
		}
	}
}

// sync 的提交范围必须等于扫描范围：非 .md 与子目录不得被 git add -A 顺带提交。
func TestSyncDoesNotCommitUnscannedFiles(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	dir := filepath.Join(home, "global")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.md"), []byte("---\ntitle: 好\nwhen: 测试\n---\n\n内容\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("token ghp_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "deep.md"), []byte("password: hunter2secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := runCLI(t, "", "sync", "--scope", "global")
	if code != 0 {
		t.Fatalf("sync 失败: %s", errOut)
	}
	out, err := exec.Command("git", "-C", dir, "ls-files").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	files := string(out)
	if strings.Contains(files, "notes.txt") || strings.Contains(files, "sub/deep.md") {
		t.Fatalf("未扫描的文件被提交了:\n%s", files)
	}
	if !strings.Contains(files, "ok.md") {
		t.Fatalf("应提交已扫描的 ok.md:\n%s", files)
	}
}

// 真实事故（全仓库评审 P1-1）：带着指向用户仓库的 GIT_DIR/GIT_WORK_TREE 跑
// stele sync，它会以「stele sync <时间>」为信息提交用户的无关仓库还返回成功。
// git 子进程必须把重定向变量清掉，只作用在自己的仓库上。
func TestSyncIgnoresGitEnvOverrides(t *testing.T) {
	gitEnv(t)
	home, work := setup(t)
	if _, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "发版审批", "--when", "触发", "找小周。"); errOut != "" {
		t.Fatalf("写记忆失败: %s", errOut)
	}

	// 用户自己的仓库：有同名文件 README.md 与 .gitignore，且有一处未提交改动。
	userRepo := filepath.Join(work, "userrepo")
	if err := os.MkdirAll(userRepo, 0o700); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		// 测试自己也要清掉重定向变量：t.Setenv 设的 GIT_DIR/GIT_WORK_TREE
		// 会把这里的 git log/status 也指到用户仓库去。
		env := []string{"HOME=" + home}
		for _, kv := range os.Environ() {
			if name, _, _ := strings.Cut(kv, "="); name == "GIT_DIR" || name == "GIT_WORK_TREE" || name == "GIT_INDEX_FILE" {
				continue
			}
			env = append(env, kv)
		}
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v 失败: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run(userRepo, "init", "-q")
	if err := os.WriteFile(filepath.Join(userRepo, "README.md"), []byte("我的 README\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userRepo, ".gitignore"), []byte(".stele.lock\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(userRepo, "add", "-A")
	run(userRepo, "commit", "-qm", "user commit")
	before := run(userRepo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(userRepo, "README.md"), []byte("用户自己的未提交改动\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 记忆里也放一个同名文件 README.md：旧实现会 git add 到用户索引里。
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, "README.md"), []byte("# 记忆正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_DIR", filepath.Join(userRepo, ".git"))
	t.Setenv("GIT_WORK_TREE", userRepo)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(userRepo, ".git", "index"))

	code, out, errOut := runCLI(t, "", "sync")
	if code != 0 {
		t.Fatalf("sync 应成功: code=%d out=%s err=%s", code, out, errOut)
	}
	// 用户仓库：HEAD 没动，未提交改动还在（没被提交）。
	if got := run(userRepo, "rev-parse", "HEAD"); got != before {
		t.Fatalf("用户仓库的 HEAD 被 stele 动了: %s -> %s", before, got)
	}
	if got := run(userRepo, "status", "--porcelain"); !strings.Contains(got, "README.md") {
		t.Fatalf("用户仓库的未提交改动被提交掉了: %q", got)
	}
	// 记忆仓库：提交落在它自己身上。
	if _, err := os.Stat(filepath.Join(gdir, ".git")); err != nil {
		t.Fatalf("记忆目录里应有自己的 .git: %v", err)
	}
	if got := run(gdir, "log", "--oneline"); !strings.Contains(got, "stele sync") {
		t.Fatalf("记忆仓库里应有 stele sync 的提交: %q", got)
	}
}

// --json 时 stdout 必须是纯 JSON（说明文字走 stderr）——否则 `stele sync --json | jq`
// 在最常见的「第二次没有变更」路径上直接解析失败。
func TestSyncJSONStdoutIsPureJSON(t *testing.T) {
	gitEnv(t)
	_, _ = setup(t)
	// 第一遍：真的提交。
	code, out, _ := runCLI(t, "", "sync", "--json")
	if code != 0 {
		t.Fatalf("首次 sync --json 失败: code=%d\n%s", code, out)
	}
	var first map[string]any
	if err := json.Unmarshal([]byte(out), &first); err != nil {
		t.Fatalf("首次 sync --json 的 stdout 不是合法 JSON: %v\n%s", err, out)
	}
	if first["committed"] != true {
		t.Fatalf("首次应 committed=true: %v", first)
	}
	// 第二遍：没有变更——旧实现在 JSON 前面多打一行「没有变更，无需同步。」。
	code, out, _ = runCLI(t, "", "sync", "--json")
	if code != 0 {
		t.Fatalf("再次 sync --json 失败: code=%d\n%s", code, out)
	}
	var second map[string]any
	if err := json.Unmarshal([]byte(out), &second); err != nil {
		t.Fatalf("无变更时 stdout 不是合法 JSON: %v\n%s", err, out)
	}
	if second["committed"] != false {
		t.Fatalf("无变更时应 committed=false: %v", second)
	}
	// dry-run 同理。
	code, out, _ = runCLI(t, "", "sync", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("dry-run --json 失败: code=%d\n%s", code, out)
	}
	var dry map[string]any
	if err := json.Unmarshal([]byte(out), &dry); err != nil {
		t.Fatalf("dry-run 时 stdout 不是合法 JSON: %v\n%s", err, out)
	}
	if dry["dry_run"] != true {
		t.Fatalf("dry-run 应 dry_run=true: %v", dry)
	}
}

// 读不动的记忆文件不能让 sync 静默跳过：那样「已同步 N 个文件」是假的，
// 这份文件也从此既不提交也不扫描。
func TestSyncRefusesUnreadableFile(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("权限模型不同，跳过")
	}
	gitEnv(t)
	home, _ := setup(t)
	if _, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "正常条目", "--when", "触发", "正文。"); errOut != "" {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	locked := filepath.Join(home, "global", "锁住的.md")
	if err := os.WriteFile(locked, []byte("---\ntitle: 锁住\nwhen: 触发\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Skipf("改不了权限: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o400) })

	code, out, errOut := runCLI(t, "", "sync")
	if code == 0 {
		t.Fatalf("有读不动的文件时不该报成功:\n%s", out)
	}
	if !strings.Contains(errOut, "锁住的.md") {
		t.Fatalf("错误信息应指出是哪个文件:\n%s", errOut)
	}
}

// config 注入家族（GIT_CONFIG_COUNT / GIT_CONFIG_KEY_n / GIT_CONFIG_PARAMETERS）
// 能把 core.hooksPath 指到外部目录，让 sync 执行别人的钩子——和 GIT_DIR 同一类
// 优先级问题，必须一起清掉。
func TestSyncIgnoresGitConfigEnvInjection(t *testing.T) {
	gitEnv(t)
	home, work := setup(t)
	if _, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "发版审批", "--when", "触发", "找小周。"); errOut != "" {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	hooks := filepath.Join(work, "hooks")
	if err := os.MkdirAll(hooks, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(work, "hook-ran")
	script := filepath.Join(hooks, "post-commit")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", hooks)
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.hooksPath="+hooks+"'")

	code, out, errOut := runCLI(t, "", "sync")
	if code != 0 {
		t.Fatalf("sync 应成功: code=%d out=%s err=%s", code, out, errOut)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("外部 post-commit 钩子被执行了：config 注入变量没清干净")
	}
	_ = home
}

// sync 报密钥命中时打印的是磁盘上的真实文件名——带控制字符时要转义。
func TestSyncSecretHitEscapesFileName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不允许文件名含控制字符")
	}
	gitEnv(t)
	home := t.TempDir()
	t.Setenv(store.HomeEnv, home)
	dir := filepath.Join(home, "global")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := "带\x1b[31m密钥.md"
	body := "sk-abcdefghijklmnopqrstuvwxyz0123456789ABCD\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLI(t, "", "sync")
	if code == 0 {
		t.Fatal("命中密钥时 sync 应失败")
	}
	if strings.Contains(errOut, "\x1b") {
		t.Fatalf("密钥命中行不该带裸 ESC:\n%q", errOut)
	}
	if !strings.Contains(errOut, `\x1b`) {
		t.Fatalf("应把控制字符转成可见形式:\n%q", errOut)
	}
}

// .gitignore 必须忽略实现真正产生的临时文件前缀：
// 原子写是 .stele-tmp-*，改名中间态是 .stele-trash-*（原来的 "*.tmp" 一条都匹配不到）。
func TestSyncGitignoreMatchesRealTempPrefixes(t *testing.T) {
	gitEnv(t)
	home := t.TempDir()
	t.Setenv(store.HomeEnv, home)
	if code, _, errOut := runCLI(t, "", "sync"); code != 0 {
		t.Fatalf("sync 失败: %d %s", code, errOut)
	}
	data, err := os.ReadFile(filepath.Join(home, "global", ".gitignore"))
	if err != nil {
		t.Fatalf("应生成 .gitignore: %v", err)
	}
	for _, want := range []string{".stele.lock", ".stele-tmp-*", ".stele-trash-*"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf(".gitignore 应含 %q:\n%s", want, data)
		}
	}
}

// 老安装已有的 .gitignore 是旧内容（*.tmp），sync 时也要升级成正确的前缀。
func TestSyncUpgradesOldGitignore(t *testing.T) {
	gitEnv(t)
	home := t.TempDir()
	t.Setenv(store.HomeEnv, home)
	dir := filepath.Join(home, "global")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := ".stele.lock\n*.tmp\n.stele-trash-*\n"
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI(t, "", "sync"); code != 0 {
		t.Fatalf("sync 失败: %d %s", code, errOut)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != ".stele.lock\n.stele-tmp-*\n.stele-trash-*\n" {
		t.Fatalf("旧版 .gitignore 应被升级: %q", string(data))
	}
}

// 用户自己改过的 .gitignore 不该被 sync 覆盖。
func TestSyncKeepsCustomGitignore(t *testing.T) {
	gitEnv(t)
	home := t.TempDir()
	t.Setenv(store.HomeEnv, home)
	dir := filepath.Join(home, "global")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	custom := "# 我自己的忽略规则\n*.bak\n"
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI(t, "", "sync"); code != 0 {
		t.Fatalf("sync 失败: %d %s", code, errOut)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != custom {
		t.Fatalf("用户自定义的 .gitignore 不该被覆盖: %q", string(data))
	}
}

// 预暂存在仓库索引里的无关文件不能被 sync 一起提交（git commit 默认提交整个暂存区，
// 会绕过密钥扫描与「显式清单」的承诺）。
func TestSyncIgnoresPreStagedFiles(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "先有一条", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("首次 sync 失败: %s", errOut)
	}
	gdir := filepath.Join(home, "global")
	// 往仓库里放一个无关文件并预先 git add（含未扫描内容）。
	junk := "secretish.txt"
	if err := os.WriteFile(filepath.Join(gdir, junk), []byte("sk-abcdefghijklmnopqrstuvwxyz0123456789ABCD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) string {
		t.Helper()
		// core.quotepath=false：否则中文文件名输出成八进制转义，断言对不上。
		full := append([]string{"-c", "core.quotepath=false"}, args...)
		cmd := exec.Command("git", full...)
		cmd.Dir = gdir
		cmd.Env = append(os.Environ(), "HOME="+home)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v 失败: %v\n%s", args, err, out)
		}
		return string(out)
	}
	runGit("add", "--", junk)
	// 再写一条新记忆并 sync。
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "新记忆", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	if code, out, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("sync 失败: %d\n%s\n%s", code, out, errOut)
	}
	files := runGit("show", "--name-only", "--pretty=format:", "HEAD")
	if strings.Contains(files, junk) {
		t.Fatalf("预暂存的无关文件不该进提交:\n%s", files)
	}
	if !strings.Contains(files, "新记忆.md") {
		t.Fatalf("扫描清单里的文件应进提交:\n%s", files)
	}
	// 用户自己暂存的东西仍留在暂存区，不被我们清掉。
	staged := runGit("diff", "--cached", "--name-only")
	if !strings.Contains(staged, junk) {
		t.Fatalf("用户预暂存的文件应原样留在暂存区:\n%s", staged)
	}
}

// 软链不是记忆：sync 不扫描、不提交、不因悬空软链失败（与 ls / 写路径同口径）。
func TestSyncSkipsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 软链语义不同")
	}
	gitEnv(t)
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("---\ntitle: 外部\nwhen: x\n---\n\nsk-abcdefghijklmnopqrstuvwxyz0123456789ABCD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(gdir, "hostlink.md")); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "nowhere.md"), filepath.Join(gdir, "dangling.md")); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("sync 不该因软链失败: %d\n%s", code, out)
	}
	cmd := exec.Command("git", "ls-files")
	cmd.Dir = gdir
	cmd.Env = append(os.Environ(), "HOME="+home)
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git ls-files 失败: %v\n%s", err, b)
	}
	if strings.Contains(string(b), "hostlink.md") || strings.Contains(string(b), "dangling.md") {
		t.Fatalf("软链不该被提交:\n%s", b)
	}
	if raw, err := os.ReadFile(outside); err != nil || !strings.Contains(string(raw), "外部") {
		t.Fatalf("软链指向的文件不该被动: %v", err)
	}
}

// .gitignore 是软链时拒绝跟随写入（不把内容写进软链指向的文件）。
func TestSyncRefusesSymlinkGitignore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 软链语义不同")
	}
	gitEnv(t)
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("原内容\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(gdir, ".gitignore")); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	if code, _, _ := runCLI(t, "", "sync", "--scope", "global"); code == 0 {
		t.Fatal("软链 .gitignore 时 sync 应失败")
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "原内容\n" {
		t.Fatalf(".gitignore 软链指向的文件不该被改写: %v %q", err, b)
	}
}

// 已同步的记忆被 rm 或改名后，删除/旧名也要进提交，同步仓库不能永远留着旧版本。
func TestSyncCommitsDeletionsAndRenames(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "甲", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "乙", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("首次 sync 失败: %s", errOut)
	}
	gdir := filepath.Join(home, "global")
	lsFiles := func() string {
		t.Helper()
		cmd := exec.Command("git", "-c", "core.quotepath=false", "ls-files")
		cmd.Dir = gdir
		cmd.Env = append(os.Environ(), "HOME="+home)
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git ls-files 失败: %v\n%s", err, b)
		}
		return string(b)
	}
	// rm 甲。
	_, out, _ := runCLI(t, "", "cat", "甲", "--scope", "global")
	etag := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "etag: ") {
			etag = strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "etag: "), " ", 2)[0])
		}
	}
	if code, _, errOut := runCLI(t, "", "rm", "甲", "--scope", "global", "--etag", etag); code != 0 {
		t.Fatalf("rm 失败: %s", errOut)
	}
	// 乙改名成 丙。
	_, out, _ = runCLI(t, "", "cat", "乙", "--scope", "global")
	etag = ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "etag: ") {
			etag = strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "etag: "), " ", 2)[0])
		}
	}
	if code, _, errOut := runCLI(t, "", "edit", "乙", "--scope", "global", "--etag", etag, "--title", "丙"); code != 0 {
		t.Fatalf("改名失败: %s", errOut)
	}
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("sync 失败: %s", errOut)
	}
	files := lsFiles()
	if strings.Contains(files, "甲.md") {
		t.Fatalf("已删的 甲.md 不该还在 git 索引里:\n%s", files)
	}
	if strings.Contains(files, "乙.md") {
		t.Fatalf("改名前的 乙.md 不该还在 git 索引里:\n%s", files)
	}
	if !strings.Contains(files, "丙.md") {
		t.Fatalf("改名后的 丙.md 应在:\n%s", files)
	}
	// 同步后工作区干净（没有残留的 D）。
	status := exec.Command("git", "status", "--porcelain")
	status.Dir = gdir
	status.Env = append(os.Environ(), "HOME="+home)
	if b, err := status.CombinedOutput(); err != nil || strings.TrimSpace(string(b)) != "" {
		t.Fatalf("sync 后工作区应干净: %v\n%s", err, b)
	}
}

// 保留名（MEMORY.md 之类）与 ls 同口径：sync 不扫描、不提交。
func TestSyncSkipsReservedNames(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, "MEMORY.md"), []byte("sk-abcdefghijklmnopqrstuvwxyz0123456789ABCD\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("保留名不该让 sync 失败（ls 也不把它当记忆）: %d\n%s\n%s", code, out, errOut)
	}
}

// dry-run 也要发现 .gitignore 不是普通文件（真跑会失败，dry-run 不能报成功）。
func TestSyncDryRunChecksGitignore(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(gdir, ".gitignore"), 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global", "--dry-run"); code == 0 || !strings.Contains(errOut, "不是普通文件") {
		t.Fatalf("dry-run 应报 .gitignore 不是普通文件: %d %s", code, errOut)
	}
}

// 首次 sync（还没有 HEAD）时，用户已预暂存的无关文件不能被带进初始提交。
func TestSyncFirstCommitIgnoresPreStaged(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = gdir
		cmd.Env = append(os.Environ(), "HOME="+home)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败: %v\n%s", args, err, b)
		}
	}
	runGit("init", "-q")
	if err := os.WriteFile(filepath.Join(gdir, "junk.txt"), []byte("无关文件\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "--", "junk.txt")
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("首次 sync 失败: %s", errOut)
	}
	cmd := exec.Command("git", "-c", "core.quotepath=false", "show", "--name-only", "--format=", "HEAD")
	cmd.Dir = gdir
	cmd.Env = append(os.Environ(), "HOME="+home)
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git show 失败: %v\n%s", err, b)
	}
	if strings.Contains(string(b), "junk.txt") {
		t.Fatalf("首次提交不该带上预暂存的 junk.txt:\n%s", b)
	}
	if !strings.Contains(string(b), ".gitignore") {
		t.Fatalf("首次提交应含 .gitignore:\n%s", b)
	}
	// 预暂存仍在真实索引里（没被丢掉）。
	cmd = exec.Command("git", "diff", "--cached", "--name-only")
	cmd.Dir = gdir
	cmd.Env = append(os.Environ(), "HOME="+home)
	if b, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(b), "junk.txt") {
		t.Fatalf("预暂存的 junk.txt 应仍在真实索引里: %v\n%s", err, b)
	}
}

// 临时索引目录不能留在 TMPDIR 里（成功与失败都要清）。
func TestSyncCleansTempIndexDir(t *testing.T) {
	gitEnv(t)
	_, _ = setup(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "清理", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("sync 失败: %s", errOut)
	}
	// 提交失败路径也要清：仓库级 useConfigOnly 让 commit 因缺身份失败。
	home2, _ := setup(t)
	gdir := filepath.Join(home2, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "失败清理", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	if code, _, _ := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("先建仓库失败")
	}
	// 用恒失败的 pre-commit hook 让 commit 失败。
	hook := filepath.Join(gdir, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runCLI(t, "", "add", "--scope", "global", "--title", "再来一条", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写第二条记忆失败")
	}
	if code, _, _ := runCLI(t, "", "sync", "--scope", "global"); code == 0 {
		t.Fatalf("pre-commit 失败时 sync 应失败")
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "stele-sync-idx-") {
			t.Fatalf("临时索引目录没清掉: %s", e.Name())
		}
	}
}

// 并发 sync 不能互撞：首次初始化时两个进程同时 git init 会有一个失败
// （cannot copy templates/description: File exists）。现在真跑在目录锁内串行。
func TestConcurrentSyncSerializes(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "并发", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	// 直接用 CLI 的两个进程会很慢；这里在同一进程里起两个 runSync 协程，
	// 锁是 flock（按 fd），同进程两个 fd 也会互斥。
	bin := []string{"sync", "--scope", "global"}
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var out, errOut strings.Builder
			codes[i] = run(bin, &out, &errOut, strings.NewReader(""))
		}(i)
	}
	wg.Wait()
	if codes[0] != 0 || codes[1] != 0 {
		t.Fatalf("并发 sync 应都成功: %v", codes)
	}
	gdir := filepath.Join(home, "global")
	cmd := exec.Command("git", "-c", "core.quotepath=false", "log", "--oneline")
	cmd.Dir = gdir
	cmd.Env = append(os.Environ(), "HOME="+home)
	if b, err := cmd.CombinedOutput(); err != nil || strings.Count(string(b), "\n") < 1 {
		t.Fatalf("应至少有一个提交: %v\n%s", err, b)
	}
}

// 用户自定义 .gitignore 时，锁文件不能被显示成未跟踪文件（写进 .git/info/exclude）。
func TestSyncCustomGitignoreKeepsLockIgnored(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, ".gitignore"), []byte("# 我的规则\\n*.bak\\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "甲", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("sync 失败: %s", errOut)
	}
	// 用户的 .gitignore 不该被改写。
	got, _ := os.ReadFile(filepath.Join(gdir, ".gitignore"))
	if string(got) != "# 我的规则\\n*.bak\\n" {
		t.Fatalf("自定义 .gitignore 不该被改: %q", got)
	}
	// 再跑一次 sync（锁文件已存在）后工作区仍然干净。
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("第二次 sync 失败: %s", errOut)
	}
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = gdir
	cmd.Env = append(os.Environ(), "HOME="+home)
	if b, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(b)) != "" {
		t.Fatalf("自定义 .gitignore 时工作区应干净（锁文件不该是 ??）: %v\\n%s", err, b)
	}
}

// 提交清单里的文件名必须按字面传给 git：名为 `*.md` 的记忆不能让 git 递归吃掉
// 子目录里未扫描的文件（那会绕过密钥扫描），`:(magic)`/`?`/`[` 也不能让 sync 失败。
func TestSyncTreatsFileNamesLiterally(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 文件名不允许 * ? : 等字符（[ 合法）")
	}
	gitEnv(t)
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(filepath.Join(gdir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	// 子目录里放一个带密钥、从未经过扫描的文件。
	secret := "---\ntitle: nested\nwhen: w\n---\n\nAKIAIOSFODNN7EXAMPLE\n"
	if err := os.WriteFile(filepath.Join(gdir, "sub", "nested.md"), []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	// 名字本身是 glob 的记忆。
	if err := os.WriteFile(filepath.Join(gdir, "*.md"), []byte("---\ntitle: star\nwhen: w\n---\n\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 名字带 git magic 前缀 / glob 元字符的记忆。
	odd := []string{":(icase)x.md", "a?b.md", "a[1].md"}
	for _, name := range odd {
		if err := os.WriteFile(filepath.Join(gdir, name), []byte("---\ntitle: m\nwhen: w\n---\n\nb\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("含 glob/magic 文件名的目录 sync 应成功: %d\n%s", code, errOut)
	}
	cmd := exec.Command("git", "-c", "core.quotepath=false", "show", "--name-only", "--format=", "HEAD")
	cmd.Dir = gdir
	cmd.Env = append(os.Environ(), "HOME="+home)
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git show 失败: %v\n%s", err, b)
	}
	files := string(b)
	if strings.Contains(files, "sub/nested.md") {
		t.Fatalf("子目录里未扫描的文件被带进了提交:\n%s", files)
	}
	for _, want := range append([]string{"*.md"}, odd...) {
		if !strings.Contains(files, want) {
			t.Fatalf("提交里应有 %q（按字面）:\n%s", want, files)
		}
	}
}

// GIT_CONFIG_GLOBAL / GIT_CONFIG_SYSTEM 指向别处的配置时，不能被拿来设 core.hooksPath
// 让 sync 的 commit 执行外部钩子（与 GIT_CONFIG_COUNT/PARAMETERS 同一类注入）。
func TestSyncIgnoresRedirectedGitConfig(t *testing.T) {
	gitEnv(t)
	_, _ = setup(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "甲", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写记忆失败: %s", errOut)
	}
	marker := filepath.Join(t.TempDir(), "hook-ran")
	hookDir := t.TempDir()
	hook := filepath.Join(hookDir, "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[core]\n\thooksPath = "+hookDir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_SYSTEM", cfg)
	if code, _, errOut := runCLI(t, "", "sync", "--scope", "global"); code != 0 {
		t.Fatalf("sync 失败: %s", errOut)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("GIT_CONFIG_GLOBAL 被用来执行外部钩子了（应被剔除）")
	}
}

// 首跑没有 global 记忆时仍建立只含 .gitignore 的基线提交。
// 这是有意行为：没有 HEAD，首次 --push 无法建立远端跟踪分支。
func TestSyncEmptyGlobalPushesBaselineCommit(t *testing.T) {
	gitEnv(t)
	home, _ := setup(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", remote).CombinedOutput(); err != nil {
		t.Fatalf("init bare: %v %s", err, out)
	}

	code, out, errOut := runCLI(t, "", "sync", "--scope", "global", "--remote", remote, "--push")
	if code != 0 {
		t.Fatalf("空 global 首次 sync --push 应成功: code=%d out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(out, "已同步 0 个文件") || !strings.Contains(out, "已推送到 origin") {
		t.Fatalf("空首跑输出应说明 0 个文件并已推送:\n%s", out)
	}
	gdir := filepath.Join(home, "global")
	if _, err := os.Stat(filepath.Join(gdir, ".git")); err != nil {
		t.Fatalf("应初始化 global git 仓库: %v", err)
	}
	gitignore, err := os.ReadFile(filepath.Join(gdir, ".gitignore"))
	if err != nil {
		t.Fatalf("读取 .gitignore: %v", err)
	}
	for _, want := range []string{".stele.lock", ".stele-tmp-*", ".stele-trash-*"} {
		if !strings.Contains(string(gitignore), want) {
			t.Fatalf(".gitignore 应含 %q: %q", want, gitignore)
		}
	}

	// HEAD 必须只有 .gitignore，不能把全局目录里的隐藏状态或空目录带进去。
	show := exec.Command("git", "show", "--name-only", "--format=", "HEAD")
	show.Dir = gdir
	show.Env = append(os.Environ(), "HOME="+home)
	b, err := show.CombinedOutput()
	if err != nil || strings.TrimSpace(string(b)) != ".gitignore" {
		t.Fatalf("首跑提交应只含 .gitignore: err=%v out=%q", err, b)
	}
	branchCmd := exec.Command("git", "symbolic-ref", "--short", "HEAD")
	branchCmd.Dir = gdir
	branchCmd.Env = append(os.Environ(), "HOME="+home)
	branchOut, err := branchCmd.CombinedOutput()
	branch := strings.TrimSpace(string(branchOut))
	if err != nil || branch == "" {
		t.Fatalf("读不出 stele 初始化分支: err=%v out=%q", err, branchOut)
	}
	count := exec.Command("git", "--git-dir", remote, "rev-list", "--count", "refs/heads/"+branch)
	count.Env = branchCmd.Env
	b, err = count.CombinedOutput()
	if err != nil || strings.TrimSpace(string(b)) != "1" {
		t.Fatalf("远端应建立基线提交: err=%v out=%q", err, b)
	}

	// 第二次没有新文件，不再创建提交。
	code, out, errOut = runCLI(t, "", "sync", "--scope", "global", "--push")
	if code != 0 || !strings.Contains(out, "没有变更，远端已是最新") {
		t.Fatalf("第二次空 sync 应报远端最新: code=%d out=%s err=%s", code, out, errOut)
	}
	count = exec.Command("git", "--git-dir", remote, "rev-list", "--count", "refs/heads/"+branch)
	count.Env = branchCmd.Env
	b, err = count.CombinedOutput()
	if err != nil || strings.TrimSpace(string(b)) != "1" {
		t.Fatalf("第二次不应新增提交: err=%v out=%q", err, b)
	}
}
