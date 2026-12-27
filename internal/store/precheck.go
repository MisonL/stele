package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"stele/internal/perm"
)

// 这里的函数供写入的 --dry-run 使用：按真跑的顺序检查目录、锁与目标文件的
// 前置条件，但不建目录、不取锁、不 chmod、不创建/修改任何文件。
// 权限位只在可信时（非 Windows、非 root）拿来判断；判不了就放行，让真跑给出
// 真实错误，避免在 ACL/只读卷上误报。

// precheckAddDryRun 按 Add 的顺序预检第一步「Ensure 建目录 + 取锁」：
// 返回 dirExists 表示目录是否原本就存在（不存在时会在 Ensure 里新建 0700，
// 之后的落盘一定可写；存在时才需要在挑完名字后再查一次目录写权限）。
func (sc *Scope) precheckAddDryRun() (dirExists bool, err error) {
	fi, statErr := os.Stat(sc.Dir)
	switch {
	case errors.Is(statErr, os.ErrNotExist):
		// Ensure 的 MkdirAll 需要最近已存在的祖先目录可写；
		// 之后新建的目录是 0700、属主是自己，锁与落盘都够权限。
		base, ok := perm.NearestExistingDir(sc.Dir)
		baseFI, baseErr := os.Stat(base)
		if !ok || baseErr != nil {
			return false, fmt.Errorf("记忆目录 %s 建不出来：没有可用的上级目录（%s 不是目录）", sc.Dir, base)
		}
		if !perm.WritableByMode(baseFI) {
			return false, fmt.Errorf("记忆目录 %s 建不出来：最近的上级目录 %s 不可写（%04o）；先 chmod u+w", sc.Dir, base, baseFI.Mode().Perm())
		}
		return false, nil
	case statErr != nil:
		return false, fmt.Errorf("检查记忆目录 %s 失败: %w", sc.Dir, statErr)
	case !fi.IsDir():
		return false, fmt.Errorf("记忆目录 %s 不是目录", sc.Dir)
	}
	// Ensure 会在取锁前把属主自己的目录收紧到 0700；不是属主时 chmod 失败被忽略，
	// 取锁（缺锁文件时要新建）只能按现有权限位判断。
	if err := sc.precheckLockDryRun(true); err != nil {
		return true, err
	}
	return true, nil
}

func lockOpenHint(path string, err error) error {
	if err == nil {
		return nil
	}
	if fi, lerr := os.Lstat(path); lerr == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%w；运行 stele doctor 查看具体修复命令", err)
	}
	return err
}

// precheckEditRemoveDryRun 按 Edit/Remove 的顺序预检：先取锁，再收紧目录。
// 因此目录当前不可写又缺锁文件时，真跑会在取锁一步失败（不会先 chmod）。
func (sc *Scope) precheckEditRemoveDryRun() error {
	fi, err := os.Stat(sc.Dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return ErrFileNotExists
	case err != nil:
		return fmt.Errorf("检查记忆目录 %s 失败: %w", sc.Dir, err)
	case !fi.IsDir():
		return fmt.Errorf("记忆目录 %s 不是目录", sc.Dir)
	}
	return sc.precheckLockDryRun(false)
}

// precheckLockDryRun 检查真跑 acquireLock 会不会失败，不打开也不创建锁文件。
// tightenBefore=true 表示取锁前目录已经（或会被）收紧到 0700（Add 的 Ensure）；
// 否则取锁发生在收紧之前，缺锁文件时要求目录当前就可写。
func (sc *Scope) precheckLockDryRun(tightenBefore bool) error {
	lockPath := filepath.Join(sc.Dir, lockFileName)
	// Lstat：锁文件是软链（哪怕指向常规文件）也拒绝，与 acquireLock 的
	// no-follow 打开保持一致。
	lfi, err := os.Lstat(lockPath)
	switch {
	case err == nil:
		if !lfi.Mode().IsRegular() {
			return fmt.Errorf("锁文件 %s 不是常规文件（%s），无法取锁；运行 stele doctor 查看具体修复命令", lockPath, lfi.Mode())
		}
		if !perm.CanOpenReadWrite(lfi) {
			return fmt.Errorf("锁文件 %s 不可读写（%04o），无法取锁；先 chmod u+rw", lockPath, lfi.Mode().Perm())
		}
	case errors.Is(err, os.ErrNotExist):
		dfi, derr := os.Stat(sc.Dir)
		if derr != nil {
			return fmt.Errorf("检查记忆目录 %s 失败: %w", sc.Dir, derr)
		}
		dirWritable := perm.WritableByMode(dfi) || (tightenBefore && perm.CanTighten(dfi))
		if !dirWritable {
			return fmt.Errorf("记忆目录 %s 不可写（%04o），无法创建锁文件 %s；先 chmod u+w", sc.Dir, dfi.Mode().Perm(), lockPath)
		}
	default:
		return fmt.Errorf("检查锁文件 %s 失败: %w", lockPath, err)
	}
	return nil
}

// precheckWriteDirDryRun 检查取锁并收紧目录之后，目录能不能接收写入（临时文件/改名/删除）。
func (sc *Scope) precheckWriteDirDryRun(action string) error {
	fi, err := os.Stat(sc.Dir)
	if err != nil {
		return fmt.Errorf("检查记忆目录 %s 失败: %w", sc.Dir, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("记忆目录 %s 不是目录", sc.Dir)
	}
	// Edit/Remove 的 tightenDirMode 在取锁后执行；属主自己的目录会变成 0700。
	if !perm.CanTighten(fi) && !perm.WritableByMode(fi) {
		return fmt.Errorf("记忆目录 %s 不可写（%04o），无法%s；先 chmod u+w", sc.Dir, fi.Mode().Perm(), action)
	}
	return nil
}
