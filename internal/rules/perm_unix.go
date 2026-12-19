//go:build unix

package rules

import (
	"os"
	"syscall"
)

// dirOwner 返回目录的属主 uid 与属组 gid。
// 只有 unix 上有意义：Windows 没有这套语义（那边用 ACL）。
func dirOwner(fi os.FileInfo) (uid int, gid int, ok bool) {
	st, isStat := fi.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

// inGroup 判断当前进程是否在给定 gid 里。
func inGroup(gid int) bool {
	if gid == os.Getgid() {
		return true
	}
	groups, err := os.Getgroups()
	if err != nil {
		return false
	}
	for _, g := range groups {
		if g == gid {
			return true
		}
	}
	return false
}
