//go:build !unix

package store

// tightenDirMode 在非 unix 上什么都不做：Windows 的权限位不是 POSIX 模式。
func tightenDirMode(string) {}
