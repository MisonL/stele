package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"stele/internal/atomicfile"
	"stele/internal/guard"
)

// 写入相关的哨兵错误，CLI 负责翻译成可操作的中文提示。
var (
	ErrTitleRequired = errors.New("缺少标题")
	ErrTitleExists   = errors.New("同名记忆已存在")
	ErrFileNotExists = errors.New("文件不存在")
	ErrETagRequired  = errors.New("缺少 etag")
	ErrETagMismatch  = errors.New("etag 不匹配")
	ErrSecret        = errors.New("命中密钥规则")
)

// maxNameSlots 是重名后缀的上限，防止病态目录里无限循环。
const maxNameSlots = 200

// ETagRequiredError 带上当前 etag，省掉调用方一次读取往返。
type ETagRequiredError struct {
	Current string
}

func (e *ETagRequiredError) Error() string {
	if e.Current == "" {
		return "缺少 etag"
	}
	return "缺少 etag：先 cat 看当前内容，再带 --etag 重试（当前 " + e.Current + "）"
}

// Is 让 errors.Is(err, ErrETagRequired) 成立。
func (e *ETagRequiredError) Is(target error) bool { return target == ErrETagRequired }

// ETagMismatchError 带上当前 etag，方便调用方先读再写。
type ETagMismatchError struct {
	Current string
}

func (e *ETagMismatchError) Error() string { return "etag 不匹配（当前 " + e.Current + "）" }

// Is 让 errors.Is(err, ErrETagMismatch) 成立。
func (e *ETagMismatchError) Is(target error) bool { return target == ErrETagMismatch }

// TitleExistsError 说明目录里已有同名记忆，带上文件名与当前 etag。
type TitleExistsError struct {
	File string
	ETag string
}

func (e *TitleExistsError) Error() string {
	return "已存在同名记忆 " + e.File + "（etag " + e.ETag + "）"
}

// Is 让 errors.Is(err, ErrTitleExists) 成立。
func (e *TitleExistsError) Is(target error) bool { return target == ErrTitleExists }

// SecretError 只带规则名与行号，不回显原文。
type SecretError struct {
	Rule string
	Line int
}

func (e *SecretError) Error() string {
	return fmt.Sprintf("命中密钥规则 %s（第 %d 行）", e.Rule, e.Line)
}

// Is 让 errors.Is(err, ErrSecret) 成立。
func (e *SecretError) Is(target error) bool { return target == ErrSecret }

// AddRequest 是新建一条记忆。DryRun 只校验并计算将写入的文件名与 etag，
// 不建目录、不取锁、不落盘。
type AddRequest struct {
	Title  string
	When   string
	Body   string
	DryRun bool
}

// EditRequest 是更新一条已有记忆。Set* 为 true 表示该字段被显式指定，
// 否则继承 frontmatter 里实际写着的值（没有就继续降级）。
type EditRequest struct {
	File string
	ETag string

	Title string
	When  string
	Body  string

	SetTitle bool
	SetWhen  bool
	SetBody  bool
	// DryRun 只校验并计算将写入的文件名与 etag，不取锁、不收紧目录、不落盘。
	DryRun bool
}

// Result 是一次写入的结果。
type Result struct {
	File    string
	ETag    string
	Renamed bool
}

// ErrInvalidTitle 表示标题生成的记忆文件名不合法（Windows 保留设备名、控制字符、
// 保留名）。这是用法问题（换个标题就行），不是运行时故障。
var ErrInvalidTitle = errors.New("标题不合法")

// Add 在目录锁内完成「挑名字 → 落盘」，绝不覆盖已有文件。
// DryRun 走同一套校验（目录/锁、撞名、软链、密钥），但不建目录、不取锁、不落盘。
func (sc *Scope) Add(req AddRequest) (*Result, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return nil, ErrTitleRequired
	}
	if req.DryRun {
		dirExists, err := sc.precheckAddDryRun()
		if err != nil {
			return nil, err
		}
		return sc.add(req, title, true, dirExists)
	}
	if err := sc.Ensure(); err != nil {
		return nil, fmt.Errorf("创建记忆目录失败: %w", err)
	}
	lock, err := acquireLock(sc.Dir)
	if err != nil {
		return nil, fmt.Errorf("获取锁失败: %w", err)
	}
	defer lock.release()
	return sc.add(req, title, false, false)
}

// add 在已满足前置条件（目录就绪并持有锁，或 dry-run 预检通过）后完成
// 「挑名字 → 校验 → 落盘（dry-run 到此为止）」。
func (sc *Scope) add(req AddRequest, title string, dryRun, dirExists bool) (*Result, error) {
	file, err := sc.pickName(title, "")
	if err != nil {
		return nil, err
	}
	path := sc.FilePath(file)
	if err := guard.EnsureNoSymlink(sc.Dir, path); err != nil {
		return nil, err
	}
	content := RenderDoc(Doc{Title: title, When: strings.TrimSpace(req.When), Body: req.Body})
	if err := scanContent(content); err != nil {
		return nil, err
	}
	if dryRun {
		if dirExists {
			if err := sc.precheckWriteDirDryRun("写入记忆"); err != nil {
				return nil, err
			}
		}
		return &Result{File: file, ETag: ETag([]byte(content))}, nil
	}
	if err := WriteFileAtomic(path, []byte(content)); err != nil {
		return nil, fmt.Errorf("写入 %s 失败: %w", file, err)
	}
	return &Result{File: file, ETag: ETag([]byte(content))}, nil
}

