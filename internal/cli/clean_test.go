package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// clean 只删 .stele-trash-* / .stele-tmp-* 的普通文件：记忆、锁文件、软链都留着。
func TestCleanRemovesLeftovers(t *testing.T) {
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(gdir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("ok.md", "---\ntitle: 正常\nwhen: 触发\n---\n\n正文\n")
	write(".stele-trash-old.md", "旧内容\n")
	write(".stele-tmp-123456", "半截\n")
	if err := os.MkdirAll(filepath.Join(gdir, ".stele-trash-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	sharedTmp := t.TempDir()
	outside := filepath.Join(sharedTmp, "outside.txt")
	if err := os.WriteFile(outside, []byte("别动\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Windows 的软链语义与权限模型不同（其它用例同样跳过），软链分支只在 unix 上验。
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(gdir, ".stele-tmp-link")); err != nil {
			t.Skipf("本机不能建软链: %v", err)
		}
	}

	code, out, errOut := runCLI(t, "", "clean", "--scope", "global")
	if code != 0 {
		t.Fatalf("clean 应成功: %d %s", code, errOut)
	}
	if strings.Count(out, "已删除") != 2 {
		t.Fatalf("应删掉 2 个残留:\n%s", out)
	}
	for _, gone := range []string{".stele-trash-old.md", ".stele-tmp-123456"} {
		if _, err := os.Stat(filepath.Join(gdir, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s 应被删掉", gone)
		}
	}
	for _, kept := range []string{"ok.md", ".stele.lock", ".stele-trash-dir"} {
		if _, err := os.Stat(filepath.Join(gdir, kept)); err != nil {
			t.Fatalf("%s 不该被动: %v", kept, err)
		}
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Lstat(filepath.Join(gdir, ".stele-tmp-link")); err != nil {
			t.Fatalf("软链不该被碰: %v", err)
		}
		if b, err := os.ReadFile(outside); err != nil || string(b) != "别动\n" {
			t.Fatalf("软链指向的文件不该被动: %v %q", err, b)
		}
	}

	// 再跑一次：没有残留，退出码仍是 0，且说人话。
	code, out, _ = runCLI(t, "", "clean", "--scope", "global")
	if code != 0 || !strings.Contains(out, "没有残留文件") {
		t.Fatalf("第二次 clean 应报没有残留并 exit 0: %d %q", code, out)
	}
}

// dry-run 只列不删，也不在全新目录里建锁文件或目录。
func TestCleanDryRunDoesNotDelete(t *testing.T) {
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, ".stele-tmp-999"), []byte("半截\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, "", "clean", "--scope", "global", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("clean --dry-run 应成功: %d %s", code, errOut)
	}
	var res struct {
		DryRun  bool `json:"dry_run"`
		Removed []struct {
			Scope string `json:"scope"`
			File  string `json:"file"`
			Kind  string `json:"kind"`
			Size  int64  `json:"size"`
		} `json:"removed"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("clean --json 不是合法 JSON: %v\n%s", err, out)
	}
	if !res.DryRun || len(res.Removed) != 1 || res.Removed[0].File != ".stele-tmp-999" ||
		res.Removed[0].Kind != "tmp" || res.Removed[0].Scope != "global" || res.Removed[0].Size != int64(len("半截\n")) {
		t.Fatalf("JSON 形状不对: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(gdir, ".stele-tmp-999")); err != nil {
		t.Fatalf("dry-run 不该删文件: %v", err)
	}
	if _, err := os.Stat(filepath.Join(gdir, ".stele.lock")); !os.IsNotExist(err) {
		t.Fatalf("dry-run 不该建锁文件: %v", err)
	}
	// 文本形态。
	code, out, _ = runCLI(t, "", "clean", "--scope", "global", "--dry-run")
	if code != 0 || !strings.Contains(out, "将删除") || !strings.Contains(out, "dry-run") {
		t.Fatalf("dry-run 文本应说清将删除、未删: %d %q", code, out)
	}
}

// clean 的用法错误与范围限制。
func TestCleanUsageErrors(t *testing.T) {
	// setup(t)：home 与工作目录都在临时目录，工作目录不是 git 仓库。
	setup(t)
	if code, _, _ := runCLI(t, "", "clean", "extra"); code != 2 {
		t.Fatalf("位置参数应 exit 2，实际 %d", code)
	}
	if code, _, _ := runCLI(t, "", "clean", "--scope", "bogus"); code != 2 {
		t.Fatalf("非法 scope 应 exit 2，实际 %d", code)
	}
	// 非仓库里 --scope project：与其它命令一致，用法错误。
	if code, _, _ := runCLI(t, "", "clean", "--scope", "project"); code != 2 {
		t.Fatalf("非仓库里 --scope project 应 exit 2，实际 %d", code)
	}
}

// 目录不存在时 clean 不建目录、不建锁，报没有残留。
func TestCleanMissingScopeDirDoesNothing(t *testing.T) {
	home, _ := setupRepo(t)
	_ = home
	gdir := filepath.Join(home, "global")
	code, out, errOut := runCLI(t, "", "clean", "--scope", "global")
	if code != 0 {
		t.Fatalf("目录不存在时 clean 应 exit 0: %d %s", code, errOut)
	}
	if !strings.Contains(out, "没有残留文件") {
		t.Fatalf("应报没有残留: %q", out)
	}
	if _, err := os.Stat(gdir); !os.IsNotExist(err) {
		t.Fatalf("目录不存在时不该被建出来: %v", err)
	}
}
