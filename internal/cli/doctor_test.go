package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"stele/internal/store"
)

func writeGlobalFile(t *testing.T, home, name, content string) {
	t.Helper()
	dir := filepath.Join(home, "global")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDoctorHealthyDir(t *testing.T) {
	home, _ := setup(t)
	writeGlobalFile(t, home, "发版审批.md", "---\ntitle: 发版审批\nwhen: 涉及生产发布时触发\n---\n\n找小周审批。\n")

	code, out, errOut := runCLI(t, "", "doctor", "--scope", "global")
	if code != 0 {
		t.Fatalf("doctor 退出码 = %d, stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "记忆目录健康") {
		t.Fatalf("应报健康:\n%s", out)
	}

	code, out, _ = runCLI(t, "", "doctor", "--scope", "global", "--json")
	if code != 0 || !strings.Contains(out, `"ok":true`) {
		t.Fatalf("--json 应给出 ok:true，实际 code=%d out=%s", code, out)
	}
}

func TestDoctorReportsMissingFields(t *testing.T) {
	home, _ := setup(t)
	// 既没有 frontmatter title、也没有 "# " 标题行。
	writeGlobalFile(t, home, "无标题.md", "只有正文没有标题\n")
	// 有标题，但正文为空 → 缺 when。
	writeGlobalFile(t, home, "只有标题.md", "---\ntitle: 只有标题\n---\n\n")

	code, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if code != 1 {
		t.Fatalf("发现问题时应 exit 1，实际 %d", code)
	}
	if !strings.Contains(out, "global/无标题.md: 缺标题") {
		t.Fatalf("应报告缺标题:\n%s", out)
	}
	if !strings.Contains(out, "global/只有标题.md: 缺 when") {
		t.Fatalf("应报告缺 when:\n%s", out)
	}
	if !strings.Contains(out, "问题 1 条") {
		t.Fatalf("问题数不对:\n%s", out)
	}
}

func TestDoctorReportsOversizeBadNameAndReserved(t *testing.T) {
	home, _ := setup(t)
	big := strings.Repeat("这是一段很长的正文。", 6000) // > 64KB
	writeGlobalFile(t, home, "大文件.md", "---\ntitle: 大文件\nwhen: 触发\n---\n\n"+big)
	writeGlobalFile(t, home, "两个 空格.md", "---\ntitle: 空格\nwhen: 触发\n---\n\n正文\n")
	writeGlobalFile(t, home, "MEMORY.md", "# v0.1 时代的索引残留\n")

	code, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if code != 1 {
		t.Fatalf("发现问题时应 exit 1，实际 %d", code)
	}
	if !strings.Contains(out, "global/大文件.md: 过大（") {
		t.Fatalf("应报告超长:\n%s", out)
	}
	if !strings.Contains(out, "global/两个 空格.md: 文件名含前导/尾随空格") {
		t.Fatalf("应报告文件名不规范:\n%s", out)
	}
	if !strings.Contains(out, "global/MEMORY.md: 文件名是 v0.1 的索引保留名") {
		t.Fatalf("应识别保留名:\n%s", out)
	}
}

func TestDoctorReportsSecretWithoutEcho(t *testing.T) {
	home, _ := setup(t)
	writeGlobalFile(t, home, "泄漏.md", "---\ntitle: 泄漏\nwhen: 触发\n---\n\ntoken ghp_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789\n")

	code, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if code != 1 {
		t.Fatalf("发现问题时应 exit 1，实际 %d", code)
	}
	if !strings.Contains(out, "global/泄漏.md: 命中密钥规则 github_token") {
		t.Fatalf("应报告密钥命中:\n%s", out)
	}
	if strings.Contains(out, "ghp_AbCdEf") {
		t.Fatalf("不应回显密钥原文:\n%s", out)
	}
}

func TestLockRemediationQuotesPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		path := `C:\Users\John Doe\.stele\global\.stele.lock`
		if got, want := lockRemediation(path, true), `rmdir "`+path+`"`; got != want {
			t.Fatalf("Windows 目录命令 = %q, want %q", got, want)
		}
		if got, want := lockRemediation(path, false), `del "`+path+`"`; got != want {
			t.Fatalf("Windows 文件命令 = %q, want %q", got, want)
		}
		return
	}
	path := "/tmp/John Doe's/.stele/global/.stele.lock"
	if got, want := lockRemediation(path, true), `rmdir -- '/tmp/John Doe'\''s/.stele/global/.stele.lock'`; got != want {
		t.Fatalf("POSIX 目录命令 = %q, want %q", got, want)
	}
	if got, want := lockRemediation(path, false), `rm -- '/tmp/John Doe'\''s/.stele/global/.stele.lock'`; got != want {
		t.Fatalf("POSIX 文件命令 = %q, want %q", got, want)
	}
}

