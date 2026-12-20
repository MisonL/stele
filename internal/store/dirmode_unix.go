//go:build unix

package store

import "os"

// PermIsPOSIX 为 true 时权限位是 POSIX 模式（可信，能拿来判断与收紧）。
// doctor 的 dir_perm 与 tightenDirMode 共用这一个口径，避免各自判平台。
const PermIsPOSIX = true

// TightenDirMode 让其它包（例如 sync）在写记忆目录时也能收紧权限。
func TightenDirMode(dir string) { tightenDirMode(dir) }

// tightenDirMode 把已存在的记忆目录收紧到 0700（SECURITY/DESIGN 承诺的权限）。
// 只看属主能否改：不是自己的目录 chmod 会失败，忽略它（写那一步会报真实错误）。
func tightenDirMode(dir string) {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() || fi.Mode().Perm() == 0o700 {
		return
	}
	_ = os.Chmod(dir, 0o700)
}
