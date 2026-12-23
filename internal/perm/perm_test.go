package perm

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// AllowsWrite 要按「当前身份 vs 目录属主/属组」挑位：只看 owner 位会把别人
// 拥有的 0755 目录（/usr/local、/etc）判成可写。纯函数，任何平台都能测。
func TestAllowsWritePicksRightBits(t *testing.T) {
	cases := []struct {
		name    string
		perm    os.FileMode
		isOwner bool
		member  bool
		want    bool
	}{
		{"属主 0755 可写", 0o755, true, true, true},
		{"属主 0555 不可写", 0o555, true, true, false},
		{"非属主 0755 不可写（别人拥有的 /usr/local 就是这种）", 0o755, false, true, false},
		{"属组 0775 可写", 0o775, false, true, true},
		{"属组 0755 不可写", 0o755, false, true, false},
		{"其它 0777 可写", 0o777, false, false, true},
		{"其它 0700 不可写", 0o700, false, false, false},
	}
	for _, tc := range cases {
		if got := AllowsWrite(tc.perm, tc.isOwner, tc.member); got != tc.want {
			t.Errorf("%s: AllowsWrite(%04o, %v, %v) = %v，want %v",
				tc.name, tc.perm, tc.isOwner, tc.member, got, tc.want)
		}
	}
}

// WritableByMode 只在权限位可信时给结论：Windows 的 POSIX 位是合成的、root 无视
// 模式位——这两种情况一律当作「可写」，真的写不写得了由写的那一步报错。
func TestWritableByModeOnlyTrustsRealModeBits(t *testing.T) {
	dir := t.TempDir()
	ro := filepath.Join(dir, "ro")
	if err := os.MkdirAll(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	fi, err := os.Stat(ro)
	if err != nil {
		t.Fatal(err)
	}
	got := WritableByMode(fi)
	want := runtime.GOOS == "windows" || os.Geteuid() == 0
	if got != want {
		t.Fatalf("WritableByMode(%04o) = %v，want %v（只有非 Windows 非 root 才看模式位）", fi.Mode().Perm(), got, want)
	}
}

// CanOpenReadWrite 要同时有读、写位；只读（0400）或只写（0200）都不行。
func TestCanOpenReadWriteNeedsBothBits(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		mode os.FileMode
		want bool
	}{
		{"0600", 0o600, true},
		{"0400", 0o400, false},
		{"0200", 0o200, false},
		{"0000", 0o000, false},
	}
	for _, tc := range cases {
		p := filepath.Join(dir, tc.name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, tc.mode); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		got := CanOpenReadWrite(fi)
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			if !got {
				t.Fatalf("权限位不可信时 CanOpenReadWrite(%04o) 应返回 true，实际 %v", tc.mode, got)
			}
			continue
		}
		if got != tc.want {
			t.Fatalf("CanOpenReadWrite(%04o) = %v，want %v", tc.mode, got, tc.want)
		}
	}
}

// NearestExistingDir 要跳过还不存在的路径段，返回最近的真实祖先；
// 上级是文件时 ok 必须是 false（MkdirAll 会失败）。
func TestNearestExistingDir(t *testing.T) {
	root := t.TempDir()
	base, ok := NearestExistingDir(filepath.Join(root, "a", "b", "c"))
	if !ok || base != root {
		t.Fatalf("NearestExistingDir = (%q, %v)，want (%q, true)", base, ok, root)
	}
	file := filepath.Join(root, "plain")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	base, ok = NearestExistingDir(filepath.Join(file, "sub"))
	if ok {
		t.Fatalf("上级是文件时不该判为可用的目录祖先: base=%q", base)
	}
}
