package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// 中间态文件的前缀：崩溃或强杀会在作用域目录里留下它们，doctor 会报出来。
const (
	TrashPrefix  = ".stele-trash-" // 改名中途的旧文件
	TmpPrefix    = ".stele-tmp-"   // 原子写中途的临时文件
	LockFileName = ".stele.lock"   // 作用域目录锁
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
	// Orphan 为 true 表示这是改名的 trash 残留，但它对应的目标文件已经不存在：
	// 改名在「移动旧文件」与「写新文件」之间被强杀/断电时就是这个状态，这份 trash
	// 可能是该记忆唯一的一份内容。doctor 会点名、clean 默认不删。
	Orphan bool `json:"orphan,omitempty"`
	// Diverged 为 true 表示目标文件回来了，但这份 trash 的内容与它不同：崩溃后用户
	// 可能又写了一条同名记忆，残留里是未合并的旧版本。clean 默认也不删这类。
	Diverged bool `json:"diverged,omitempty"`
	// Unreadable 为 true 表示读不出残留/目标的内容（权限等）或认不出原文件名：
	// 判不了等不等，按「不确定」处理，同样默认不删。
	Unreadable bool `json:"unreadable,omitempty"`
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
		it := Leftover{File: name, Kind: kind, Size: info.Size()}
		if kind == "trash" {
			it.Orphan = trashTargetMissing(sc.Dir, name)
			if !it.Orphan {
				// 目标回来了不等于这份残留就是废纸：崩溃后用户可能又 add 了一条
				// 同名但内容不同的记忆，trash 里那份是旧版本，删了就真没了。
				it.Diverged, it.Unreadable = trashDiffersFromTarget(sc.Dir, name)
			}
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out, nil
}

// trashOriginal 把 `.stele-trash-<X>`（或 `<X>.<n>`）还原成 X。
func trashOriginal(name string) string {
	rest := strings.TrimPrefix(name, TrashPrefix)
	if i := strings.LastIndexByte(rest, '.'); i > 0 {
		if _, err := strconv.Atoi(rest[i+1:]); err == nil {
			rest = rest[:i]
		}
	}
	return rest
}

// OrphanTrashFor 列出目录里「属于这条记忆、且目标文件已经不在」的改名残留
// （`<TrashPrefix><name>` 及其 `.N` 变体）。只认孤儿态：目标还在时那条记忆并没有丢，
// 把残留说成「唯一的一份内容」就是误导（目标还在但内容不同的那类由 doctor/clean 处理）。
// 读目录失败一律按「没有残留」返回空——读侧提示不能盖掉主错误。
func (sc *Scope) OrphanTrashFor(name string) []string {
	if name == "" {
		return nil
	}
	des, err := os.ReadDir(sc.Dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		candidate := de.Name()
		if !strings.HasPrefix(candidate, TrashPrefix) {
			continue
		}
		if trashOriginal(candidate) != name {
			continue
		}
		if !trashTargetMissing(sc.Dir, candidate) {
			continue
		}
		out = append(out, candidate)
	}
	sort.Strings(out)
	return out
}

// IsDivergedTrash 判断给定的 trash 残留是否「目标还在、但内容不同」（供 doctor 使用）。
func IsDivergedTrash(dir, name string) bool {
	if trashTargetMissing(dir, name) {
		return false
	}
	diverged, _ := trashDiffersFromTarget(dir, name)
	return diverged
}

// IsOrphanTrash 判断给定的 trash 残留对应的目标记忆是否已不存在（供 doctor 使用）。
func IsOrphanTrash(dir, name string) bool { return trashTargetMissing(dir, name) }

// trashDiffersFromTarget 判断 trash 残留的内容是否与目标记忆不同。
// 认不出原名或读不出内容时返回 (true, true)：判不了等不等，按「不确定」处理，
// 宁可跳过等人确认，也不静默删。
func trashDiffersFromTarget(dir, name string) (diverged, unreadable bool) {
	orig := trashOriginal(name)
	if orig == "" {
		return true, true
	}
	a, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return true, true
	}
	b, err := os.ReadFile(filepath.Join(dir, orig))
	if err != nil {
		return true, true
	}
	return !bytes.Equal(a, b), false
}

// trashTargetMissing 判断 trash 残留对应的目标记忆是否已经不存在。
func trashTargetMissing(dir, name string) bool {
	orig := trashOriginal(name)
	if orig == "" {
		return false
	}
	fi, err := os.Lstat(filepath.Join(dir, orig))
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	// 只把「普通文件」当作目标回来了：记忆只能是 `<slug>.md` 普通文件，写路径也
	// 明确拒绝软链；同名目录/软链说明这份记忆并没有回来，按孤儿处理（保守）。
	return !fi.Mode().IsRegular()
}

// CleanLeftovers 在目录锁内删除残留的中间态文件，返回删掉的文件。
//
// force=false 时跳过「目标文件已不存在」的 trash 残留：那可能是崩溃前唯一的一份
// 记忆（改名先移动旧文件、再写新文件），删掉就真没了。force=true 才删。
//
// 持锁的意义：Add/Edit/Remove 都在锁内写临时文件，拿到锁时目录里不会再有「正在写」
// 的临时文件——剩下的都是上次崩溃/强杀的残留，可以安全删。目录不存在时什么都不做
// （也不建目录）。
//
// dryRun 不取锁也不建任何东西（锁文件本身也是目录里的新文件），只列出来。
// 返回值：removed 是删掉（或 dry-run 时将删）的项；skipped 是因「目标已不存在、
// 可能是唯一副本」而跳过的项（force=false 时）。
func (sc *Scope) CleanLeftovers(dryRun, force bool) (removed, skipped []Leftover, err error) {
	if _, err := os.Stat(sc.Dir); errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if dryRun {
		items, err := sc.Leftovers()
		if err != nil {
			return nil, nil, err
		}
		removed, skipped := partitionOrphans(items, force)
		return removed, skipped, nil
	}
	unlock, err := sc.Lock()
	if err != nil {
		return nil, nil, fmt.Errorf("获取目录锁失败: %w", err)
	}
	defer unlock()
	items, err := sc.Leftovers()
	if err != nil {
		return nil, nil, err
	}
	removed, skipped = partitionOrphans(items, force)
	for _, it := range removed {
		if err := os.Remove(filepath.Join(sc.Dir, it.File)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return trimmedRemoved(removed, it), skipped, &CleanFileError{File: it.File, Err: err}
		}
	}
	return removed, skipped, nil
}

// partitionOrphans 把残留分成「可以删」与「孤儿/内容有分歧（可能是唯一副本）」，保持原顺序。
func partitionOrphans(items []Leftover, force bool) (removed, skipped []Leftover) {
	for _, it := range items {
		if (it.Orphan || it.Diverged || it.Unreadable) && !force {
			skipped = append(skipped, it)
			continue
		}
		removed = append(removed, it)
	}
	return removed, skipped
}

// trimmedRemoved 只保留实际删成功的项（失败那一项及之后的都没删）。
func trimmedRemoved(planned []Leftover, failed Leftover) []Leftover {
	out := make([]Leftover, 0, len(planned))
	for _, it := range planned {
		if it.File == failed.File {
			break
		}
		out = append(out, it)
	}
	return out
}
