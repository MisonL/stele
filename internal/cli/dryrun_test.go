package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"stele/internal/store"
)

func decodeObject(t *testing.T, raw string) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("JSON 对象解析失败: %v\n%s", err, raw)
	}
	return payload
}

// add/edit/rm 的 --dry-run：文本与 JSON 都报告将发生什么，但不建目录、不建锁、不改文件。
func TestWriteDryRunPreviewsWithoutTouchingDisk(t *testing.T) {
	home, _ := setupRepo(t)

	// 全新 home：add --dry-run 不能在 home 下建任何东西（包括目录与锁）。
	code, out, errOut := runCLI(t, "", "add", "--title", "预演", "--when", "触发", "--dry-run", "--json", "正文")
	if code != 0 {
		t.Fatalf("add --dry-run --json 失败: %d %s", code, errOut)
	}
	m := decodeObject(t, out)
	if m["action"] != "add" || m["dry_run"] != true || m["file"] != "预演.md" || len(m["etag"].(string)) != 12 {
		t.Fatalf("add dry-run JSON 不对: %v", m)
	}
	if m["renamed"] != nil || m["deleted"] != nil {
		t.Fatalf("add JSON 不应带 renamed/deleted: %v", m)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("add --dry-run 不该在 home 下落盘: %v %v", err, entries)
	}

	// 文本形态也走同一路径，且不能出现「已写入」。
	code, out, errOut = runCLI(t, "", "add", "--title", "预演", "--when", "触发", "--dry-run", "正文")
	if code != 0 {
		t.Fatalf("add --dry-run 失败: %d %s", code, errOut)
	}
	if !strings.Contains(out, "将写入") || !strings.Contains(out, "dry-run，未写入") || strings.Contains(out, "已写入") {
		t.Fatalf("add --dry-run 文本不对:\n%s", out)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("add --dry-run 不该在 home 下落盘: %v %v", err, entries)
	}

	// 真跑应与预览给出相同的文件名与 etag，并在 JSON 里带 dry_run:false。
	previewETag := m["etag"].(string)
	code, out, errOut = runCLI(t, "", "add", "--title", "预演", "--when", "触发", "--json", "正文")
	if code != 0 {
		t.Fatalf("真跑 add 失败: %d %s", code, errOut)
	}
	real := decodeObject(t, out)
	if real["dry_run"] != false || real["file"] != m["file"] || real["etag"] != previewETag {
		t.Fatalf("真跑结果 %v 与预览 %v 不一致", real, m)
	}
	etag := real["etag"].(string)
	target := filepath.Join(home, "projects")
	_ = target
	files, _ := filepath.Glob(filepath.Join(home, "projects", "*", "预演.md"))
	if len(files) != 1 {
		t.Fatalf("真跑后应恰好有一个项目记忆文件: %v", files)
	}
	realPath := files[0]

	// edit --dry-run（改正文）：JSON 报告新 etag，但磁盘内容不变。
	before, err := os.ReadFile(realPath)
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI(t, "", "edit", "预演", "--scope", "project", "--etag", etag, "--dry-run", "--json", "新正文")
	if code != 0 {
		t.Fatalf("edit --dry-run --json 失败: %d %s", code, errOut)
	}
	editPreview := decodeObject(t, out)
	if editPreview["action"] != "edit" || editPreview["dry_run"] != true || editPreview["etag"] == etag {
		t.Fatalf("edit dry-run JSON 不对: %v", editPreview)
	}
	if after, err := os.ReadFile(realPath); err != nil || string(after) != string(before) {
		t.Fatalf("edit --dry-run 改动了文件: %v %q", err, after)
	}

	// 改标题的 dry-run：报告新文件名与 renamed:true，旧文件仍在、不产生 trash。
	code, out, errOut = runCLI(t, "", "edit", "预演", "--scope", "project", "--etag", etag, "--title", "新标题", "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("edit 改名 --dry-run 失败: %d %s", code, errOut)
	}
	renamePreview := decodeObject(t, out)
	if renamePreview["renamed"] != true || renamePreview["file"] != "新标题.md" || renamePreview["dry_run"] != true {
		t.Fatalf("改名预览不对: %v", renamePreview)
	}
	if _, err := os.Stat(realPath); err != nil {
		t.Fatalf("dry-run 改名不该删旧文件: %v", err)
	}
	if newPath := filepath.Join(filepath.Dir(realPath), "新标题.md"); !os.IsNotExist(statErr(newPath)) {
		t.Fatalf("dry-run 改名不该写新文件: %v", statErr(newPath))
	}
	trash, _ := filepath.Glob(filepath.Join(filepath.Dir(realPath), ".stele-trash-*"))
	if len(trash) != 0 {
		t.Fatalf("dry-run 不该留下改名中间态: %v", trash)
	}

	// 真跑改名应与预览一致，得到同一新 etag。
	code, out, errOut = runCLI(t, "", "edit", "预演", "--scope", "project", "--etag", etag, "--title", "新标题", "--json")
	if code != 0 {
		t.Fatalf("真跑改名失败: %d %s", code, errOut)
	}
	realRename := decodeObject(t, out)
	if realRename["file"] != renamePreview["file"] || realRename["etag"] != renamePreview["etag"] {
		t.Fatalf("真跑改名 %v 与预览 %v 不一致", realRename, renamePreview)
	}
	etag2 := realRename["etag"].(string)

	// rm --dry-run：文本与 JSON 都不删文件。
	code, out, errOut = runCLI(t, "", "rm", "新标题", "--scope", "project", "--etag", etag2, "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("rm --dry-run --json 失败: %d %s", code, errOut)
	}
	rmPreview := decodeObject(t, out)
	if rmPreview["action"] != "rm" || rmPreview["dry_run"] != true || rmPreview["deleted"] != true || rmPreview["etag"] != etag2 {
		t.Fatalf("rm dry-run JSON 不对: %v", rmPreview)
	}
	code, out, errOut = runCLI(t, "", "rm", "新标题", "--scope", "project", "--etag", etag2, "--dry-run")
	if code != 0 {
		t.Fatalf("rm --dry-run 失败: %d %s", code, errOut)
	}
	if !strings.Contains(out, "将删除") || !strings.Contains(out, "dry-run，未删除") || strings.Contains(out, "已删除") {
		t.Fatalf("rm --dry-run 文本不对:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(realPath), "新标题.md")); err != nil {
		t.Fatalf("dry-run 删除不该动文件: %v", err)
	}
}

func statErr(path string) error {
	_, err := os.Stat(path)
	return err
}

// dry-run 与真跑同退出码：校验/权限失败 1，用法错误 2；失败时不落盘、不建目录。
func TestWriteDryRunKeepsExitCodesAndCreatesNothing(t *testing.T) {
	home, _ := setupRepo(t)

	// 用法错误（没有 --when）仍是 2。
	if code, _, _ := runCLI(t, "", "add", "--title", "x", "--dry-run", "正文"); code != 2 {
		t.Fatalf("缺 --when 应 exit 2，实际 %d", code)
	}
	// 台空 home 上 edit/rm 的 dry-run：不存在 exit 1，且不建 global 目录。
	if code, _, _ := runCLI(t, "", "rm", "nope", "--scope", "global", "--etag", "aaaaaaaaaaaa", "--dry-run"); code != 1 {
		t.Fatalf("缺失记忆 rm --dry-run 应 exit 1，实际 %d", code)
	}
	if _, err := os.Stat(filepath.Join(home, "global")); !os.IsNotExist(err) {
		t.Fatalf("失败路径的 dry-run 不该建目录: %v", err)
	}

	// 密钥被拦仍是 1，且不写文件。
	code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "泄漏", "--when", "触发", "--dry-run", "--json", "token: ghp_0123456789abcdefghijklmnopqrstuvwx")
	if code != 1 || !strings.Contains(errOut, "检测到密钥") {
		t.Fatalf("密钥应 exit 1 并说明原因，实际 %d: %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(home, "global")); !os.IsNotExist(err) {
		t.Fatalf("被密钥拦下的 dry-run 不该建目录: %v", err)
	}

	// 真跑一条，后面验证撞名 / etag 不匹配的 dry-run 退出码与零改动。
	code, out, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "条目", "--when", "触发", "--json", "正文")
	if code != 0 {
		t.Fatalf("真跑 add 失败: %d %s", code, errOut)
	}
	added := decodeObject(t, out)
	etag := added["etag"].(string)
	gfile := filepath.Join(home, "global", "条目.md")
	before, err := os.ReadFile(gfile)
	if err != nil {
		t.Fatal(err)
	}

	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "条目", "--when", "触发", "--dry-run", "另一正文"); code != 1 || !strings.Contains(errOut, "已存在同名记忆") {
		t.Fatalf("撞名 dry-run 应 exit 1，实际 %d: %s", code, errOut)
	}
	if code, _, _ := runCLI(t, "", "edit", "条目", "--scope", "global", "--dry-run", "--json", "新正文"); code != 2 {
		t.Fatalf("edit --dry-run 缺 etag 应 exit 2，实际 %d", code)
	}
	if code, _, errOut := runCLI(t, "", "rm", "条目", "--scope", "global", "--etag", "deadbeef0000", "--dry-run"); code != 1 || !strings.Contains(errOut, "etag 不匹配") {
		t.Fatalf("rm --dry-run etag 不匹配应 exit 1，实际 %d: %s", code, errOut)
	}
	if after, err := os.ReadFile(gfile); err != nil || string(after) != string(before) {
		t.Fatalf("失败路径的 dry-run 不该改文件: %v %q", err, after)
	}
	if etag == "" {
		t.Fatal("etag 不该为空")
	}
}

