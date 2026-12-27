//go:build unix || windows

package store

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lockReadyMarker 是子进程报到「我到加锁点了」的标记文件。
//
// 没有它，跨进程测试会假绿：子进程从拉起到真正调用 acquireLock 之间有启动
// 时间（Windows runner 上还可能被杀软扫一下），父进程在这段窗口里等不到子进程
// 退出，于是「无操作的锁」也能满足断言——锁到底有没有生效根本没被测到。
const lockReadyMarker = ".stele-lock-helper-ready"

// 锁必须真的互斥：先拿住一把，第二个申请者要一直等到释放。
// 这条在 unix 走 flock、Windows 走 LockFileEx + 进程内互斥；
// 曾经的 Windows 无操作实现会在这里失败（两个 goroutine 同时“拿到锁”）。
func TestLockSerializesGoroutines(t *testing.T) {
	dir := t.TempDir()
	first, err := acquireLock(dir)
	if err != nil {
		t.Fatalf("第一次加锁失败: %v", err)
	}
	defer first.release()

	done := make(chan error, 1)
	go func() {
		l, err := acquireLock(dir)
		if err == nil {
			l.release()
		}
		done <- err
	}()

	select {
	case err := <-done:
		t.Fatalf("第一把锁还拿着，第二个 goroutine 就返回了（err=%v）", err)
	case <-time.After(400 * time.Millisecond):
	}

	first.release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("释放后第二个 goroutine 加锁失败: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("释放后第二个 goroutine 10 秒内没拿到锁")
	}
}

// 跨进程互斥：父进程拿住锁，子进程（独立进程）尝试加锁必须被挡住。
// 这是 flock / LockFileEx 真正要防的场景——多个 stele 进程同时写同一目录。
func TestLockExcludesOtherProcess(t *testing.T) {
	if os.Getenv("STELE_LOCK_HELPER_DIR") != "" {
		t.Skip("helper 进程内不跑父测试")
	}
	dir := t.TempDir()
	lock, err := acquireLock(dir)
	if err != nil {
		t.Fatalf("父进程加锁失败: %v", err)
	}
	defer lock.release()

	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHelperProcess$")
	cmd.Env = append(os.Environ(), "STELE_LOCK_HELPER_DIR="+dir)
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("拉起子进程失败: %v", err)
	}
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()

	// 先等子进程报到「已到加锁点」，再开始计「它还没退出」的窗口。
	// 少了这一步，子进程还没跑到 acquireLock 时这段等待也成立，锁是空操作也全绿。
	ready := filepath.Join(dir, lockReadyMarker)
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case err := <-wait:
			lock.release()
			t.Fatalf("子进程在加锁点前就退出了（err=%v）\n%s", err, out.String())
		case <-time.After(25 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			lock.release()
			_ = cmd.Process.Kill()
			// 等子进程真正结束再读它的输出，否则 os/exec 的拷贝 goroutine
			// 还在写 strings.Builder，-race 会在失败路径上再报一个竞态。
			if werr := <-wait; werr != nil {
				t.Logf("子进程退出码非 0（已被 Kill，属正常）: %v", werr)
			}
			t.Fatalf("子进程 30 秒内没到加锁点\n%s", out.String())
		}
	}

	// 子进程应当阻塞在加锁上，不能先退出。
	select {
	case err := <-wait:
		lock.release()
		t.Fatalf("锁还拿着，子进程就退出了（err=%v）\n%s", err, out.String())
	case <-time.After(500 * time.Millisecond):
	}
	// 走到这里说明子进程确实阻塞在锁上：它没有退出。

	lock.release()
	select {
	case err := <-wait:
		if err != nil {
			t.Fatalf("释放后子进程加锁失败: %v\n%s", err, out.String())
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		if werr := <-wait; werr != nil {
			t.Logf("子进程退出码非 0（已被 Kill，属正常）: %v", werr)
		}
		t.Fatalf("释放后子进程 20 秒内没拿到锁\n%s", out.String())
	}
}

// 被父测试以子进程身份拉起：报就绪 → 拿到锁 → 放锁 → 退出。
func TestLockHelperProcess(t *testing.T) {
	dir := os.Getenv("STELE_LOCK_HELPER_DIR")
	if dir == "" {
		t.Skip("只在 TestLockExcludesOtherProcess 拉起时运行")
	}
	// 就绪标记写在阻塞调用之前一刻（钩子），而不是 acquireLock 外面：
	// 后者会留下「标记已写、还没进 flock」的一小段窗口，无操作的锁也能过。
	beforeBlockingLock = func() {
		if err := os.WriteFile(filepath.Join(dir, lockReadyMarker), []byte("ready\n"), 0o600); err != nil {
			t.Fatalf("写就绪标记失败: %v", err)
		}
	}
	l, err := acquireLock(dir)
	if err != nil {
		t.Fatalf("子进程加锁失败: %v", err)
	}
	l.release()
}

func TestLockRejectsDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, lockFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	if lock, err := acquireLock(dir); err == nil {
		lock.release()
		t.Fatal("锁文件是目录时不该加锁成功")
	} else if !strings.Contains(err.Error(), "stele doctor") {
		t.Fatalf("目录锁错误应指向 doctor: %v", err)
	}
}

// 锁文件是软链时必须拒绝加锁：跟过去会锁住目录外的文件；
// 悬空软链更不能顺着它把目标文件创建到目录外。
func TestLockRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, lockFileName)); err != nil {
		t.Skipf("当前环境不支持软链: %v", err)
	}
	if lock, err := acquireLock(dir); err == nil {
		lock.release()
		t.Fatal("锁文件是软链时不该加锁成功")
	} else if !strings.Contains(err.Error(), "stele doctor") {
		t.Fatalf("软链锁错误应指向 doctor：%v", err)
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "keep" {
		t.Fatalf("目录外文件被动了: %v %q", err, data)
	}

	// 悬空软链：拒绝，而且不能创建软链指向的目标。
	dir2 := t.TempDir()
	missing := filepath.Join(t.TempDir(), "created-by-lock")
	if err := os.Symlink(missing, filepath.Join(dir2, lockFileName)); err != nil {
		t.Skipf("当前环境不能建悬空软链: %v", err)
	}
	if lock, err := acquireLock(dir2); err == nil {
		lock.release()
		t.Fatal("悬空软链锁文件不该加锁成功")
	} else if !strings.Contains(err.Error(), "stele doctor") {
		t.Fatalf("悬空软链锁错误应指向 doctor：%v", err)
	}
	if _, err := os.Lstat(missing); !os.IsNotExist(err) {
		t.Fatalf("悬空软链的目标不该被创建: %v", err)
	}
}
