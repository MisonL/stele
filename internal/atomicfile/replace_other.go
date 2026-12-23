//go:build !windows

package atomicfile

import "os"

// Replace 在非 Windows 上就是 rename：POSIX 的 rename 是原子替换，
// 目标被别的进程打开也不影响，没有需要重试的失败模式。
func Replace(from, to string) error { return os.Rename(from, to) }

// ReplaceBlockedReason 报告目标是否存在重试也没用的替换障碍。
// 非 Windows 上 rename 只看目录权限，文件本身只读或形态不挡路，返回空。
func ReplaceBlockedReason(path string) string { return "" }
