//go:build !windows

package atomicfile

import "os"

// Replace 在非 Windows 上就是 rename：POSIX 的 rename 是原子替换，
// 目标被别的进程打开也不影响，没有需要重试的失败模式。
func Replace(from, to string) error { return os.Rename(from, to) }
