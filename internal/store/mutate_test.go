package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func newTestScope(t *testing.T) *Scope {
	t.Helper()
	root := t.TempDir()
	return New(root, root).GlobalScope()
}

func sampleAdd() AddRequest {
	return AddRequest{
		Title: "发版审批",
		When:  "涉及生产发布时触发",
		Body:  "发版前找小周审批。",
	}
}

func TestAddCreatesFile(t *testing.T) {
	sc := newTestScope(t)
	res, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if res.File != "发版审批.md" {
		t.Fatalf("文件名 = %q", res.File)
	}
	if len(res.ETag) != 12 {
		t.Fatalf("etag = %q，期望 12 位", res.ETag)
	}
	if res.Renamed {
		t.Fatal("新建不应标记为改名")
	}
	entry, err := sc.Read(res.File)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Doc.Title != "发版审批" || entry.Doc.When != "涉及生产发布时触发" {
		t.Fatalf("读回内容不对: %+v", entry.Doc)
	}
	if ETag([]byte(RenderDoc(entry.Doc))) != res.ETag {
		t.Fatal("返回的 etag 与文件内容不一致")
	}
}

func TestAddRequiresTitle(t *testing.T) {
	sc := newTestScope(t)
	if _, err := sc.Add(AddRequest{Body: "无标题"}); !errors.Is(err, ErrTitleRequired) {
		t.Fatalf("err = %v, want ErrTitleRequired", err)
	}
}

func TestAddDuplicateTitleIsRejected(t *testing.T) {
	sc := newTestScope(t)
	first, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	_, err = sc.Add(sampleAdd())
	if !errors.Is(err, ErrTitleExists) {
		t.Fatalf("err = %v, want ErrTitleExists", err)
	}
	var exists *TitleExistsError
	if errors.As(err, &exists) {
		if exists.File != first.File {
			t.Fatalf("错误里应指向已有文件 %s，实际 %s", first.File, exists.File)
		}
		if exists.ETag != first.ETag {
			t.Fatalf("错误里应带当前 etag %s，实际 %s", first.ETag, exists.ETag)
		}
	} else {
		t.Fatal("错误类型应可取出文件名与 etag")
	}
}

