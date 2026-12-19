//go:build unix

package rules

import (
	"os"
	"syscall"
	"testing"
	"time"
)

// fakeFileInfo 造一个「属主是别人」的 FileInfo：不依赖当前机器上真有别的用户。
type fakeFileInfo struct {
	mode     os.FileMode
	uid, gid uint32
}

func (f fakeFileInfo) Name() string       { return "dir" }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return true }
func (f fakeFileInfo) Sys() any           { return &syscall.Stat_t{Uid: f.uid, Gid: f.gid} }

// writableFor 要按属主/属组/其它位挑：别人拥有的 0755 目录（/usr/local 就是）
// 对当前用户不可写。只看 owner 位的实现会把它判成可写。
func TestWritableForPicksBitsByOwnership(t *testing.T) {
	foreign := fakeFileInfo{0o755, 4242, 4242}
	if writableFor(foreign, 501, func(int) bool { return false }) {
		t.Fatal("别人拥有的 0755 目录应判为不可写")
	}
	// 同组且组位可写
	groupWritable := fakeFileInfo{0o775, 4242, 4242}
	if !writableFor(groupWritable, 501, func(g int) bool { return g == 4242 }) {
		t.Fatal("同组且组位可写的目录应判为可写")
	}
	// 其它位可写
	worldWritable := fakeFileInfo{0o777, 4242, 4242}
	if !writableFor(worldWritable, 501, func(int) bool { return false }) {
		t.Fatal("其它位可写的目录应判为可写")
	}
	// 自己的目录看 owner 位
	ownRO := fakeFileInfo{0o555, 501, 501}
	if writableFor(ownRO, 501, func(int) bool { return false }) {
		t.Fatal("自己的 0555 目录应判为不可写")
	}
}
