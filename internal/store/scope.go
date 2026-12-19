package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"stele/internal/guard"
)

// ErrNotMemory 表示路径不是常规文件（软链等），不当作记忆。
var ErrNotMemory = errors.New("不是常规文件")

// Kind 是作用域类型。
type Kind string

const (
	// KindProject 是仓库级记忆。
	KindProject Kind = "project"
	// KindGlobal 是跨项目记忆。
	KindGlobal Kind = "global"
)

func (k Kind) String() string { return string(k) }

// Scope 是一个具体记忆目录。
type Scope struct {
	Kind Kind
	Dir  string
	Repo *Repo
}

// GlobalScope 返回 global 作用域。
func (s *Store) GlobalScope() *Scope {
	return &Scope{Kind: KindGlobal, Dir: s.GlobalDir()}
}

// ProjectScope 返回当前仓库的 project 作用域。
func (s *Store) ProjectScope() (*Scope, error) {
	repo, err := FindRepo(s.Cwd)
	if err != nil {
		return nil, err
	}
	return &Scope{Kind: KindProject, Dir: s.ProjectDir(repo.ID), Repo: repo}, nil
}

// Scope 按类型返回作用域；project 需要能识别仓库。
func (s *Store) Scope(kind Kind) (*Scope, error) {
	if kind == KindGlobal {
		return s.GlobalScope(), nil
	}
	return s.ProjectScope()
}

// Lock 获取作用域目录锁，返回解锁函数。写路径与它共用同一把锁。
func (sc *Scope) Lock() (func(), error) {
	lock, err := acquireLock(sc.Dir)
	if err != nil {
		return nil, err
	}
	return func() { lock.release() }, nil
}

// Ensure 建目录，权限 0700。
func (sc *Scope) Ensure() error {
	return os.MkdirAll(sc.Dir, 0o700)
}

// Entry 是目录里一份记忆的读取结果。
type Entry struct {
	File  string
	Doc   Doc
	ETag  string
	MTime time.Time
	Size  int
}

// ID 是去掉 .md 后缀的文件名，也是用户输入时用的标识。
func (e Entry) ID() string {
	return strings.TrimSuffix(e.File, filepath.Ext(e.File))
}

// FilePath 返回该文件的绝对路径。
func (sc *Scope) FilePath(file string) string {
	return filepath.Join(sc.Dir, file)
}

// List 扫描目录里的记忆文件，按 mtime 倒序（最近的在前），同时间按文件名升序。
// 目录里任何 *.md（保留名除外）都是一条记忆，没有索引需要对齐。
func (sc *Scope) List() ([]Entry, error) {
	dirents, err := os.ReadDir(sc.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取记忆目录失败: %w", err)
	}
	entries := make([]Entry, 0, len(dirents))
	for _, de := range dirents {
		name := de.Name()
		if de.IsDir() || strings.HasPrefix(name, ".") || !guard.IsMemoryName(name) {
			continue
		}
		entry, err := sc.readEntry(name)
		if err != nil {
			// 单个文件读不动（权限/损坏）不该让整个列表失败；
			// doctor 会对 unreadable 单独报告。
			if !errors.Is(err, ErrNotMemory) {
				return nil, err
			}
			continue
		}
		entries = append(entries, *entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].MTime.Equal(entries[j].MTime) {
			return entries[i].MTime.After(entries[j].MTime)
		}
		return entries[i].File < entries[j].File
	})
	return entries, nil
}

// Read 读取单个记忆文件。
func (sc *Scope) Read(file string) (*Entry, error) {
	if err := validateReadName(file); err != nil {
		return nil, err
	}
	return sc.readEntry(file)
}

// Raw 返回文件原始字节，供体检扫描密钥。
func (sc *Scope) Raw(file string) ([]byte, error) {
	if err := validateReadName(file); err != nil {
		return nil, err
	}
	return os.ReadFile(sc.FilePath(file))
}

func (sc *Scope) readEntry(file string) (*Entry, error) {
	path := sc.FilePath(file)
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s 不是常规文件（软链/设备文件不当作记忆）", ErrNotMemory, file)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	return &Entry{
		File:  file,
		Doc:   ParseDoc(file, string(data)),
		ETag:  ETag(data),
		MTime: fi.ModTime(),
		Size:  len(data),
	}, nil
}

// ValidateReadName 供 CLI 在拼出「记忆不存在」之前把非法 id 判成用法错误（exit 2）。
// 读路径的校验比写路径松（手写文件的名字可能不合 slug），但非法名字必须是用法
// 错误而不是「不存在」。
func ValidateReadName(name string) error { return validateReadName(name) }

// hasControlChar 判断名字里有没有控制字符（C0/C1 与 DEL）。
func hasControlChar(name string) bool {
	for _, r := range name {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return true
		}
	}
	return false
}

// validateReadName 只要求「单段 + .md 后缀」。手写文件的名字可能不合 slug 规范，
// 但它们也是记忆，读得出来比读不出来重要；不规范由 doctor 报告。
func validateReadName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%w: 文件名为空", guard.ErrInvalidName)
	case strings.HasPrefix(name, "."):
		// 点开头的是 stele 自己的中间态（.stele-trash-*、.stele-tmp-*）与隐藏文件：
		// ls 看不见它们，却能被 cat 读到、还能被 edit——读路径不能比写路径松。
		return fmt.Errorf("%w: 文件名不能以 . 开头", guard.ErrInvalidName)
	case hasControlChar(name):
		return fmt.Errorf("%w: 文件名不能包含控制字符", guard.ErrInvalidName)
	case guard.IsWindowsDeviceName(name):
		return fmt.Errorf("%w: %s 是 Windows 保留设备名", guard.ErrInvalidName, name)
	case strings.ContainsAny(name, `/\`):
		return fmt.Errorf("%w: 文件名不能包含路径分隔符", guard.ErrInvalidName)
	case name == "." || name == "..":
		return fmt.Errorf("%w: 文件名不能是 %s", guard.ErrInvalidName, name)
	case name != filepath.Base(name):
		return fmt.Errorf("%w: 文件名必须是单段", guard.ErrInvalidName)
	case guard.IsReservedName(name):
		return fmt.Errorf("%w: %s 是保留文件名", guard.ErrInvalidName, guard.IndexFileName)
	case !strings.EqualFold(filepath.Ext(name), ".md"):
		return fmt.Errorf("%w: 文件名必须以 .md 结尾", guard.ErrInvalidName)
	}
	return nil
}
