//go:build unix

package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestLockOpenHintPreservesELOOP(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, lockFileName)); err != nil {
		t.Skipf("当前环境不支持软链: %v", err)
	}
	_, err := acquireLock(dir)
	if err == nil {
		t.Fatal("软链锁文件不应加锁成功")
	}
	if !errors.Is(err, syscall.ELOOP) {
		t.Fatalf("错误链应保留 ELOOP，实际: %v", err)
	}
	if !strings.Contains(err.Error(), "stele doctor") {
		t.Fatalf("软链锁错误应指向 doctor: %v", err)
	}
}

func TestLockOpenHintOnlyForNonRegularLock(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受文件权限限制，跳过不可读普通锁测试")
	}

	// 普通锁文件读不了（权限）：是权限问题，不该提示去 doctor。
	dir := t.TempDir()
	lockPath := filepath.Join(dir, lockFileName)
	if err := os.WriteFile(lockPath, []byte("locked"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockPath, 0o600) })
	if lock, err := acquireLock(dir); err == nil {
		lock.release()
		t.Fatal("不可读普通锁文件时不该加锁成功")
	} else if strings.Contains(err.Error(), "stele doctor") {
		t.Fatalf("普通锁文件权限错误不该误报锁类型提示: %v", err)
	}
}

func TestLockFIFOHintAppearsOnce(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, lockFileName), 0o600); err != nil {
		t.Skipf("平台不支持 FIFO: %v", err)
	}
	_, err := acquireLock(dir)
	if err == nil {
		t.Fatal("FIFO 锁文件不应加锁成功")
	}
	if got := strings.Count(err.Error(), "stele doctor"); got != 1 {
		t.Fatalf("doctor 提示应恰好出现一次，实际 %d 次: %v", got, err)
	}
}
