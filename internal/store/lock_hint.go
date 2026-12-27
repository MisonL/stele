package store

import (
	"fmt"
	"os"
	"strings"
)

// lockDoctorHint 是异常锁文件拒绝路径共享的修复入口。
// 只给 doctor 能识别的非普通路径追加，避免把权限或父目录缺失也误说成锁类型问题。
const lockDoctorHint = "；运行 stele doctor 查看具体修复命令"

func lockOpenHint(path string, err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), lockDoctorHint) {
		return err
	}
	if fi, lerr := os.Lstat(path); lerr == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%w%s", err, lockDoctorHint)
	}
	return err
}