func TestDoctorReportsNonRegularLockFile(t *testing.T) {
	home, _ := setup(t)
	writeGlobalFile(t, home, "正常.md", "---\ntitle: 正常\nwhen: 涉及测试时触发\n---\n\n正文\n")
	dir := filepath.Join(home, "global")
	lockPath := filepath.Join(dir, store.LockFileName)

	// 目录锁：Stat 与 Lstat 都能发现非普通，这里同时验证修复命令指向 rmdir。
	if err := os.Mkdir(lockPath, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, "", "doctor", "--scope", "global")
	if code != 1 {
		t.Fatalf("非普通锁文件应让 doctor exit 1，实际 %d out=%s stderr=%s", code, out, errOut)
	}
	if !strings.Contains(out, "global/.stele.lock: 锁文件不是常规文件") || !strings.Contains(out, lockRemediation(lockPath, true)) {
		t.Fatalf("应点名锁文件并给出目录修复命令:\n%s", out)
	}
	code, out, errOut = runCLI(t, "", "doctor", "--scope", "global", "--json")
	if code != 1 || !strings.Contains(out, `"ok":false`) {
		t.Fatalf("--json 应让异常锁文件返回 1，code=%d out=%s stderr=%s", code, out, errOut)
	}
	var parsed struct {
		OK     bool          `json:"ok"`
		Issues []doctorIssue `json:"issues"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("--json 应可解析：%v\n%s", err, out)
	}
	found := false
	for _, issue := range parsed.Issues {
		if issue.Kind == "bad_lock" {
			found = true
			if issue.Scope != "global" || issue.File != store.LockFileName || issue.Advisory {
				t.Fatalf("bad_lock 应是 global/.stele.lock 阻断项：%+v", issue)
			}
		}
	}
	if !found {
		t.Fatalf("--json 应包含 bad_lock：%s", out)
	}

	// 普通锁文件是写入留下的正常中间态，不能报异常。
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, []byte("locked"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "doctor", "--scope", "global")
	if code != 0 || strings.Contains(out, "bad_lock") || strings.Contains(out, "锁文件不是常规文件") {
		t.Fatalf("普通锁文件应被 doctor 忽略，code=%d out=%s stderr=%s", code, out, errOut)
	}
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}

	// 指向普通文件的软链只有 Lstat 能识破；用 Stat 会把它误判为健康。
	target := filepath.Join(home, "outside.md")
	if err := os.WriteFile(target, []byte("not a lock"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, lockPath); err != nil {
		t.Skipf("平台不支持软链: %v", err)
	}
	code, out, errOut = runCLI(t, "", "doctor", "--scope", "global")
	if code != 1 {
		t.Fatalf("软链锁文件应让 doctor exit 1，实际 %d out=%s stderr=%s", code, out, errOut)
	}
	if !strings.Contains(out, "锁文件不是常规文件") || !strings.Contains(out, lockRemediation(lockPath, false)) {
		t.Fatalf("应点名软链锁文件并给出 rm 命令:\n%s", out)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "not a lock" {
		t.Fatalf("doctor 不应修改软链目标，content=%q err=%v", string(b), err)
	}
}

// doctor 是只读的：不再有 --fix，也不许改任何文件。
func TestDoctorIsReadOnly(t *testing.T) {
	home, _ := setup(t)
	writeGlobalFile(t, home, "只有标题.md", "---\ntitle: 只有标题\n---\n\n")
	path := filepath.Join(home, "global", "只有标题.md")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if code, _, _ := runCLI(t, "", "doctor", "--scope", "global", "--fix"); code != 2 {
		t.Fatalf("--fix 应作为未知参数被拒，code=%d", code)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("doctor 不应修改文件内容")
	}
	if _, err := os.Stat(filepath.Join(home, "global", "MEMORY.md")); !os.IsNotExist(err) {
		t.Fatal("doctor 不应生成索引文件")
	}
}

// 密钥命中的文件，任何报告都不得回显原文（包括 when 降级值的预览）。
func TestDoctorNeverEchoesSecretInAnyDetail(t *testing.T) {
	home, _ := setup(t)
	writeGlobalFile(t, home, "带密钥.md", "token ghp_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789\n")

	_, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if strings.Contains(out, "ghp_AbCdEf") {
		t.Fatalf("doctor 回显了密钥原文:\n%s", out)
	}
	if !strings.Contains(out, "回退值不展示：该文件命中密钥规则") {
		t.Fatalf("应说明为何不展示降级值:\n%s", out)
	}
}

// 原子写被强杀时留下的临时文件要能被报出来（否则所有用户可见路径都看不见它）。
func TestDoctorReportsAtomicWriteLeftovers(t *testing.T) {
	home, _ := setup(t)
	writeGlobalFile(t, home, "正常.md", "---\ntitle: 正常\nwhen: 触发\n---\n\n正文\n")
	dir := filepath.Join(home, "global")
	if err := os.WriteFile(filepath.Join(dir, ".stele-tmp-123456"), []byte("半截内容"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".stele-trash-999"), []byte("旧内容"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 有目标、内容一致的改名残留（崩溃在「写新文件」与「删 trash」之间）→ unfinished_rename。
	renamedBody := "---\ntitle: r\nwhen: w\n---\n\n新\n"
	if err := os.WriteFile(filepath.Join(dir, "renamed.md"), []byte(renamedBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".stele-trash-renamed.md"), []byte(renamedBody), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if code != 1 {
		t.Fatalf("发现问题时应 exit 1，实际 %d", code)
	}
	if !strings.Contains(out, ".stele-tmp-123456: 原子写中断留下的临时文件") {
		t.Fatalf("应报告原子写残留:\n%s", out)
	}
	if !strings.Contains(out, ".stele-trash-renamed.md: 改名中断留下的残留文件") {
		t.Fatalf("应报告改名残留:\n%s", out)
	}
	if !strings.Contains(out, ".stele-trash-999: 改名中断，且目标记忆已不存在") {
		t.Fatalf("目标已不存在的 trash 应报成 orphan_trash:\n%s", out)
	}
}

// 孤儿项目目录必须看得见（Linux 容器专项也钉着这条），但只能是提示级；
// 当前仓库自己的目录不算孤儿——哪怕这次查的是 --scope global。
func TestDoctorOrphanProjectsAreVisibleAndAdvisory(t *testing.T) {
	home, _ := setupRepo(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "project", "--title", "自己的", "--when", "触发", "正文。"); code != 0 {
		t.Fatalf("写 project 记忆失败: %s", errOut)
	}
	other := filepath.Join(home, "projects", "otherrepo123456")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "别人的记忆.md"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// --scope global：别的仓库目录仍然报出来（看得见），但只是提示级。
	code, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if code != 0 {
		t.Fatalf("孤儿目录是提示级，--scope global 不该失败（exit=%d）:\n%s", code, out)
	}
	if !strings.Contains(out, "otherrepo123456") {
		t.Fatalf("--scope global 也该把别的仓库目录报出来:\n%s", out)
	}
	if !strings.Contains(out, "提示") {
		t.Fatalf("应计入提示而不是问题:\n%s", out)
	}
	// 当前仓库自己的目录不能被报成孤儿（旧实现在 --scope global 时把 cur 算成 ""，
	// 连自己的目录一起报）。按磁盘上的目录名核对。
	projDirs, err := os.ReadDir(filepath.Join(home, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	own := ""
	for _, d := range projDirs {
		if d.Name() != "otherrepo123456" {
			own = d.Name()
		}
	}
	if own == "" {
		t.Fatal("没找到当前仓库的 project 目录")
	}
	if strings.Contains(out, "projects/"+own) {
		t.Fatalf("当前仓库自己的目录（%s）不该被报成孤儿:\n%s", own, out)
	}

	// 全量检查同样只提示，且点名是哪个目录。
	code, out, _ = runCLI(t, "", "doctor", "--scope", "all")
	if code != 0 {
		t.Fatalf("--scope all 也不该因孤儿目录失败（exit=%d）:\n%s", code, out)
	}
	if !strings.Contains(out, "otherrepo123456") {
		t.Fatalf("应指出是哪个目录:\n%s", out)
	}
}

// 不在任何 git 仓库里时，projects/ 下的目录仍要看得见，但不能谎称「不属于当前仓库」。
func TestDoctorOrphanOutsideRepoUsesHonestWording(t *testing.T) {
	home, _ := setup(t) // setup 不建 git 仓库
	other := filepath.Join(home, "projects", "somegone-1234567890")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "孤儿.md"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if code != 0 {
		t.Fatalf("仓库外孤儿目录只是提示级（exit=%d）:\n%s", code, out)
	}
	if !strings.Contains(out, "somegone-1234567890") {
		t.Fatalf("仓库外也要看得见 project 目录:\n%s", out)
	}
	if strings.Contains(out, "不属于当前仓库") {
		t.Fatalf("不在仓库里时不该断言「不属于当前仓库」:\n%s", out)
	}
	if !strings.Contains(out, "不在 git 仓库") {
		t.Fatalf("文案应说明当前不在仓库里:\n%s", out)
	}
}

// 退出码不能随输出格式变化（ADR 0005）：文本模式 exit 1 的情况，--json 也是 1。
func TestDoctorJSONExitCodeMatchesText(t *testing.T) {
	home, _ := setup(t)
	if err := os.MkdirAll(filepath.Join(home, "global"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "global", "带凭证.md"),
		[]byte("token: ghp_0123456789abcdefghijklmnopqrstuvwx\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	codeText, _, _ := runCLI(t, "", "doctor", "--scope", "global")
	if codeText != 1 {
		t.Fatalf("文本模式应 exit 1，实际 %d", codeText)
	}
	codeJSON, outJSON, _ := runCLI(t, "", "doctor", "--scope", "global", "--json")
	if codeJSON != 1 {
		t.Fatalf("--json 与文本模式同码，应 exit 1，实际 %d\n%s", codeJSON, outJSON)
	}
	if !strings.Contains(outJSON, `"ok":false`) {
		t.Fatalf("--json 应报 ok:false:\n%s", outJSON)
	}
}

// 跨作用域同名是受支持的状态（DESIGN §5）：doctor 要报出来，但只能是提示级——
// 否则任何同时用了 project 与 global 的装机都会恒红。
func TestDoctorCrossScopeDupIsAdvisory(t *testing.T) {
	setupRepo(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "project", "--title", "同名条目", "--when", "触发", "项目那份。"); code != 0 {
		t.Fatalf("写入 project 失败: %s", errOut)
	}
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "同名条目", "--when", "触发", "全局那份。"); code != 0 {
		t.Fatalf("写入 global 失败: %s", errOut)
	}

	code, out, _ := runCLI(t, "", "doctor", "--scope", "all")
	if code != 0 {
		t.Fatalf("跨作用域同名是提示级，不该让 doctor 失败（exit=%d）:\n%s", code, out)
	}
	if !strings.Contains(out, "跨作用域同名") {
		t.Fatalf("仍应把同名报出来:\n%s", out)
	}
	if !strings.Contains(out, "提示 1 条") {
		t.Fatalf("应计入提示而不是问题:\n%s", out)
	}

	// 真有阻断问题时仍然要红。
	home := os.Getenv("STELE_HOME")
	if err := os.WriteFile(filepath.Join(home, "global", "带凭证2.md"),
		[]byte("aws_secret_access_key: wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runCLI(t, "", "doctor", "--scope", "all")
	if code != 1 {
		t.Fatalf("命中密钥应 exit 1，实际 %d:\n%s", code, out)
	}
}

// 读不动的记忆文件：ls 与 doctor 都要报出来，不能让体检本身挂掉。
func TestUnreadableMemoryFileIsReported(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("权限模型不同，跳过")
	}
	home, _ := setup(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "正常条目", "--when", "触发", "正文。"); code != 0 {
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

	// ls：能读到的照常列出来，读不动的点名（stderr），退出码非 0。
	code, out, errOut := runCLI(t, "", "ls", "--scope", "global")
	if code == 0 {
		t.Fatalf("有读不动的文件时 ls 不该报成功:\n%s", out)
	}
	if !strings.Contains(out, "正常条目") {
		t.Fatalf("读得到的条目仍应列出:\n%s", out)
	}
	if !strings.Contains(errOut, "锁住的.md") {
		t.Fatalf("应点名读不动的文件:\n%s", errOut)
	}

	// doctor：单列 unreadable（提示级），且不因它挂掉。
	code, out, errOut = runCLI(t, "", "doctor", "--scope", "global")
	if code != 0 {
		t.Fatalf("读不动只是提示级，doctor 不该失败（exit=%d）:\n%s\n%s", code, out, errOut)
	}
	if !strings.Contains(out, "unreadable") && !strings.Contains(out, "锁住的.md") {
		t.Fatalf("doctor 应报出读不动的文件:\n%s", out)
	}
}

// 记忆目录读不了（路径不是目录）不是「目录不存在」：体检不能报「健康」。
func TestDoctorReportsUnreadableDir(t *testing.T) {
	home, _ := setup(t)
	notDir := filepath.Join(home, "not-a-dir")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(store.HomeEnv, notDir)
	code, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if code != 0 {
		t.Fatalf("目录读不了属提示级，doctor 不该失败（exit=%d）:\n%s", code, out)
	}
	if strings.Contains(out, "记忆目录健康") {
		t.Fatalf("目录读不了时不该报「记忆目录健康」:\n%s", out)
	}
	if !strings.Contains(out, "读不了") {
		t.Fatalf("应说明目录读不了:\n%s", out)
	}
}

// 跨作用域同名要报真实文件名：大小写敏感文件系统上文件叫 Topic.md，
// 报小写 id（topic）会让人照着找不到文件。
func TestCrossScopeDupReportsRealFileName(t *testing.T) {
	home, _ := setupRepo(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "project", "--title", "Topic", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("写 project 记忆失败: %s", errOut)
	}
	// global 侧放一个大小写不同的同名文件（映射到同一个 id）。
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, "topic.md"),
		[]byte("---\ntitle: Topic\nwhen: 触发\n---\n\n另一份正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, "", "doctor", "--scope", "all", "--json")
	if code != 0 {
		t.Fatalf("跨作用域同名是提示级，doctor 不该失败（exit=%d）:\n%s\n%s", code, out, errOut)
	}
	var payload struct {
		Issues []struct {
			Kind   string `json:"kind"`
			File   string `json:"file"`
			Detail string `json:"detail"`
		} `json:"issues"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("doctor --json 不是合法 JSON: %v\n%s", err, out)
	}
	found := false
	for _, it := range payload.Issues {
		if it.Kind != "cross_scope_dup" {
			continue
		}
		found = true
		if it.File != "Topic.md" {
			t.Fatalf("应报真实文件名 Topic.md，实际 %q", it.File)
		}
		if !strings.Contains(it.Detail, "global/topic.md") {
			t.Fatalf("Detail 应列出真实的文件名（global/topic.md），实际 %q", it.Detail)
		}
	}
	if !found {
		t.Fatalf("应报出跨作用域同名:\n%s", out)
	}
}

