// Package atomicfile 提供「同目录临时文件 + fsync + 原子替换」的落盘原语。
//
// 三处落盘共用它：记忆文件（0600，.stele-tmp-* 前缀）、用户主档（保留原权限，
// .stele-agents-* 前缀）、skill 文件（0644，.stele-skill-* 前缀）。目录、权限、
// 前缀各不相同，但「写临时文件 → fsync → 原子替换」和「Windows 上目标被短暂
// 占用时的退避重试」是同一套逻辑，散着写就会出现只有一处修了 Windows。
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write 把 data 原子写到 path，文件权限为 mode，临时文件名前缀为 prefix。
//
// prefix 用来认出「这是 stele 自己留下的临时文件」：记忆目录里的 .stele-tmp-*
// 会被 doctor 报成 unfinished_write；进程正常返回时临时文件一定被清掉，
// 只有被强杀才会留下（规则段与 skill 目录里的同名文件需要手工清理）。
// 失败时清掉临时文件，原因原样返回。
func Write(path string, data []byte, mode os.FileMode, prefix string) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, prefix)
	if err != nil {
		return err
	}
	tmp := f.Name()
	// 清理路径：出错也只能忽略——真正的原因已经在返回值里了，
	// 而进程被强杀时残留的临时文件由 doctor 报出来。
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if err := f.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := Replace(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	SyncDir(dir)
	return nil
}

// SyncDir 尽力把目录项刷盘，失败不影响结果。
func SyncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