// Edit 在目录锁内完成「校验 etag → 合并元数据 → 落盘（必要时改名）」。
// DryRun 走同一套校验与计算，但不取锁、不收紧目录、不改名、不落盘。
func (sc *Scope) Edit(req EditRequest) (*Result, error) {
	file := req.File
	if err := validateReadName(file); err != nil {
		return nil, err
	}
	path := sc.FilePath(file)
	if _, err := os.Stat(sc.Dir); errors.Is(err, os.ErrNotExist) {
		return nil, ErrFileNotExists
	}
	if req.DryRun {
		if err := sc.precheckEditRemoveDryRun(); err != nil {
			return nil, err
		}
	} else {
		lock, err := acquireLock(sc.Dir)
		if err != nil {
			return nil, fmt.Errorf("获取锁失败: %w", err)
		}
		defer lock.release()
		// 写操作都收紧目录权限：SECURITY/DESIGN 承诺 0700，不能只在 add 时兑现
		// （edit/rm 也写入这个目录，且「下次写入会自动收紧」的文案得是真的）。
		tightenDirMode(sc.Dir)
	}

	// 软链检查在锁内做（与 Add 一致）：锁外检查后再取锁，中间文件可能被换成
	// 软链——那就是一个 TOCTOU 窗口。
	if err := guard.EnsureNoSymlink(sc.Dir, path); err != nil {
		return nil, err
	}

	current, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrFileNotExists
	}
	if err != nil {
		return nil, err
	}
	if req.ETag == "" {
		return nil, &ETagRequiredError{Current: ETag(current)}
	}
	if ETag(current) != req.ETag {
		return nil, &ETagMismatchError{Current: ETag(current)}
	}

	doc := ParseDoc(file, string(current))
	title := doc.StoredTitle
	if req.SetTitle {
		title = strings.TrimSpace(req.Title)
		if title == "" {
			return nil, ErrTitleRequired
		}
	}
	when := doc.StoredWhen
	if req.SetWhen {
		when = strings.TrimSpace(req.When)
	}
	body := doc.Body
	if req.SetBody {
		body = req.Body
	}
	doc.Title, doc.When, doc.Body = title, when, body
	content := RenderDoc(doc)
	if err := scanContent(content); err != nil {
		return nil, err
	}

	target := file
	renamed := false
	if req.SetTitle {
		next, err := sc.pickName(title, file)
		if err != nil {
			return nil, err
		}
		target, renamed = next, next != file
	}
	targetPath := sc.FilePath(target)
	if err := guard.EnsureNoSymlink(sc.Dir, targetPath); err != nil {
		return nil, err
	}
	if req.DryRun {
		if renamed {
			// 真跑的顺序是先找改名中间态名字，再落盘（目录不可写时替换失败）。
			if _, err := sc.pickTrashName(file); err != nil {
				return nil, err
			}
			if err := sc.precheckWriteDirDryRun("改名"); err != nil {
				return nil, err
			}
		} else {
			if err := sc.precheckWriteDirDryRun("更新记忆"); err != nil {
				return nil, err
			}
			if reason := atomicfile.ReplaceBlockedReason(targetPath); reason != "" {
				return nil, fmt.Errorf("写入 %s 失败：%s", target, reason)
			}
		}
		return &Result{File: target, ETag: ETag([]byte(content)), Renamed: renamed}, nil
	}
	if !renamed {
		if err := WriteFileAtomic(targetPath, []byte(content)); err != nil {
			return nil, fmt.Errorf("写入 %s 失败: %w", target, err)
		}
		return &Result{File: target, ETag: ETag([]byte(content))}, nil
	}

	// 改标题时先把旧文件挪成一个点文件（List 跳过 . 前缀），再写新文件，最后删点文件。
	// 这样任一时刻读侧最多看到一条记忆；进程死在中间也只剩一个点文件，
	// 而不是「新旧两条同名内容」这种会诱发歧义的状态。
	trash, err := sc.pickTrashName(file)
	if err != nil {
		return nil, err
	}
	if err := atomicfile.Replace(path, trash); err != nil {
		return nil, fmt.Errorf("改名失败：无法移动旧文件 %s: %w", file, err)
	}
	if err := WriteFileAtomic(targetPath, []byte(content)); err != nil {
		_ = atomicfile.Replace(trash, path) // 尽力回滚
		return nil, fmt.Errorf("写入 %s 失败: %w", target, err)
	}
	// 删不掉旧文件也不影响正确性：残留的是点文件，读取会跳过，
	// doctor 会报出来。这里刻意忽略错误。
	_ = os.Remove(trash)
	return &Result{File: target, ETag: ETag([]byte(content)), Renamed: true}, nil
}

