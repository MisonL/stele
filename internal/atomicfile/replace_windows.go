//go:build windows

package atomicfile

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// renameFile 与 sleep 便于测试注入失败序列与核对退避节奏；生产环境就是
// os.Rename / time.Sleep。包级可变，只有测试会改它们——相关测试必须串行，
// 别加 t.Parallel()。
var (
	renameFile = os.Rename
	sleep      = time.Sleep
)

// Replace 原子替换目标文件，并对被短暂占用的目标做短退避重试。
//
// Windows 上 os.Rename 走 MoveFileEx(MOVEFILE_REPLACE_EXISTING)，在这两种情况下
// 直接失败：目标正被别的进程以不含 FILE_SHARE_DELETE 的方式打开（杀软、索引器，
// 以及同一时刻另一个 stele 的读路径——读路径不取目录锁），或者目标带只读属性。
// 前者通常只是毫秒级的窗口，退避重试能把偶发的「Access is denied」从用户面前
// 消掉；后者重试多少次都没用，直接给出能定位的原因。持续占用仍然报错，不静默吞掉。
//
// 退避 20/40/80/160/320ms（共 5 次等待、约 620ms），最多尝试 6 次。
func Replace(from, to string) error {
	const attempts = 6
	var last error
	for i := range attempts {
		err := renameFile(from, to)
		if err == nil {
			return nil
		}
		last = err
		if !retryable(err) {
			return last
		}
		if reason := permanentTarget(to); reason != "" {
			return fmt.Errorf("替换 %s 失败：%s: %w", to, reason, err)
		}
		if i == attempts-1 {
			break
		}
		sleep(time.Duration(20*(1<<i)) * time.Millisecond) // 20,40,80,160,320
	}
	return fmt.Errorf("替换 %s 失败（共尝试 %d 次、已重试 %d 次，目标可能被别的进程持续占用）: %w",
		to, attempts, attempts-1, last)
}

// errSharingViolation 是 Windows 的 ERROR_SHARING_VIOLATION（32）。
// 标准库的 syscall 没有导出这个常量，只能写数值。
const errSharingViolation = syscall.Errno(32)

// retryable 只把「可能自己消失」的两类错误算作可重试。别的错误（路径非法、
// 磁盘满、目标不存在）重试没有意义，立刻返回。
func retryable(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) ||
		errors.Is(err, errSharingViolation)
}

// ReplaceBlockedReason 报告目标是否存在重试也没用的替换障碍（目录或只读属性），
// 供写入的 dry-run 预检复用。没有障碍时返回空串。
func ReplaceBlockedReason(path string) string { return permanentTarget(path) }

// permanentTarget 报告目标是「重试也没用」的形态，返回可读的原因；不是就返回空。
//
// 两种：带 FILE_ATTRIBUTE_READONLY（MoveFileEx 必然返回 ERROR_ACCESS_DENIED），
// 以及目标是个目录（文件替换不了目录，同样返回 ERROR_ACCESS_DENIED）。
// 目标压根不存在时返回空——并发场景下它可能被另一进程换走又换回来，该重试。
func permanentTarget(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if fi.IsDir() {
		return "目标是目录，无法用文件替换"
	}
	if attr, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok &&
		attr.FileAttributes&syscall.FILE_ATTRIBUTE_READONLY != 0 {
		return "目标带只读属性，去掉只读再试"
	}
	return ""
}
