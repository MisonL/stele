//go:build windows

package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

const lockFileName = ".stele.lock"

// 只用标准库：从 kernel32 里取 LockFileEx / UnlockFileEx
// （golang.org/x/sys/windows 也有，但本项目承诺零第三方依赖）。
var (
	modkernel32      = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = modkernel32.NewProc("LockFileEx")
	procUnlockFileEx = modkernel32.NewProc("UnlockFileEx")
)

const (
	// LOCKFILE_EXCLUSIVE_LOCK：排他锁。不给 LOCKFILE_FAIL_IMMEDIATELY，
	// 表示拿不到就阻塞等待——与 unix 的 flock(LOCK_EX) 行为一致。
	lockfileExclusiveLock = 0x00000002
	// 锁 0..0xFFFFFFFF：覆盖整文件并阻止别的进程扩展它。
	maxLockRange = 0xFFFFFFFF
)

// OVERLAPPED：LockFileEx 要求传这个结构（同步句柄下内容全零即可）。
type windowsOverlapped struct {
	internal     uintptr
	internalHigh uintptr
	offset       uint32
	offsetHigh   uint32
	event        syscall.Handle
}

type fileLock struct {
	f  *os.File
	mu *sync.Mutex
}

// localLocks 提供进程内串行。
//
// 为什么必须自己加：LockFileEx 对「同一进程重复锁同一区间」直接返回成功
// （MSDN：同进程同区间不冲突，只扩展区间），所以两个 goroutine 各自开句柄
// 都能“拿到锁”。unix 的 flock 是按打开文件描述加锁，同进程两个 fd 会互相
// 阻塞。不加这层互斥，Windows 上的并发写就退化成竞态。
var localLocks sync.Map // dir -> *sync.Mutex

// acquireLock 对 <dir>/.stele.lock 加排他锁，拿不到就阻塞。
func acquireLock(dir string) (*fileLock, error) {
	muAny, _ := localLocks.LoadOrStore(dir, &sync.Mutex{})
	mu := muAny.(*sync.Mutex)
	mu.Lock()

	path := filepath.Join(dir, lockFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		mu.Unlock()
		return nil, err
	}
	ov := windowsOverlapped{}
	ret, _, callErr := procLockFileEx.Call(
		uintptr(f.Fd()),
		lockfileExclusiveLock,
		0,
		maxLockRange,
		maxLockRange,
		uintptr(unsafe.Pointer(&ov)),
	)
	if ret == 0 {
		_ = f.Close()
		mu.Unlock()
		if callErr == nil || callErr == syscall.Errno(0) {
			return nil, fmt.Errorf("LockFileEx 失败: %s", path)
		}
		return nil, fmt.Errorf("锁定 %s 失败: %w", path, callErr)
	}
	return &fileLock{f: f, mu: mu}, nil
}

func (l *fileLock) release() {
	if l == nil {
		return
	}
	if l.f != nil {
		ov := windowsOverlapped{}
		procUnlockFileEx.Call(
			uintptr(l.f.Fd()),
			0,
			maxLockRange,
			maxLockRange,
			uintptr(unsafe.Pointer(&ov)),
		)
		_ = l.f.Close()
		l.f = nil
	}
	// 互斥锁一定在系统锁之后释放，顺序与 acquireLock 相反。
	if l.mu != nil {
		l.mu.Unlock()
		l.mu = nil
	}
}