// 未写权限的路径上 dry-run 必须报错（exit 1），不能假报「将写入/将删除」。
func TestWriteDryRunRejectsUnwritablePaths(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("依赖 POSIX 权限位且非 root")
	}
	home, _ := setupRepo(t)

	// 1) fresh global 的上级目录不可写：add --dry-run 必须失败且不建目录。
	if err := os.Chmod(home, 0o500); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "预演", "--when", "触发", "--dry-run", "正文")
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if code != 1 || (!strings.Contains(errOut, "不可写") && !strings.Contains(errOut, "建不出来")) {
		t.Fatalf("上级目录不可写时 add --dry-run 应 exit 1，实际 %d: %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(home, "global")); !os.IsNotExist(err) {
		t.Fatalf("失败后不该留下 global 目录: %v", err)
	}

	// 2) 已有目录但缺锁且目录不可写：rm --dry-run 应失败，不建锁、不删文件。
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	content := []byte("---\ntitle: 条目\nwhen: 触发\n---\n\n正文\n")
	if err := os.WriteFile(filepath.Join(gdir, "条目.md"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(gdir, 0o500); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runCLI(t, "", "rm", "条目", "--scope", "global", "--etag", store.ETag(content), "--dry-run")
	if err := os.Chmod(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if code != 1 || (!strings.Contains(errOut, "不可写") && !strings.Contains(errOut, "锁")) {
		t.Fatalf("目录不可写且缺锁时 rm --dry-run 应 exit 1，实际 %d: %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(gdir, "条目.md")); err != nil {
		t.Fatalf("失败后文件应还在: %v", err)
	}
	if _, err := os.Stat(filepath.Join(gdir, ".stele.lock")); !os.IsNotExist(err) {
		t.Fatalf("dry-run 失败时不该建锁文件: %v", err)
	}
}
