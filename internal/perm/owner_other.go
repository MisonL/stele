//go:build !unix

package perm

import "os"

// Owner 在非 unix 平台上拿不到属主/属组：Windows 没有这套语义（用 ACL）。
func Owner(fi os.FileInfo) (uid int, gid int, ok bool) {
	return 0, 0, false
}

// InGroup 在非 unix 平台上无法判断所属组。
func InGroup(gid int) bool {
	return false
}
