//go:build unix

package perm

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
	isDir    bool
}

func (f fakeFileInfo) Name() string       { return "dir" }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return f.isDir }
func (f fakeFileInfo) Sys() any           { return &syscall.Stat_t{Uid: f.uid, Gid: f.gid} }

// WritableFor 要按属主/属组/其它位挑：别人拥有的 0755 目录（/usr/local 就是）
// 对当前用户不可写。只看 owner 位的实现会把它判成可写。
func TestWritableForPicksBitsByOwnership(t *testing.T) {
	foreign := fakeFileInfo{mode: 0o755, uid: 4242, gid: 4242, isDir: true}
	if WritableFor(foreign, 501, func(int) bool { return false }) {
		t.Fatal("别人拥有的 0755 目录应判为不可写")
	}
	// 同组且组位可写
	groupWritable := fakeFileInfo{mode: 0o775, uid: 4242, gid: 4242, isDir: true}
	if !WritableFor(groupWritable, 501, func(g int) bool { return g == 4242 }) {
		t.Fatal("同组且组位可写的目录应判为可写")
	}
	// 其它位可写
	worldWritable := fakeFileInfo{mode: 0o777, uid: 4242, gid: 4242, isDir: true}
	if !WritableFor(worldWritable, 501, func(int) bool { return false }) {
		t.Fatal("其它位可写的目录应判为可写")
	}
	// 自己的目录看 owner 位
	ownRO := fakeFileInfo{mode: 0o555, uid: 501, gid: 501, isDir: true}
	if WritableFor(ownRO, 501, func(int) bool { return false }) {
		t.Fatal("自己的 0555 目录应判为不可写")
	}
	// 只有写位没有执行位：建不了条目
	ownWOnly := fakeFileInfo{mode: 0o200, uid: 501, gid: 501, isDir: true}
	if WritableFor(ownWOnly, 501, func(int) bool { return false }) {
		t.Fatal("自己的 0200 目录（缺执行位）应判为不可写")
	}
	// 文件只需要写位
	ownFile := fakeFileInfo{mode: 0o200, uid: 501, gid: 501}
	if !WritableFor(ownFile, 501, func(int) bool { return false }) {
		t.Fatal("自己的 0200 文件应判为可写（覆盖只看写位）")
	}
}
