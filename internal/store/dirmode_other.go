//go:build !unix

package store

// PermIsPOSIX 在非 unix（Windows、plan9 等）上是 false：那里的权限位不是 POSIX
// 模式，既不该收紧，也不该在体检里报「权限过宽」。
const PermIsPOSIX = false

// TightenDirMode 在非 unix 上什么都不做（Windows 的权限位不是 POSIX 模式）。
func TightenDirMode(string) {}

// tightenDirMode 在非 unix 上什么都不做：Windows 的权限位不是 POSIX 模式。
func tightenDirMode(string) {}
