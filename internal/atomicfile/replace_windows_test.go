//go:build windows

package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRetryableTable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"被别的进程打开（共享冲突）", &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.Errno(32)}, true},
		{"拒绝访问", &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.ERROR_ACCESS_DENIED}, true},
		{"目标不存在", syscall.Errno(2), false},
		{"路径非法", syscall.Errno(123), false},
		{"普通错误", errors.New("boom"), false},
	}
	for _, c := range cases {
		if got := retryable(c.err); got != c.want {
			t.Fatalf("%s: retryable=%v，期望 %v", c.name, got, c.want)
		}
	}
}

// 重试次数与退避节奏：20/40/80/160/320ms，共 6 次尝试、5 次等待。
func TestReplaceRetriesWithBackoff(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "tmp")
	to := filepath.Join(dir, "target")
	if err := os.WriteFile(from, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}

	origRename, origSleep := renameFile, sleep
	t.Cleanup(func() { renameFile, sleep = origRename, origSleep })

	calls := 0
	renameFile = func(string, string) error {
		calls++
		return &os.LinkError{Op: "rename", Err: syscall.Errno(32)}
	}
	var waited []time.Duration
	sleep = func(d time.Duration) { waited = append(waited, d) }

	err := Replace(from, to)
	if err == nil {
		t.Fatal("一直失败时应该返回错误")
	}
	if calls != 6 {
		t.Fatalf("应尝试 6 次，实际 %d 次", calls)
	}
	want := []time.Duration{20, 40, 80, 160, 320}
	if len(waited) != len(want) {
		t.Fatalf("退避次数不对: %v（想要 %v 毫秒）", waited, want)
	}
	for i, ms := range want {
		if waited[i] != time.Duration(ms)*time.Millisecond {
			t.Fatalf("第 %d 次退避 = %v，想要 %dms", i+1, waited[i], ms)
		}
	}
	if !errors.Is(err, syscall.Errno(32)) {
		t.Fatalf("最终错误应保留原始原因: %v", err)
	}
}

// 不可重试的错误不该重试。
func TestReplaceDoesNotRetryFatalError(t *testing.T) {
	dir := t.TempDir()
	origRename := renameFile
	t.Cleanup(func() { renameFile = origRename })
	calls := 0
	renameFile = func(string, string) error {
		calls++
		return &os.LinkError{Op: "rename", Err: syscall.Errno(123)}
	}
	if err := Replace(filepath.Join(dir, "a"), filepath.Join(dir, "b")); err == nil {
		t.Fatal("应该报错")
	}
	if calls != 1 {
		t.Fatalf("路径非法不该重试，实际调用 %d 次", calls)
	}
}

// 只读目标属于必然失败：不等退避、直接给出能定位的原因。
func TestReplaceFailsFastOnReadOnlyTarget(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "tmp")
	to := filepath.Join(dir, "target")
	if err := os.WriteFile(from, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(to, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(to, 0o644) })

	start := time.Now()
	err := Replace(from, to)
	if err == nil {
		t.Fatal("只读目标应该失败")
	}
	if !strings.Contains(err.Error(), "只读") {
		t.Fatalf("错误应说明是只读属性: %v", err)
	}
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Fatalf("错误应保留原始原因: %v", err)
	}
	if d := time.Since(start); d > 300*time.Millisecond {
		t.Fatalf("只读目标不该退避等待，实际耗时 %v", d)
	}
}
