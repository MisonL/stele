//go:build unix

package store

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// FIFO 这类非普通文件不能被当成锁文件：打开后 fstat 拒绝，dry-run 预检也用
// Lstat 拒绝，避免 dry-run 报错而真跑却继续执行的分叉。
func TestLockRejectsFIFO(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, lockFileName)
	if err := syscall.Mkfifo(lockPath, 0o600); err != nil {
		t.Skipf("当前环境不能创建 FIFO: %v", err)
	}
	if lock, err := acquireLock(dir); err == nil {
		lock.release()
		t.Fatal("FIFO 锁文件不该加锁成功")
	} else if !strings.Contains(err.Error(), "不是常规文件") || !strings.Contains(err.Error(), "stele doctor") {
		t.Fatalf("错误应说明不是常规文件并指向 doctor: %v", err)
	}

	sc := newTestScope(t)
	if err := os.MkdirAll(sc.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(sc.Dir, lockFileName), 0o600); err != nil {
		t.Skipf("当前环境不能创建 FIFO: %v", err)
	}
	if _, err := sc.Add(AddRequest{Title: "预览", When: "w", Body: "b", DryRun: true}); err == nil || !strings.Contains(err.Error(), "不是常规文件") || !strings.Contains(err.Error(), "stele doctor") {
		t.Fatalf("FIFO 锁文件时 dry-run Add 应报不是常规文件并指向 doctor: %v", err)
	}
}