// 不同标题但同一个 slug 时，才用 -2 后缀区分。
func TestAddSlugCollisionGetsSuffix(t *testing.T) {
	sc := newTestScope(t)
	a, err := sc.Add(AddRequest{Title: "a b", Body: "第一"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := sc.Add(AddRequest{Title: "a/b", Body: "第二"})
	if err != nil {
		t.Fatalf("slug 撞车应追加后缀而不是失败: %v", err)
	}
	if a.File != "a_b.md" || b.File != "a_b-2.md" {
		t.Fatalf("文件名 = %q / %q", a.File, b.File)
	}
}

func TestEditRequiresETagAndReportsCurrent(t *testing.T) {
	sc := newTestScope(t)
	res, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	_, err = sc.Edit(EditRequest{File: res.File, Body: "新正文", SetBody: true})
	if !errors.Is(err, ErrETagRequired) {
		t.Fatalf("err = %v, want ErrETagRequired", err)
	}
	var req *ETagRequiredError
	if errors.As(err, &req) && req.Current != res.ETag {
		t.Fatalf("错误里应带当前 etag %s，实际 %q", res.ETag, req.Current)
	}

	if _, err := sc.Edit(EditRequest{File: res.File, ETag: "deadbeef0000", Body: "x", SetBody: true}); !errors.Is(err, ErrETagMismatch) {
		t.Fatalf("err = %v, want ErrETagMismatch", err)
	}
}

func TestEditBodyKeepsMetadataAndUnknownKeys(t *testing.T) {
	sc := newTestScope(t)
	if err := sc.Ensure(); err != nil {
		t.Fatal(err)
	}
	// 人手写的文件：带自定义键，且 body 里有内容。
	raw := "---\ntitle: 手写条目\nwhen: 手工触发\nreviewer: 小周\n---\n\n原始正文。\n"
	path := filepath.Join(sc.Dir, "手写条目.md")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	entry, err := sc.Read("手写条目.md")
	if err != nil {
		t.Fatal(err)
	}
	res, err := sc.Edit(EditRequest{File: "手写条目.md", ETag: entry.ETag, Body: "更新后的正文。", SetBody: true})
	if err != nil {
		t.Fatalf("Edit: %v", err)
	}
	data, err := os.ReadFile(sc.FilePath(res.File))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "reviewer: 小周") {
		t.Fatalf("自定义 frontmatter 键被抹掉了:\n%s", text)
	}
	if !strings.Contains(text, "title: 手写条目") || !strings.Contains(text, "when: 手工触发") {
		t.Fatalf("元数据应被继承:\n%s", text)
	}
	if !strings.Contains(text, "更新后的正文。") || strings.Contains(text, "原始正文。") {
		t.Fatalf("正文没有替换:\n%s", text)
	}
}

func TestEditOnlyWhenKeepsBody(t *testing.T) {
	sc := newTestScope(t)
	res, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sc.Edit(EditRequest{File: res.File, ETag: res.ETag, When: "新的触发条件", SetWhen: true}); err != nil {
		t.Fatalf("Edit: %v", err)
	}
	entry, err := sc.Read(res.File)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Doc.When != "新的触发条件" {
		t.Fatalf("when 没更新: %q", entry.Doc.When)
	}
	if !strings.Contains(entry.Doc.Body, "小周") {
		t.Fatalf("正文被清空了: %q", entry.Doc.Body)
	}
}

func TestEditRenameOnTitleChange(t *testing.T) {
	sc := newTestScope(t)
	res, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	out, err := sc.Edit(EditRequest{File: res.File, ETag: res.ETag, Title: "审批流程", SetTitle: true})
	if err != nil {
		t.Fatalf("Edit: %v", err)
	}
	if !out.Renamed || out.File != "审批流程.md" {
		t.Fatalf("改标题应重命名，实际 renamed=%v file=%q", out.Renamed, out.File)
	}
	if _, err := os.Stat(sc.FilePath(res.File)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("旧文件应被删除")
	}
}

func TestEditMissingFile(t *testing.T) {
	sc := newTestScope(t)
	_, err := sc.Edit(EditRequest{File: "nope.md", ETag: "aaaaaaaaaaaa", Body: "x", SetBody: true})
	if !errors.Is(err, ErrFileNotExists) {
		t.Fatalf("err = %v, want ErrFileNotExists", err)
	}
}

func TestRemoveNeedsETag(t *testing.T) {
	sc := newTestScope(t)
	res, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sc.Remove(res.File, "", false); !errors.Is(err, ErrETagRequired) {
		t.Fatalf("err = %v, want ErrETagRequired", err)
	}
	if _, err := sc.Remove(res.File, "deadbeef0000", false); !errors.Is(err, ErrETagMismatch) {
		t.Fatalf("err = %v, want ErrETagMismatch", err)
	}
	if _, err := sc.Remove(res.File, res.ETag, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(sc.FilePath(res.File)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("删除后文件仍在")
	}
}

func TestAddRejectsSecrets(t *testing.T) {
	sc := newTestScope(t)
	_, err := sc.Add(AddRequest{Title: "泄漏", Body: "token: ghp_0123456789abcdefghijklmnopqrstuvwx"})
	if !errors.Is(err, ErrSecret) {
		t.Fatalf("err = %v, want ErrSecret", err)
	}
}

// 并发 add 必须各得一个文件名，不能互相覆盖。
func TestAddConcurrent(t *testing.T) {
	sc := newTestScope(t)
	const n = 20
	var wg sync.WaitGroup
	results := make([]*Result, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = sc.Add(AddRequest{Title: fmt.Sprintf("并发条目 %02d", i), When: "并发", Body: fmt.Sprintf("第 %d 条", i)})
		}(i)
	}
	wg.Wait()
	seen := map[string]bool{}
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("第 %d 个 add 失败: %v", i, errs[i])
		}
		if seen[results[i].File] {
			t.Fatalf("出现重复文件名: %s", results[i].File)
		}
		seen[results[i].File] = true
	}
	entries, err := sc.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != n {
		t.Fatalf("文件数 = %d, want %d", len(entries), n)
	}
}

