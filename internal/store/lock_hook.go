package store

// beforeBlockingLock 是测试钩子：在真正进入阻塞式加锁调用之前一刻执行。
// 生产环境恒为 nil，没有任何代价。
//
// 跨进程锁测试靠它把「已到加锁点」的标记写在阻塞调用之前：标记写在
// acquireLock 外面时，子进程从写标记到进入 flock/LockFileEx 之间还有一段
// （进程调度、打开锁文件），那段里哪怕锁是空操作，父进程的断言也照样成立。
var beforeBlockingLock func()

// noteAboutToLock 供两种加锁实现在阻塞调用前调用。
func noteAboutToLock() {
	if beforeBlockingLock != nil {
		beforeBlockingLock()
	}
}
