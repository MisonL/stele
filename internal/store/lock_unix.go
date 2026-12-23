//go:build unix

package store

import (
	"os"
	"syscall"
)

const lockFileName = ".stele.lock"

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

// openLockFile 以不跟随软链的方式打开（必要时创建）锁文件。
// O_NOFOLLOW 让「最后一段是软链」在 open 时由内核直接拒绝（ELOOP），
// 既不会顺着悬空软链在目录外创建目标文件，也没有先 Lstat 再 open 的 TOCTOU 窗口。
func openLockFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
}