func TestScopeRootSymlinkAllowedFileSymlinkRejected(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, New(root, root).GlobalDir()); err != nil {
		t.Skipf("当前环境不支持软链: %v", err)
	}
	sc := New(root, root).GlobalScope()
	res, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatalf("记忆目录本身是软链时应允许写入: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, res.File)); err != nil {
		t.Fatalf("文件应落在软链指向的真实目录里: %v", err)
	}

	sc2 := newTestScope(t)
	if err := sc2.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(sc2.Dir, "link.md")); err != nil {
		t.Skipf("当前环境不支持软链: %v", err)
	}
	if _, err := sc2.Edit(EditRequest{File: "link.md", ETag: "x", Body: "y", SetBody: true}); err == nil {
		t.Fatal("目标文件是软链时必须拒绝")
	}
}

func TestFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 没有 POSIX 权限位：Go 的 chmod 只映射只读属性，权限断言只在 unix 上成立")
	}
	sc := newTestScope(t)
	res, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(sc.FilePath(res.File))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("文件权限 = %v, want 0600", fi.Mode().Perm())
	}
	di, err := os.Stat(sc.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("目录权限 = %v, want 0700", di.Mode().Perm())
	}
}

// 手写的无 frontmatter 文件也要能被识别：标题退到首个 "# " 行，when 退到首个非空正文行。
func TestHandWrittenFileFallback(t *testing.T) {
	sc := newTestScope(t)
	if err := sc.Ensure(); err != nil {
		t.Fatal(err)
	}
	raw := "# 部署窗口\n\n每周四晚上发布，避开白天高峰。\n"
	if err := os.WriteFile(filepath.Join(sc.Dir, "部署窗口.md"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	entry, err := sc.Read("部署窗口.md")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Doc.Title != "部署窗口" {
		t.Fatalf("title = %q", entry.Doc.Title)
	}
	if !strings.Contains(entry.Doc.When, "每周四晚上发布") {
		t.Fatalf("when 降级取值不对: %q", entry.Doc.When)
	}
}

// 改名时若上次的中间态还在（崩溃残留），不能直接把它覆盖掉——那份内容就没了。
func TestRenameKeepsLeftoverTrash(t *testing.T) {
	sc := newTestScope(t)
	res, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	leftover := filepath.Join(sc.Dir, ".stele-trash-"+res.File)
	kept := "---\ntitle: 旧内容\nwhen: x\n---\n\n上次崩溃留下的内容\n"
	if err := os.WriteFile(leftover, []byte(kept), 0o600); err != nil {
		t.Fatal(err)
	}
	// 改名（改标题会触发改名路径）。
	out, err := sc.Edit(EditRequest{File: res.File, ETag: res.ETag, Title: "新标题", SetTitle: true})
	if err != nil {
		t.Fatalf("改名应成功: %v", err)
	}
	if !out.Renamed {
		t.Fatal("应是改名")
	}
	data, err := os.ReadFile(leftover)
	if err != nil {
		t.Fatalf("残留文件应还在: %v", err)
	}
	if string(data) != kept {
		t.Fatalf("残留内容被覆盖了: %q", string(data))
	}
	// 新记忆在别处，旧的中间态另存了一份。
	if _, err := os.Stat(filepath.Join(sc.Dir, out.File)); err != nil {
		t.Fatalf("新文件应存在: %v", err)
	}
}

// Edit / Remove 的软链检查必须在目录锁内（与 Add 一致），
// 否则检查与操作之间存在 TOCTOU 窗口。
//
// 这里用「软链被拒之后目录里应留下 .stele.lock」来钉住顺序：锁文件是
// acquireLock 里 O_CREATE 建出来的，检查在锁外的话这个文件不会出现。
// 两个操作各用一个全新目录——否则先跑的那个会替后跑的那个建出锁文件。
func TestEditAndRemoveRejectSymlinkedFile(t *testing.T) {
	// 软链指向目录外的普通文件：这样「读它」本身不会失败，拒绝只能来自软链检查。
	outside := filepath.Join(t.TempDir(), "outside.md")
	outsideData := []byte("---\ntitle: 外部\nwhen: x\n---\n\n外部内容\n")
	if err := os.WriteFile(outside, outsideData, 0o600); err != nil {
		t.Fatal(err)
	}
	scopeWithSymlink := func(t *testing.T) *Scope {
		t.Helper()
		sc := newTestScope(t)
		if err := sc.Ensure(); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(sc.Dir, "link.md")); err != nil {
			t.Skipf("当前环境不支持软链: %v", err)
		}
		return sc
	}
	lockExists := func(t *testing.T, sc *Scope) bool {
		t.Helper()
		_, err := os.Lstat(filepath.Join(sc.Dir, lockFileName))
		return err == nil
	}

	t.Run("edit", func(t *testing.T) {
		sc := scopeWithSymlink(t)
		_, err := sc.Edit(EditRequest{File: "link.md", ETag: "x", Body: "y", SetBody: true})
		if err == nil {
			t.Fatal("Edit：目标是软链时必须拒绝")
		}
		if !strings.Contains(err.Error(), "软链") {
			t.Fatalf("错误应说明是软链: %v", err)
		}
		if !lockExists(t, sc) {
			t.Fatalf("软链检查应在取锁之后做（目录里应留下 %s）", lockFileName)
		}
	})

	t.Run("remove", func(t *testing.T) {
		sc := scopeWithSymlink(t)
		// etag 用目录外文件内容的真实 etag：没有软链检查的话，Remove 会「成功」
		// （把软链本身删掉），这条断言就分得出有没有检查。
		if _, err := sc.Remove("link.md", ETag(outsideData), false); err == nil {
			t.Fatal("Remove：目标是软链时必须拒绝")
		} else if !strings.Contains(err.Error(), "软链") {
			t.Fatalf("Remove 的错误应说明是软链: %v", err)
		}
		if !lockExists(t, sc) {
			t.Fatalf("软链检查应在取锁之后做（目录里应留下 %s）", lockFileName)
		}
	})

	// 目录外的文件不能被改。
	data, err := os.ReadFile(outside)
	if err != nil || !strings.Contains(string(data), "外部内容") {
		t.Fatalf("目录外的文件不该被动过: %v %q", err, string(data))
	}
}

// 删除失败时仍返回已删掉的项：CLI 靠这个把已删项报出来，不能因为一个删不掉就吞掉。
func TestCleanLeftoversReturnsRemovedOnFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的目录权限位不阻止删除（权限模型不同）")
	}
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限位约束")
	}
	dir := t.TempDir()
	// 目录只读后清理一个残留会失败，但返回的 removed 要带上删掉的那一个。
	sc := &Scope{Dir: dir}
	if err := os.WriteFile(filepath.Join(dir, ".stele-tmp-good"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, skipped, err := sc.CleanLeftovers(false, true)
	if err != nil || len(removed) != 1 || len(skipped) != 0 {
		t.Fatalf("一次删除应成功: %v %v", removed, err)
	}
	// 只读目录里删不掉：错误是结构化的 *CleanFileError（带文件名，供 CLI 转义），
	// 且文件还在。
	if err := os.WriteFile(filepath.Join(dir, ".stele-tmp-locked"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	removed, _, err = sc.CleanLeftovers(false, true)
	if err == nil {
		t.Fatal("只读目录里删除应失败")
	}
	if len(removed) != 0 {
		t.Fatalf("一个都没删掉时 removed 应为空: %+v", removed)
	}
	if _, statErr := os.Stat(filepath.Join(dir, ".stele-tmp-locked")); statErr != nil {
		t.Fatalf("删除失败的文件应还在: %v", statErr)
	}
	if _, ok := err.(*CleanFileError); !ok {
		t.Fatalf("删除失败应返回 *CleanFileError（供 CLI 转义文件名），实际 %T: %v", err, err)
	}
	var ce *CleanFileError
	if !errors.As(err, &ce) {
		t.Fatal("errors.As 取不到 CleanFileError")
	}
	if ce.File != ".stele-tmp-locked" {
		t.Fatalf("错误里要带文件名: %+v", ce)
	}
}

// 孤儿 trash（目标已不存在）默认跳过，force 才删；普通 tmp 与有目标的 trash 正常删。
func TestCleanLeftoversSkipsOrphans(t *testing.T) {
	dir := t.TempDir()
	sc := &Scope{Dir: dir}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	keepBody := "---\ntitle: k\nwhen: w\n---\n\nx\n"
	write("keep.md", keepBody)
	// 内容与目标一致：可安全删（改名崩溃在「写新文件」与「删 trash」之间）。
	write(".stele-trash-keep.md", keepBody)
	// 内容与目标不同：可能是未合并的旧版本，默认也跳过。
	write(".stele-trash-diverged.md", "旧版本\n")
	write("diverged.md", keepBody)
	write(".stele-trash-gone.md", "唯一副本\n")
	write(".stele-tmp-1", "半截\n")

	removed, skipped, err := sc.CleanLeftovers(false, false)
	if err != nil {
		t.Fatalf("clean 失败: %v", err)
	}
	if len(skipped) != 2 {
		t.Fatalf("孤儿 + 内容不同的残留都应被跳过: %+v", skipped)
	}
	byName := map[string]Leftover{}
	for _, it := range skipped {
		byName[it.File] = it
	}
	if it := byName[".stele-trash-gone.md"]; !it.Orphan || it.Diverged {
		t.Fatalf("孤儿应标 Orphan: %+v", it)
	}
	if it := byName[".stele-trash-diverged.md"]; !it.Diverged || it.Orphan {
		t.Fatalf("内容不同的残留应标 Diverged: %+v", it)
	}
	if len(removed) != 2 {
		t.Fatalf("应删两个（内容相同的 trash + tmp）: %+v", removed)
	}
	if _, err := os.Stat(filepath.Join(dir, ".stele-trash-gone.md")); err != nil {
		t.Fatalf("孤儿残留不该被删: %v", err)
	}
	// --force 时删掉。
	removed, skipped, err = sc.CleanLeftovers(false, true)
	if err != nil {
		t.Fatalf("force clean 失败: %v", err)
	}
	if len(skipped) != 0 || len(removed) != 2 {
		t.Fatalf("force 应删掉两类残留: removed=%+v skipped=%+v", removed, skipped)
	}
}

// trashOriginal 的认名规则：pickTrashName 只会产生 .stele-trash-<file> 与 .<n> 两种；
// 这里把边界形态表驱动钉住（含代码不可达的 x.1.2 / 空 rest）。
func TestTrashOriginalNaming(t *testing.T) {
	cases := map[string]string{
		".stele-trash-important.md":   "important.md",
		".stele-trash-important.md.3": "important.md",
		".stele-trash-a.b":            "a.b",
		".stele-trash-x.1.2":          "x.1",
		".stele-trash-":               "",
		".stele-tmp-x":                ".stele-tmp-x", // 非 trash 前缀原样返回；调用方按 kind 过滤，不会走到这里
	}
	for in, want := range cases {
		if got := trashOriginal(in); got != want {
			t.Errorf("trashOriginal(%q) = %q, want %q", in, got, want)
		}
	}
}

// dry-run 新建：给出与真跑相同的文件名与 etag，但不建目录、不建锁、不落盘。
func TestAddDryRunPreviewsWithoutWriting(t *testing.T) {
	root := t.TempDir()
	sc := New(root, root).GlobalScope()
	res, err := sc.Add(AddRequest{Title: "预览", When: "触发", Body: "正文", DryRun: true})
	if err != nil {
		t.Fatalf("dry-run Add: %v", err)
	}
	if res.File != "预览.md" || len(res.ETag) != 12 || res.Renamed {
		t.Fatalf("预览结果不对: %+v", res)
	}
	if _, err := os.Stat(sc.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run 不该建目录: %v", err)
	}
	// 再真跑一次：文件名与 etag 必须与预览一致。
	real, err := sc.Add(AddRequest{Title: "预览", When: "触发", Body: "正文"})
	if err != nil {
		t.Fatal(err)
	}
	if real.File != res.File || real.ETag != res.ETag {
		t.Fatalf("预览 %+v 与真跑 %+v 不一致", res, real)
	}
}

// dry-run 新建必须跑同样的校验：撞名、密钥、空标题都照样失败，且不改磁盘。
func TestAddDryRunRunsSameValidation(t *testing.T) {
	sc := newTestScope(t)
	first, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sc.Add(AddRequest{Title: "发版审批", When: "触发", Body: "其它正文", DryRun: true}); !errors.Is(err, ErrTitleExists) {
		t.Fatalf("撞名应报 ErrTitleExists: %v", err)
	}
	if _, err := sc.Add(AddRequest{Title: "泄漏", When: "触发", Body: "token: ghp_0123456789abcdefghijklmnopqrstuvwx", DryRun: true}); !errors.Is(err, ErrSecret) {
		t.Fatalf("密钥应报 ErrSecret: %v", err)
	}
	if _, err := sc.Add(AddRequest{Body: "无标题", DryRun: true}); !errors.Is(err, ErrTitleRequired) {
		t.Fatalf("空标题应报 ErrTitleRequired: %v", err)
	}
	entries, err := sc.List()
	if err != nil || len(entries) != 1 || entries[0].File != first.File {
		t.Fatalf("dry-run 不该多出文件: %v %+v", err, entries)
	}
	lockPath := filepath.Join(sc.Dir, lockFileName)
	_ = os.Remove(lockPath) // 真跑 add 会留下锁文件；先清掉看 dry-run 会不会重建它
	if _, err := sc.Add(AddRequest{Title: "另一条", When: "触发", Body: "正文", DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run 不该建锁文件: %v", err)
	}
}

// dry-run 编辑：正文/标题/改名预览与真跑一致，且不改原文件、不建锁。
func TestEditDryRunPreviewsWithoutWriting(t *testing.T) {
	sc := newTestScope(t)
	added, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(sc.FilePath(added.File))
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(sc.Dir, lockFileName))

	// 只改正文
	editRes, err := sc.Edit(EditRequest{File: added.File, ETag: added.ETag, Body: "预览后的正文", SetBody: true, DryRun: true})
	if err != nil {
		t.Fatalf("dry-run Edit: %v", err)
	}
	if editRes.Renamed || editRes.File != added.File || editRes.ETag == added.ETag {
		t.Fatalf("正文预览结果不对: %+v", editRes)
	}
	after, err := os.ReadFile(sc.FilePath(added.File))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("dry-run 改动了原文件")
	}
	if _, err := os.Stat(filepath.Join(sc.Dir, lockFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run 不该建锁文件: %v", err)
	}

	// 改标题：预览改名，但不改目录
	renameRes, err := sc.Edit(EditRequest{File: added.File, ETag: added.ETag, Title: "新标题", SetTitle: true, DryRun: true})
	if err != nil {
		t.Fatalf("dry-run 改名: %v", err)
	}
	if !renameRes.Renamed || renameRes.File != "新标题.md" {
		t.Fatalf("改名预览不对: %+v", renameRes)
	}
	if _, err := os.Stat(sc.FilePath("新标题.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run 不该生成新文件: %v", err)
	}

	// 真跑改名后 etag 应与预览一致。
	real, err := sc.Edit(EditRequest{File: added.File, ETag: added.ETag, Title: "新标题", SetTitle: true})
	if err != nil {
		t.Fatal(err)
	}
	if real.File != renameRes.File || real.ETag != renameRes.ETag || !real.Renamed {
		t.Fatalf("预览 %+v 与真跑 %+v 不一致", renameRes, real)
	}
}

// dry-run 编辑同样拦截 etag 缺失/不匹配、缺失文件、密钥、非法标题与软链。
func TestEditDryRunRunsSameValidation(t *testing.T) {
	sc := newTestScope(t)
	added, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sc.Edit(EditRequest{File: added.File, Body: "x", SetBody: true, DryRun: true}); !errors.Is(err, ErrETagRequired) {
		t.Fatalf("缺 etag 应报 ErrETagRequired: %v", err)
	}
	if _, err := sc.Edit(EditRequest{File: added.File, ETag: "deadbeef0000", Body: "x", SetBody: true, DryRun: true}); !errors.Is(err, ErrETagMismatch) {
		t.Fatalf("etag 不匹配应报 ErrETagMismatch: %v", err)
	}
	if _, err := sc.Edit(EditRequest{File: "nope.md", ETag: "aaaaaaaaaaaa", Body: "x", SetBody: true, DryRun: true}); !errors.Is(err, ErrFileNotExists) {
		t.Fatalf("缺失文件应报 ErrFileNotExists: %v", err)
	}
	if _, err := sc.Edit(EditRequest{File: added.File, ETag: added.ETag, Body: "token: ghp_0123456789abcdefghijklmnopqrstuvwx", SetBody: true, DryRun: true}); !errors.Is(err, ErrSecret) {
		t.Fatalf("密钥应报 ErrSecret: %v", err)
	}
	if _, err := sc.Edit(EditRequest{File: added.File, ETag: added.ETag, Title: "NUL", SetTitle: true, DryRun: true}); !errors.Is(err, ErrInvalidTitle) {
		t.Fatalf("非法标题应报 ErrInvalidTitle: %v", err)
	}
}

// dry-run 删除：校验 etag 与软链，文件保持不变。
func TestRemoveDryRunPreviewsWithoutDeleting(t *testing.T) {
	sc := newTestScope(t)
	added, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(sc.Dir, lockFileName))
	res, err := sc.Remove(added.File, added.ETag, true)
	if err != nil {
		t.Fatalf("dry-run Remove: %v", err)
	}
	if res.File != added.File || res.ETag != added.ETag {
		t.Fatalf("删除预览结果不对: %+v", res)
	}
	if _, err := os.Stat(sc.FilePath(added.File)); err != nil {
		t.Fatalf("dry-run 不该删文件: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sc.Dir, lockFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run 不该建锁文件: %v", err)
	}
	if _, err := sc.Remove(added.File, "", true); !errors.Is(err, ErrETagRequired) {
		t.Fatalf("缺 etag 应报 ErrETagRequired: %v", err)
	}
	if _, err := sc.Remove(added.File, "deadbeef0000", true); !errors.Is(err, ErrETagMismatch) {
		t.Fatalf("etag 不匹配应报 ErrETagMismatch: %v", err)
	}
	if _, err := sc.Remove("nope.md", "aaaaaaaaaaaa", true); !errors.Is(err, ErrFileNotExists) {
		t.Fatalf("缺失文件应报 ErrFileNotExists: %v", err)
	}
}

// dry-run 在写不进去的路径上必须报错而不是「将写入」：目录/祖先不可写、锁文件不可读写。
func TestDryRunRejectsUnwritablePaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 权限模型不同")
	}
	if os.Geteuid() == 0 {
		t.Skip("root 不受权限位约束")
	}
	chmod := func(t *testing.T, dir string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	}

	t.Run("add：新建目录的父目录不可写", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		if err := os.Mkdir(home, 0o700); err != nil {
			t.Fatal(err)
		}
		chmod(t, home, 0o500)
		sc := New(home, root).GlobalScope()
		if _, err := sc.Add(AddRequest{Title: "预览", When: "w", Body: "b", DryRun: true}); err == nil {
			t.Fatal("父目录不可写时 dry-run Add 应失败，不能假报可写")
		}
	})

	t.Run("add：锁文件不可读写", func(t *testing.T) {
		sc := newTestScope(t)
		if err := sc.Ensure(); err != nil {
			t.Fatal(err)
		}
		// 自己是 owner 时 Ensure 会把目录收紧到 0700，真跑能写；这里验的是
		// 已有锁文件不可读写时（O_RDWR 打不开），dry-run 必须同样拒绝。
		lockPath := filepath.Join(sc.Dir, lockFileName)
		if err := os.WriteFile(lockPath, []byte{}, 0o400); err != nil {
			t.Fatal(err)
		}
		if _, err := sc.Add(AddRequest{Title: "预览", When: "w", Body: "b", DryRun: true}); err == nil {
			t.Fatal("已有锁不可读写时 dry-run Add 应失败")
		}
	})

	t.Run("edit/rm：缺锁且目录不可写", func(t *testing.T) {
		sc := newTestScope(t)
		added, err := sc.Add(sampleAdd())
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(sc.Dir, lockFileName))
		chmod(t, sc.Dir, 0o500)
		if _, err := sc.Edit(EditRequest{File: added.File, ETag: added.ETag, Body: "新", SetBody: true, DryRun: true}); err == nil {
			t.Fatal("目录不可写又缺锁文件时 dry-run Edit 应失败")
		}
		if _, err := sc.Remove(added.File, added.ETag, true); err == nil {
			t.Fatal("目录不可写又缺锁文件时 dry-run Remove 应失败")
		}
	})
}

