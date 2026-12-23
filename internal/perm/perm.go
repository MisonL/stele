// Package perm 判断「当前身份能不能写这个路径」。
//
// 只有在权限位可信时才下结论：Windows 的 POSIX 位是合成的（真正管用的是 ACL），
// root 也不看模式位。这两种情况下一律返回 true，让写的那一步给出真实错误。
// rules 的写前检查与 store 的写入 `--dry-run` 共用这一份判断，避免各写一套。
package perm

import (
	"os"
	"path/filepath"
	"runtime"
)

// AllowsWrite 按「当前身份相对于属主/属组」挑对应的位：
// 属主看 owner 位，属组成员看 group 位，其它人看 other 位。
// 只看 owner 位会把别人拥有的 0755 目录（/usr/local、/etc）判成「可写」。
func AllowsWrite(mode os.FileMode, isOwner, member bool) bool {
	switch {
	case isOwner:
		return mode&0o200 != 0
	case member:
		return mode&0o020 != 0
	default:
		return mode&0o002 != 0
	}
}

// WritableByMode 用权限位判断路径能不能写（目录要能建条目，文件要能改内容）。
//
// 只有在权限位可信时才用：Windows 上的 POSIX 位是合成的，root 也根本不看模式位，
// 拿不到属主信息时同样不下结论。这些情况下返回 true——真写不写得了，写的那一步
// 自己会给出真实错误（权限不足、只读卷……），比拿模式位猜要准。
func WritableByMode(fi os.FileInfo) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	if os.Geteuid() == 0 {
		return true
	}
	return WritableFor(fi, os.Geteuid(), InGroup)
}

// WritableFor 是 WritableByMode 去掉「当前身份」硬编码后的版本：
// 把 euid 与「是否在某个组」传进来，这样属主/属组/其它三档都能直接测。
// 目录要能建/删条目，需要同时有写位与执行位；文件只需要写位。
func WritableFor(fi os.FileInfo, euid int, member func(int) bool) bool {
	uid, gid, ok := Owner(fi)
	if !ok {
		return true
	}
	isOwner := uid == euid
	inGroup := member(gid)
	mode := fi.Mode().Perm()
	if fi.IsDir() {
		return allowsDirWrite(mode, isOwner, inGroup)
	}
	return AllowsWrite(mode, isOwner, inGroup)
}

// allowsDirWrite 判断目录权限是否允许创建/删除条目：
// 属主看 0300、属组看 0030、其它看 0003（写位与执行位缺一不可）。
func allowsDirWrite(mode os.FileMode, isOwner, member bool) bool {
	switch {
	case isOwner:
		return mode&0o300 == 0o300
	case member:
		return mode&0o030 == 0o030
	default:
		return mode&0o003 == 0o003
	}
}

// CanOpenReadWrite 判断权限位是否允许当前身份以读写方式（O_RDWR）打开已有文件。
// 与 WritableByMode 一样，Windows/root 上模式位不可信时返回 true。
func CanOpenReadWrite(fi os.FileInfo) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	if os.Geteuid() == 0 {
		return true
	}
	uid, gid, ok := Owner(fi)
	if !ok {
		return true
	}
	mode := fi.Mode().Perm()
	switch {
	case uid == os.Geteuid():
		return mode&0o600 == 0o600
	case InGroup(gid):
		return mode&0o060 == 0o060
	default:
		return mode&0o006 == 0o006
	}
}

// CanTighten 报告当前进程能否把这个目录 chmod 回 0700。
//
// store 的写路径会先收紧目录权限再落盘，所以属主是「自己的目录哪怕现在是 0500」
// 也写得进去；不是属主时 chmod 会失败，只能看权限位。Windows 上没有这套语义。
func CanTighten(fi os.FileInfo) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	if os.Geteuid() == 0 {
		return true
	}
	uid, _, ok := Owner(fi)
	if !ok {
		return false
	}
	return uid == os.Geteuid()
}

// NearestExistingDir 找出 path 最近的、已经存在的祖先目录。
// 用来判断「要新建的目录」能不能建：真正卡住的是最近那个已存在目录的写权限。
func NearestExistingDir(path string) (string, bool) {
	dir := path
	for {
		if fi, err := os.Stat(dir); err == nil {
			return dir, fi.IsDir()
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir, false
		}
		dir = parent
	}
}
