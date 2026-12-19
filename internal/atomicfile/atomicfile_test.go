package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteCreatesAndOverwrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.md")
	if err := Write(path, []byte("第一版\n"), 0o644, ".stele-test-*"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "第一版\n" {
		t.Fatalf("内容不对: %q", got)
	}
	// 覆盖已有文件（临时文件 + rename 替换）。
	if err := Write(path, []byte("第二版\n"), 0o644, ".stele-test-*"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "第二版\n" {
		t.Fatalf("覆盖后内容不对: %q", got)
	}
	// 不留临时文件。
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("目录里应只剩目标文件，实际: %v", entries)
	}
}

func TestWriteUsesMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的 chmod 只映射只读位，0600 断言不成立")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "a.md")
	if err := Write(path, []byte("x\n"), 0o600, ".stele-test-*"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("权限 = %o，想要 0600", fi.Mode().Perm())
	}
}

// 写失败时不能留下临时文件（目标是个目录，rename 必然失败）。
func TestWriteFailureLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Write(target, []byte("x\n"), 0o644, ".stele-test-*"); err == nil {
		t.Fatal("目标是目录时应该报错")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".stele-test-") {
			t.Fatalf("失败后留下临时文件: %s", e.Name())
		}
	}
}

func TestWriteErrorMentionsPath(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope")
	path := filepath.Join(missing, "a.md")
	err := Write(path, []byte("x\n"), 0o644, ".stele-test-*")
	if err == nil {
		t.Fatal("目标目录不存在时应该报错")
	}
	if !strings.Contains(err.Error(), "nope") {
		t.Fatalf("错误信息应带上路径: %v", err)
	}
}

func TestReplaceOverwritesExisting(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "from")
	to := filepath.Join(dir, "to")
	if err := os.WriteFile(from, []byte("新\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, []byte("旧\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Replace(from, to); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(to); string(got) != "新\n" {
		t.Fatalf("替换后内容不对: %q", got)
	}
	if _, err := os.Stat(from); !os.IsNotExist(err) {
		t.Fatal("源文件应已被移走")
	}
}
