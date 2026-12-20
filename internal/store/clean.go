package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 中间态文件的前缀：崩溃或强杀会在作用域目录里留下它们，doctor 会报出来。
const (
	TrashPrefix = ".stele-trash-" // 改名中途的旧文件
	TmpPrefix   = ".stele-tmp-"   // 原子写中途的临时文件
)

// CleanFileError 是删除某个残留文件失败时的错误。文件名留在结构里而不是塞进字符串，
// 好让 CLI 层按显示口径转义（控制字符文件名不能原样打到终端）。
type CleanFileError struct {
	File string
	Err  error
}

func (e *CleanFileError) Error() string {
	return fmt.Sprintf("删除残留 %s 失败: %v", e.File, e.Err)
}
func (e *CleanFileError) Unwrap() error { return e.Err }

// Leftover 是作用域目录里残留的中间态文件。
type Leftover struct {
	File string `json:"file"`
	Kind string `json:"kind"` // trash | tmp
	Size int64  `json:"size"`
}

// Leftovers 列出残留的中间态文件（只读、不取锁）。
// 目录不存在时返回空。只列普通文件：软链与目录不碰。
func (sc *Scope) Leftovers() ([]Leftover, error) {
	des, err := os.ReadDir(sc.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Leftover
	for _, de := range des {
		name := de.Name()
		var kind string
		switch {
		case strings.HasPrefix(name, TrashPrefix):
			kind = "trash"
		case strings.HasPrefix(name, TmpPrefix):
			kind = "tmp"
		default:
			continue
		}
		info, err := os.Lstat(filepath.Join(sc.Dir, name))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, Leftover{File: name, Kind: kind, Size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out, nil
}

// CleanLeftovers 在目录锁内删除残留的中间态文件，返回删掉的文件。
//
// 持锁的意义：Add/Edit/Remove 都在锁内写临时文件，拿到锁时目录里不会再有「正在写」
// 的临时文件——剩下的都是上次崩溃/强杀的残留，可以安全删。目录不存在时什么都不做
// （也不建目录）。
//
// dryRun 不取锁也不建任何东西（锁文件本身也是目录里的新文件），只列出来。
func (sc *Scope) CleanLeftovers(dryRun bool) ([]Leftover, error) {
	if dryRun {
		return sc.Leftovers()
	}
	if _, err := os.Stat(sc.Dir); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	unlock, err := sc.Lock()
	if err != nil {
		return nil, fmt.Errorf("获取目录锁失败: %w", err)
	}
	defer unlock()
	items, err := sc.Leftovers()
	if err != nil {
		return nil, err
	}
	removed := make([]Leftover, 0, len(items))
	for _, it := range items {
		if err := os.Remove(filepath.Join(sc.Dir, it.File)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, &CleanFileError{File: it.File, Err: err}
		}
		removed = append(removed, it)
	}
	return removed, nil
}
