//go:build unix

package store

import (
	"fmt"
	"os"
	"syscall"
)

const lockFileName = LockFileName

type fileLock struct {
	f *os.File
}

// AcquireLock 对 <dir>/.stele.lock 加排他 flock。
func acquireLock(dir string) (*fileLock, error) {
	path := dir + string(os.PathSeparator) + lockFileName
	f, err := openLockFile(path)
	if err != nil {
		return nil, err
	}
	noteAboutToLock()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err == syscall.EINTR {
			continue
		}
		break
	}
	if err != nil {
		// 锁没拿到，关闭临时 fd 只是清理；真正的失败原因是 err。
		_ = f.Close()
		return nil, err
	}
	return &fileLock{f: f}, nil
}

func (l *fileLock) release() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}

// openLockFile 以不跟随软链、只接受普通文件的方式打开（必要时创建）锁文件。
// O_NOFOLLOW 让「最后一段是软链」在 open 时由内核直接拒绝（ELOOP），
// 既不会顺着悬空软链在目录外创建目标文件，也没有先 Lstat 再 open 的 TOCTOU 窗口；
// O_NONBLOCK 保证遇到 FIFO 时 open 不会阻塞（POSIX 对 O_RDWR 打开 FIFO 的阻塞
// 行为未定义），随后用 fstat 核对类型，FIFO/设备/目录等非普通文件一律拒绝。
// flock 不看 O_NONBLOCK，对普通文件的加锁语义不变。
func openLockFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, lockOpenHint(path, err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("锁文件 %s 不是常规文件（%s），拒绝打开；运行 stele doctor 查看具体修复命令", path, fi.Mode())
	}
	return f, nil
}
