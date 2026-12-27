package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestLockOpenHintMissingParent(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	if lock, err := acquireLock(missing); err == nil {
		lock.release()
		t.Fatal("父目录不存在时不该加锁成功")
	} else if strings.Contains(err.Error(), "stele doctor") {
		t.Fatalf("父目录不存在不该误报锁文件提示: %v", err)
	}
}

func TestLockOpenHintIdempotent(t *testing.T) {
	err := errors.New("boom" + lockDoctorHint)
	got := lockOpenHint(t.TempDir(), err)
	if n := strings.Count(got.Error(), "stele doctor"); n != 1 {
		t.Fatalf("已有 doctor 提示不应重复拼接，实际 %d 次: %v", n, got)
	}
}
