//go:build !unix && !windows

package store

// 其余平台（plan9、js 等）没有可用的文件锁原语：
// 不提供跨进程互斥，只在能编译的范围内保持接口一致。
// Windows 用 LockFileEx，见 lock_windows.go；unix 用 flock，见 lock_unix.go。
type fileLock struct{}

func acquireLock(dir string) (*fileLock, error) {
	return &fileLock{}, nil
}

func (l *fileLock) release() {}
