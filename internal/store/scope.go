package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

// Ensure 建目录（权限 0700），并把已存在目录的权限收紧回 0700。
func (sc *Scope) Ensure() error {
	if err := os.MkdirAll(sc.Dir, 0o700); err != nil {
		return err
	}
	tightenDirMode(sc.Dir)
	return nil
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
// 读不动的文件被跳过（详见 ListDetailed）；要发现它们就用 ListDetailed。
func (sc *Scope) List() ([]Entry, error) {
	entries, _, err := sc.list()
	return entries, err
}

// list 是 List 的内部实现：额外返回读不动的文件名。
func (sc *Scope) list() ([]Entry, []string, error) {
	dirents, err := os.ReadDir(sc.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("读取记忆目录失败: %w", err)
	}
	entries := make([]Entry, 0, len(dirents))
	var unreadable []string
	for _, de := range dirents {
		name := de.Name()
		if de.IsDir() || strings.HasPrefix(name, ".") || !guard.IsMemoryName(name) {
			continue
		}
		entry, err := sc.readEntry(name)
		if err != nil {
			// 单个文件读不动（权限/损坏）不该让整个列表失败——一个坏文件不该让
			// ls 与 doctor 一起挂掉。但也不能静默吞掉：文件名单独收集起来，
			// 由调用方报出去（doctor 报 unreadable，ls 警告并返回非 0）。
			if errors.Is(err, ErrNotMemory) {
				continue
			}
			unreadable = append(unreadable, name)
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
	sort.Strings(unreadable)
	return entries, unreadable, nil
}

// ListResult 是一次列举的完整结果：读得到的条目，加上读不动的文件名。
type ListResult struct {
	Entries    []Entry
	Unreadable []string
}

// ListDetailed 列出记忆，并单独给出读不动的文件（权限不足、内容损坏等）。
// 单个文件读不动不算整个列表失败——但必须能被发现，否则「列全了」是假的。
func (sc *Scope) ListDetailed() (ListResult, error) {
	entries, unreadable, err := sc.list()
	if err != nil {
		return ListResult{}, err
	}
	return ListResult{Entries: entries, Unreadable: unreadable}, nil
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

// validateReadName 只要求「单段 + .md 后缀」。手写文件的名字可能不合 slug 规范，
// 但它们也是记忆，读得出来比读不出来重要；不规范由 doctor 报告。
func validateReadName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%w: 文件名为空", guard.ErrInvalidName)
	case strings.HasPrefix(name, "."):
		// 点开头的是 stele 自己的中间态（.stele-trash-*、.stele-tmp-*）与隐藏文件：
		// ls 看不见它们，却能被 cat 读到、还能被 edit——这类要拒。
		//
		// 控制字符与 Windows 保留设备名反而**不能**在读路径拒：它们可能是写路径
		// 还没收紧时落下的、或用户手写的文件。读路径拒掉它们会让记忆既读不到
		// 也删不掉，更糟的是 doctor 的密钥扫描会静默跳过它们。这类名字由 doctor
		// 报 bad_name 提示级，读照常允许（ls/find/cat 的输出会转义控制字符）。
		return fmt.Errorf("%w: 文件名不能以 . 开头", guard.ErrInvalidName)
	case strings.IndexByte(name, 0) >= 0:
		// NUL 不是合法文件名：让它走到 open 只会得到一句 OS 错误（exit 1），
		// 而且 NUL 会原样进 stderr。ID 里还原出的 \x00 属用法错误（2）。
		return fmt.Errorf("%w: 文件名不能包含 NUL 字符", guard.ErrInvalidName)
	case strings.Contains(name, "/") || (runtime.GOOS == "windows" && strings.Contains(name, `\`)):
		// 反斜杠只在 Windows 是路径分隔符；unix 上它是合法文件名字符。读路径放宽到
		// 「这个平台上确实不是一个路径」：否则手写的 `a\x41.md` 既读不到也删不掉
		// （ls 会列出它、doctor 也不报阻断）。写路径仍不许落这种名字（guard.ValidateFileName）。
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
