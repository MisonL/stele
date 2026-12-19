package store

// beforeBlockingLock 是测试钩子：在真正进入阻塞式加锁调用之前一刻执行。
// 生产环境恒为 nil，没有任何代价。
//
// 跨进程锁测试靠它把「已到加锁点」的标记写在阻塞调用之前：标记写在
// acquireLock 外面时，子进程从写标记到进入 flock/LockFileEx 之间还有一段
// （进程调度、打开锁文件），那段里哪怕锁是空操作，父进程的断言也照样成立。
//
// 只在测试里赋值，且相关测试必须串行（仓库里没有 t.Parallel；将来谁加了，
// 这里就会变成数据竞争）。钩子跑在 helper 进程自己的 goroutine 上，钩子里的
// t.Fatalf 会 Goexit、跳过 f.Close()/mu.Unlock()——无害：helper 是单 goroutine
// 进程，随即退出。反过来若钩子只记录错误继续往下，子进程会一直阻塞在锁上，
// 拖到父进程的 30 秒超时才判红，更差。
var beforeBlockingLock func()

// noteAboutToLock 供两种加锁实现在阻塞调用前调用。
func noteAboutToLock() {
	if beforeBlockingLock != nil {
		beforeBlockingLock()
	}
}
