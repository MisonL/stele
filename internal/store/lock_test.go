package store

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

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

	// 子进程应当阻塞在加锁上，不能先退出。
	select {
	case err := <-wait:
		lock.release()
		t.Fatalf("锁还拿着，子进程就退出了（err=%v）\n%s", err, out.String())
	case <-time.After(500 * time.Millisecond):
	}

	lock.release()
	select {
	case err := <-wait:
		if err != nil {
			t.Fatalf("释放后子进程加锁失败: %v\n%s", err, out.String())
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("释放后子进程 20 秒内没拿到锁\n%s", out.String())
	}
}

// 被父测试以子进程身份拉起：拿到锁、放锁、退出。
func TestLockHelperProcess(t *testing.T) {
	dir := os.Getenv("STELE_LOCK_HELPER_DIR")
	if dir == "" {
		t.Skip("只在 TestLockExcludesOtherProcess 拉起时运行")
	}
	l, err := acquireLock(dir)
	if err != nil {
		t.Fatalf("子进程加锁失败: %v", err)
	}
	l.release()
}
