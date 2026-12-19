//go:build !windows

package skill

// privilegeNotHeld 只在 Windows 上有意义：别的平台建不了软链走的是
// os.ErrPermission / errors.ErrUnsupported。
func privilegeNotHeld(err error) bool { return false }
