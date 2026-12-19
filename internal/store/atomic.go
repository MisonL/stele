package store

import (
	"crypto/sha256"
	"encoding/hex"

	"stele/internal/atomicfile"
)

// ETag 返回内容前 12 位十六进制 sha256。
func ETag(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])[:12]
}

// WriteFileAtomic 写同目录临时文件，fsync 后 rename 覆盖目标。
//
// 落盘原语在 internal/atomicfile；这里只保留记忆文件的约定：0600 权限、
// .stele-tmp-* 前缀（doctor 的 unfinished_rename 按这个前缀找残留）。
func WriteFileAtomic(path string, data []byte) error {
	return atomicfile.Write(path, data, 0o600, ".stele-tmp-*")
}