// 目录读不了（chmod 000）时 doctor 不能整体失败：要报 dir_unreadable（提示级）、
// 其它作用域照常查完。
func TestDoctorContinuesWhenScopeDirUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("权限模型不同，跳过")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, "ok.md"), []byte("---\ntitle: 全局\nwhen: 触发\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(gdir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(gdir, 0o700) })
	code, out, errOut := runCLI(t, "", "doctor", "--scope", "global")
	if code != 0 {
		t.Fatalf("读不了的目录是提示级，应 exit 0，实际 %d（%s）", code, errOut)
	}
	if !strings.Contains(out, "读不了") {
		t.Fatalf("提示应说清读不了:\n%s", out)
	}
	if strings.Contains(out, "global//") {
		t.Fatalf("目录的绝对路径不该拼在作用域前缀后面（global//tmp/...）:\n%s", out)
	}
	code, out, errOut = runCLI(t, "", "doctor", "--scope", "global", "--json")
	if code != 0 {
		t.Fatalf("json 模式同码，实际 %d（%s）", code, errOut)
	}
	if !strings.Contains(out, "dir_unreadable") {
		t.Fatalf("json 里应有 dir_unreadable:\n%s", out)
	}
}

// find 读不动的文件要报到 stderr 并返回非 0——不能静默少结果。
func TestFindReportsUnreadableFile(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("权限模型不同，跳过")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, "ok.md"), []byte("---\ntitle: 能读的\nwhen: 触发\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(gdir, "locked.md")
	if err := os.WriteFile(locked, []byte("---\ntitle: 读不动\nwhen: 触发\n---\n\n正文\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o600) })

	code, out, errOut := runCLI(t, "", "find", "正文", "--scope", "global")
	if code != 1 {
		t.Fatalf("有读不动的文件时 find 应 exit 1，实际 %d", code)
	}
	if !strings.Contains(errOut, "locked.md") {
		t.Fatalf("stderr 应点名读不动的文件:\n%s", errOut)
	}
	if strings.Contains(errOut, "ok.md") {
		t.Fatalf("能读的文件不该被点名:\n%s", errOut)
	}
	if !strings.Contains(out, "能读的") {
		t.Fatalf("能读的条目应照常返回:\n%s", out)
	}
	// --json 的 stdout 必须仍是纯 JSON。
	code, out, _ = runCLI(t, "", "find", "正文", "--scope", "global", "--json")
	if code != 1 {
		t.Fatalf("json 模式同码，实际 %d", code)
	}
	var parsed []map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("stdout 应是纯 JSON: %v\n%s", err, out)
	}
	// --stats 一起用时也要先输出完整对象，再按读失败返回同码。
	code, out, _ = runCLI(t, "", "find", "正文", "--scope", "global", "--stats", "--json")
	if code != 1 {
		t.Fatalf("--stats json 模式也应同码，实际 %d", code)
	}
	var stats struct {
		Total   int              `json:"total"`
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &stats); err != nil {
		t.Fatalf("--stats stdout 应是纯 JSON 对象: %v\n%s", err, out)
	}
	if stats.Total != 1 || len(stats.Results) != 1 {
		t.Fatalf("--stats 应只统计能读的条目: %+v", stats)
	}
}
