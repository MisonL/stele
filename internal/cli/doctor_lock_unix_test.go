//go:build unix

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"stele/internal/store"
)

func TestDoctorReportsFIFOLockFile(t *testing.T) {
	home, _ := setup(t)
	writeGlobalFile(t, home, "正常.md", "---\ntitle: 正常\nwhen: 涉及测试时触发\n---\n\n正文\n")
	lockPath := filepath.Join(home, "global", store.LockFileName)
	if err := syscall.Mkfifo(lockPath, 0o600); err != nil {
		t.Skipf("平台不支持 FIFO: %v", err)
	}

	code, out, errOut := runCLI(t, "", "doctor", "--scope", "global")
	if code != 1 {
		t.Fatalf("FIFO 锁文件应让 doctor exit 1，实际 %d out=%s stderr=%s", code, out, errOut)
	}
	if !strings.Contains(out, "锁文件不是常规文件") || !strings.Contains(out, lockRemediation(lockPath, false)) {
		t.Fatalf("应点名 FIFO 锁文件并给出 rm 命令:\n%s", out)
	}
	code, out, errOut = runCLI(t, "", "doctor", "--scope", "global", "--json")
	if code != 1 {
		t.Fatalf("FIFO 锁文件 JSON 同码，实际 %d stderr=%s", code, errOut)
	}
	var parsed struct {
		OK     bool          `json:"ok"`
		Issues []doctorIssue `json:"issues"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("--json 应可解析: %v\n%s", err, out)
	}
	found := false
	for _, issue := range parsed.Issues {
		if issue.Kind == "bad_lock" && issue.File == store.LockFileName && !issue.Advisory {
			found = true
		}
	}
	if !found {
		t.Fatalf("--json 应包含阻断级 bad_lock: %s", out)
	}
}

// 目录可列举但不可进入时，ListDetailed 仍可能成功，而锁文件 Lstat 会失败。
// 这一分支必须报阻断级 bad_lock，而不是把「无法检查」当成健康。
func TestDoctorReportsUninspectableLock(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制，跳过")
	}
	home, _ := setup(t)
	writeGlobalFile(t, home, "正常.md", "---\ntitle: 正常\nwhen: 涉及测试时触发\n---\n\n正文\n")
	gdir := filepath.Join(home, "global")
	if err := os.Chmod(gdir, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(gdir, 0o700) })

	code, out, errOut := runCLI(t, "", "doctor", "--scope", "global")
	if code != 1 {
		t.Fatalf("无法检查锁路径应让 doctor exit 1，实际 %d out=%s stderr=%s", code, out, errOut)
	}
	if !strings.Contains(out, "global/.stele.lock: 无法检查锁文件") {
		t.Fatalf("应点名无法检查的锁文件:\n%s", out)
	}
	code, out, errOut = runCLI(t, "", "doctor", "--scope", "global", "--json")
	if code != 1 {
		t.Fatalf("JSON 同码，实际 %d stderr=%s", code, errOut)
	}
	var parsed struct {
		Issues []doctorIssue `json:"issues"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("--json 应可解析: %v\n%s", err, out)
	}
	found := false
	for _, issue := range parsed.Issues {
		if issue.Kind == "bad_lock" && !issue.Advisory && strings.Contains(issue.Detail, "无法检查锁文件") {
			found = true
		}
	}
	if !found {
		t.Fatalf("--json 应包含无法检查的 bad_lock: %s", out)
	}
}
