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
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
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
