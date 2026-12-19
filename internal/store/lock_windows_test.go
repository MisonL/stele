//go:build windows

package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 同一个目录的各种写法必须落到同一把进程内锁上，否则 LockFileEx 会盖住
// 「同进程不互斥」的问题（它对同进程重复锁同一区间直接返回成功）。
func TestLockKeyNormalizes(t *testing.T) {
	dir := t.TempDir()
	base := lockKey(dir)
	variants := []string{
		dir + `\`,
		dir + `\.`,
		filepath.Join(dir, "sub", ".."),
		strings.ToUpper(dir),
		strings.ToLower(dir),
	}
	for _, v := range variants {
		if got := lockKey(v); got != base {
			t.Fatalf("lockKey(%q) = %q，应与 %q 相同", v, got, base)
		}
	}
}

// 目录还不存在时回退到「绝对路径 + 小写」，且结果稳定（不是随机退化）。
func TestLockKeyForMissingDirIsStable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "not-yet")
	first := lockKey(dir)
	second := lockKey(dir)
	if first == "" || first != second {
		t.Fatalf("不存在的目录 key 不稳定: %q vs %q", first, second)
	}
	if first != strings.ToLower(first) {
		t.Fatalf("key 应折叠大小写: %q", first)
	}
	if !filepath.IsAbs(first) {
		t.Fatalf("key 应是绝对路径: %q", first)
	}
}

// 软链与真实目录应映射到同一把锁（能建软链的环境）。
func TestLockKeyResolvesSymlinks(t *testing.T) {
	real := t.TempDir()
	parent := t.TempDir()
	link := filepath.Join(parent, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	if got, want := lockKey(link), lockKey(real); got != want {
		t.Fatalf("软链与真实目录应同 key: %q vs %q", got, want)
	}
}
