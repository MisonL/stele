//go:build unix

package store

import "os"

// tightenDirMode 把已存在的记忆目录收紧到 0700（SECURITY/DESIGN 承诺的权限）。
// 只看属主能否改：不是自己的目录 chmod 会失败，忽略它（写那一步会报真实错误）。
func tightenDirMode(dir string) {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() || fi.Mode().Perm() == 0o700 {
		return
	}
	_ = os.Chmod(dir, 0o700)
}