// pickTrashName 给改名的中间态找一个不存在的点文件路径。
// 上次崩溃留下的 .stele-trash-<file> 是还在的旧内容：直接覆盖它，那份内容
// 就没了（doctor 会报残留，但内容已经没了）。所以这里加后缀避开它。
func (sc *Scope) pickTrashName(file string) (string, error) {
	base := filepath.Join(sc.Dir, ".stele-trash-"+file)
	if _, err := os.Lstat(base); errors.Is(err, os.ErrNotExist) {
		return base, nil
	} else if err != nil {
		return "", fmt.Errorf("检查改名中间态 %s 失败: %w", base, err)
	}
	for i := 1; i < 1000; i++ {
		candidate := fmt.Sprintf("%s.%d", base, i)
		if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", fmt.Errorf("检查改名中间态 %s 失败: %w", candidate, err)
		}
	}
	return "", fmt.Errorf("改名中间态 %s 已被占满，无法改名；请手工清理该目录下的 .stele-trash-* 残留", base)
}

// Remove 校验 etag 后删除文件。DryRun 只校验并报告将删除的文件，
// 不取锁、不收紧目录、不删除。
func (sc *Scope) Remove(file, etag string, dry bool) (*Result, error) {
	if err := validateReadName(file); err != nil {
		return nil, err
	}
	path := sc.FilePath(file)
	if _, err := os.Stat(sc.Dir); errors.Is(err, os.ErrNotExist) {
		return nil, ErrFileNotExists
	}
	if dry {
		if err := sc.precheckEditRemoveDryRun(); err != nil {
			return nil, err
		}
	} else {
		lock, err := acquireLock(sc.Dir)
		if err != nil {
			return nil, fmt.Errorf("获取锁失败: %w", err)
		}
		defer lock.release()
		// 同 Edit：写目录的路径都收紧权限（rm 也改目录内容）。
		tightenDirMode(sc.Dir)
	}

	// 软链检查在锁内做（与 Add、Edit 一致）：避免检查与操作之间的 TOCTOU 窗口。
	if err := guard.EnsureNoSymlink(sc.Dir, path); err != nil {
		return nil, err
	}

	current, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrFileNotExists
	}
	if err != nil {
		return nil, err
	}
	if etag == "" {
		return nil, &ETagRequiredError{Current: ETag(current)}
	}
	if ETag(current) != etag {
		return nil, &ETagMismatchError{Current: ETag(current)}
	}
	if dry {
		if err := sc.precheckWriteDirDryRun("删除记忆"); err != nil {
			return nil, err
		}
		if reason := atomicfile.ReplaceBlockedReason(path); reason != "" {
			return nil, fmt.Errorf("删除 %s 失败：%s", file, reason)
		}
		return &Result{File: file, ETag: ETag(current)}, nil
	}
	if err := os.Remove(path); err != nil {
		return nil, fmt.Errorf("删除 %s 失败: %w", file, err)
	}
	return &Result{File: file, ETag: ETag(current)}, nil
}

// pickName 在目录锁内挑一个可用文件名：<slug>.md，重名追加 -2、-3。
// 文件名相同且标题也相同说明是同一条记忆，报 ErrTitleExists 让调用方改用
// stele edit；exclude 是「允许覆盖自己」的当前文件名（改名场景）。
func (sc *Scope) pickName(title, exclude string) (string, error) {
	base := strings.TrimSuffix(guard.FileNameFor(title), ".md")
	for i := 1; i <= maxNameSlots; i++ {
		name := base + ".md"
		if i > 1 {
			name = fmt.Sprintf("%s-%d.md", base, i)
		}
		if err := guard.ValidateFileName(name); err != nil {
			// 名字本身不合法（Windows 保留设备名、控制字符、保留名）时不能静默
			// 换下一个槽位（NUL → NUL-2.md）：那会造出与标题对不上的文件，
			// 而且「NUL」这份记忆永远 cat 不到。直接告诉调用方，并说清
			// 用户输入的标题实际落成了哪个文件名。
			return "", fmt.Errorf("%w: 标题 %q 落成的文件名 %s 不合法（%v）；请换个标题",
				ErrInvalidTitle, title, name, err)
		}
		if name == exclude {
			return name, nil
		}
		data, err := os.ReadFile(sc.FilePath(name))
		if errors.Is(err, os.ErrNotExist) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
		if ParseDoc(name, string(data)).Title == title {
			return "", &TitleExistsError{File: name, ETag: ETag(data)}
		}
	}
	return "", fmt.Errorf("同名文件已超过 %d 个，请换个标题", maxNameSlots)
}

// scanContent 在落盘前扫凭证正则，命中即拒，没有绕过开关。
func scanContent(content string) error {
	if finding, hit := guard.ScanSecrets(content); hit {
		return &SecretError{Rule: finding.Rule, Line: finding.Line}
	}
	return nil
}