// 自己的目录现在是 0500 时，真跑会先收紧到 0700 再写，dry-run 不能因此误报不可写；
// 但 dry-run 自己不能改目录权限，也不能建锁。
func TestDryRunMirrorsTightenDirBehavior(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("依赖 POSIX 权限位且非 root")
	}
	t.Run("add 在自有的 0500 目录", func(t *testing.T) {
		sc := newTestScope(t)
		if err := sc.Ensure(); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(sc.Dir, lockFileName))
		if err := os.Chmod(sc.Dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(sc.Dir, 0o700) })
		res, err := sc.Add(AddRequest{Title: "预览", When: "w", Body: "b", DryRun: true})
		if err != nil {
			t.Fatalf("自有 0500 目录 dry-run Add 应成功（真跑会收紧权限）: %v", err)
		}
		fi, err := os.Stat(sc.Dir)
		if err != nil || fi.Mode().Perm() != 0o500 {
			t.Fatalf("dry-run 不该改目录权限: %v %v", err, fi.Mode().Perm())
		}
		if _, err := os.Stat(filepath.Join(sc.Dir, lockFileName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("dry-run 不该建锁文件: %v", err)
		}
		// 真跑应产出与预览一致的 etag（并顺手把目录收紧到 0700）。
		real, err := sc.Add(AddRequest{Title: "预览", When: "w", Body: "b"})
		if err != nil {
			t.Fatal(err)
		}
		if real.ETag != res.ETag {
			t.Fatalf("预览 etag %s 与真跑 %s 不一致", res.ETag, real.ETag)
		}
	})

	t.Run("edit/rm 在自有的 0500 目录且有可写锁", func(t *testing.T) {
		sc := newTestScope(t)
		added, err := sc.Add(sampleAdd())
		if err != nil {
			t.Fatal(err)
		}
		// 真跑 Add 已建出 0600 锁文件；把目录改成 0500 后 edit/rm 取锁仍可打开。
		if err := os.Chmod(sc.Dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(sc.Dir, 0o700) })
		if _, err := sc.Edit(EditRequest{File: added.File, ETag: added.ETag, Body: "新", SetBody: true, DryRun: true}); err != nil {
			t.Fatalf("dry-run Edit 应成功: %v", err)
		}
		if _, err := sc.Remove(added.File, added.ETag, true); err != nil {
			t.Fatalf("dry-run Remove 应成功: %v", err)
		}
		if fi, err := os.Stat(sc.Dir); err != nil || fi.Mode().Perm() != 0o500 {
			t.Fatalf("dry-run 不该改目录权限: %v %v", err, fi.Mode().Perm())
		}
		if _, err := os.Stat(sc.FilePath(added.File)); err != nil {
			t.Fatalf("dry-run 不该动文件: %v", err)
		}
	})
}

