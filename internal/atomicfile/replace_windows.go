//go:build windows

package atomicfile

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// Replace 原子替换目标文件，并对被短暂占用的目标做短退避重试。
//
// Windows 上 os.Rename 在两种情况下直接失败：目标正被别的进程以不含
// FILE_SHARE_DELETE 的方式打开（杀软、索引器，以及同一时刻另一个 stele 的
// 读路径——读路径不取目录锁），或者目标是只读属性。这些通常只是毫秒级的窗口，
// 退避重试能把偶发的「Access is denied」从用户面前消掉；持续占用仍然报错，
// 不静默吞掉。
func Replace(from, to string) error {
	const attempts = 6
	var last error
	for i := range attempts {
		err := os.Rename(from, to)
		if err == nil {
			return nil
		}
		last = err
		if !retryable(err) {
			return last
		}
		// 20, 40, 80, 160, 320, 640 毫秒
		time.Sleep(time.Duration(20*(1<<i)) * time.Millisecond)
	}
	return last
}

// errSharingViolation 是 Windows 的 ERROR_SHARING_VIOLATION（32）。
// 标准库的 syscall 没有导出这个常量，只能写数值。
const errSharingViolation = syscall.Errno(32)

func retryable(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) ||
		errors.Is(err, errSharingViolation)
}
