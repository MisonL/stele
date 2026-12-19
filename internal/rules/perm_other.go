//go:build !unix

package rules

import "os"

// dirOwner 在非 unix 平台上拿不到属主/属组：Windows 没有这套语义（用 ACL）。
func dirOwner(fi os.FileInfo) (uid int, gid int, ok bool) {
	return 0, 0, false
}

// inGroup 在非 unix 平台上无法判断所属组。
func inGroup(gid int) bool {
	return false
}
