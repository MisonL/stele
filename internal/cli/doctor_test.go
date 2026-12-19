package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if !strings.Contains(out, "global/两个 空格.md: 文件名含空格") {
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

	code, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if code != 1 {
		t.Fatalf("发现问题时应 exit 1，实际 %d", code)
	}
	if !strings.Contains(out, ".stele-tmp-123456: 原子写中断留下的临时文件") {
		t.Fatalf("应报告原子写残留:\n%s", out)
	}
	if !strings.Contains(out, ".stele-trash-999: 改名中断留下的残留文件") {
		t.Fatalf("应报告改名残留:\n%s", out)
	}
}

// --scope global 不该把 projects/ 下的目录报成问题：那些目录不在这次检查的
// 范围内，也没有「当前仓库」可比（跨仓库使用时每次都会红）。
func TestDoctorGlobalScopeIgnoresOtherProjectDirs(t *testing.T) {
	home, _ := setupRepo(t)
	other := filepath.Join(home, "projects", "otherrepo123456")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "别人的记忆.md"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, _ := runCLI(t, "", "doctor", "--scope", "global")
	if code != 0 {
		t.Fatalf("--scope global 不该因别的仓库目录而失败（exit=%d）:\n%s", code, out)
	}
	if strings.Contains(out, "不属于当前仓库") {
		t.Fatalf("--scope global 不该报孤儿项目目录:\n%s", out)
	}

	// 全量检查时它该被报出来（那是它的用武之地）。
	code, out, _ = runCLI(t, "", "doctor", "--scope", "all")
	if code != 1 {
		t.Fatalf("--scope all 报出孤儿目录时应 exit 1，实际 %d:\n%s", code, out)
	}
	if !strings.Contains(out, "otherrepo123456") {
		t.Fatalf("应指出是哪个目录:\n%s", out)
	}
}