// dry-run 同样按真实顺序拒绝软链目标，且拒绝时不创建锁文件。
func TestDryRunRejectsSymlinkWithoutCreatingLock(t *testing.T) {
	sc := newTestScope(t)
	if err := sc.Ensure(); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("---\ntitle: 外部\nwhen: x\n---\n\n外部内容\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(sc.Dir, "link.md")); err != nil {
		t.Skipf("当前环境不支持软链: %v", err)
	}
	if _, err := sc.Edit(EditRequest{File: "link.md", ETag: "x", Body: "y", SetBody: true, DryRun: true}); err == nil || !strings.Contains(err.Error(), "软链") {
		t.Fatalf("dry-run Edit 应拒绝软链: %v", err)
	}
	if _, err := sc.Remove("link.md", ETag([]byte("---\ntitle: 外部\nwhen: x\n---\n\n外部内容\n")), true); err == nil || !strings.Contains(err.Error(), "软链") {
		t.Fatalf("dry-run Remove 应拒绝软链: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sc.Dir, lockFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run 拒绝软链时不该建锁文件: %v", err)
	}
}

// dry-run 与真跑都拒绝软链锁文件；dry-run 不碰目录外目标。
func TestDryRunRejectsSymlinkLock(t *testing.T) {
	sc := newTestScope(t)
	added, err := sc.Add(sampleAdd())
	if err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(sc.Dir, lockFileName)
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, lockPath); err != nil {
		t.Skipf("当前环境不支持软链: %v", err)
	}
	if _, err := sc.Add(AddRequest{Title: "预览", When: "w", Body: "b", DryRun: true}); err == nil {
		t.Fatal("锁文件是软链时 dry-run Add 应失败")
	}
	if _, err := sc.Edit(EditRequest{File: added.File, ETag: added.ETag, Body: "新", SetBody: true, DryRun: true}); err == nil {
		t.Fatal("锁文件是软链时 dry-run Edit 应失败")
	}
	if _, err := sc.Remove(added.File, added.ETag, true); err == nil {
		t.Fatal("锁文件是软链时 dry-run Remove 应失败")
	}
	if _, err := sc.Add(AddRequest{Title: "真跑", When: "w", Body: "b"}); err == nil {
		t.Fatal("锁文件是软链时真跑 Add 也应失败")
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "keep" {
		t.Fatalf("目录外文件被动了: %v %q", err, data)
	}
}
