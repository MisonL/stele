//go:build windows

package skill

import (
	"errors"
	"syscall"
)

// privilegeNotHeld 报告 Windows 上「没开开发者模式 / 不是管理员」导致建不了软链
// （CreateSymbolicLink 返回 ERROR_PRIVILEGE_NOT_HELD = 1314）。
// 用错误码判断而不是匹配错误文本：文本会随系统语言变。
func privilegeNotHeld(err error) bool {
	return errors.Is(err, syscall.ERROR_PRIVILEGE_NOT_HELD)
}
