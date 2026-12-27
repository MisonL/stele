//go:build windows

package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const lockFileName = LockFileName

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
var localLocks sync.Map // lockKey(dir) -> *sync.Mutex

// lockKey 归一化锁目录的 key：同一个目录必须只有一把进程内锁。
//
// 同一个目录可能被写成不同形式（相对/绝对、大小写不同、中间是软链），
// 那样两处会拿到不同的 Mutex，进程内互斥就静默失效了——而 Windows 的
// LockFileEx 对同进程重复锁同一区间直接返回成功，正好把这个问题盖住。
func lockKey(dir string) string {
	clean := filepath.Clean(dir)
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = resolved
	}
	return strings.ToLower(clean) // Windows 的文件系统默认大小写不敏感
}

// localMutex 取出（或建出）这个 key 对应的进程内互斥锁。
func localMutex(key string) *sync.Mutex {
	if v, ok := localLocks.Load(key); ok {
		return v.(*sync.Mutex)
	}
	v, _ := localLocks.LoadOrStore(key, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// openLockFile 以不跟随重解析点（软链/目录联接）的方式打开（必要时创建）锁文件。
// os.OpenFile 在 Windows 上会跟随软链，所以这里直接用 CreateFile +
// FILE_FLAG_OPEN_REPARSE_POINT 打开，再核对句柄属性：即使检查与打开之间有人把
// 锁文件换成软链，也只会打开软链本身并被下面拒绝，不会顺着它写到目录外。
func openLockFile(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE,
		nil,
		syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL|syscall.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return nil, lockOpenHint(path, err)
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		_ = syscall.CloseHandle(h)
		return nil, err
	}
	if info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = syscall.CloseHandle(h)
		return nil, fmt.Errorf("锁文件 %s 是重解析点/软链，拒绝打开；运行 stele doctor 查看具体修复命令", path)
	}
	if info.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0 {
		_ = syscall.CloseHandle(h)
		return nil, fmt.Errorf("锁文件 %s 是目录，拒绝打开；运行 stele doctor 查看具体修复命令", path)
	}
	f := os.NewFile(uintptr(h), path)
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

// acquireLock 对 <dir>/.stele.lock 加排他锁，拿不到就阻塞。
func acquireLock(dir string) (*fileLock, error) {
	mu := localMutex(lockKey(dir))
	mu.Lock()

	path := filepath.Join(dir, lockFileName)
	f, err := openLockFile(path)
	if err != nil {
		mu.Unlock()
		return nil, err
	}
	ov := windowsOverlapped{}
	noteAboutToLock()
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
		// 解锁的返回值不影响后续：Close 会释放锁，错误也无从补救。
		_, _, _ = procUnlockFileEx.Call(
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
