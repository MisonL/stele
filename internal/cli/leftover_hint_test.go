package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// addThenCrash 用 CLI 建一条记忆，再手工把它的文件移成改名残留，模拟崩溃落在
// 「移走旧文件 → 写新文件」之间（scope 传 "global" 或 "project"）。
func addThenCrash(t *testing.T, home, scope, title string) string {
	t.Helper()
	code, _, errOut := runCLI(t, "", "add", "--scope", scope, "--title", title, "--when", "涉及"+title+"时", "正文")
	if code != 0 {
		t.Fatalf("add 失败: %d %s", code, errOut)
	}
	dir := scopeDirOf(t, home, scope)
	trash := filepath.Join(dir, ".stele-trash-"+title+".md")
	if err := os.Rename(filepath.Join(dir, title+".md"), trash); err != nil {
		t.Fatal(err)
	}
	return trash
}

// scopeDirOf 取某个作用域的真实目录（project 的目录名含 repo-id，不能手拼）。
func scopeDirOf(t *testing.T, home, scope string) string {
	t.Helper()
	if scope == "global" {
		return filepath.Join(home, "global")
	}
	code, out, errOut := runCLI(t, "", "ls", "--scope", "project", "--json")
	if code != 0 {
		t.Fatalf("ls 失败: %d %s", code, errOut)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(out), &items); err != nil || len(items) == 0 {
		t.Fatalf("拿不到 project 目录: %v %s", err, out)
	}
	dir, _ := items[0]["dir"].(string)
	if dir == "" {
		t.Fatalf("ls --json 里没有 dir 字段: %s", out)
	}
	return dir
}

// captureStdout 截住绕过 ctx.out 的直接 stdout 写入：--json 的「stdout 只有 JSON」
// 要靠它才守得住（ctx 的 buffer 拦不住 fmt.Print）。
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	fn()
	_ = w.Close()
	os.Stdout = old
	data, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// cat 找不到时点名孤儿残留：否则用户只看到「不存在」，以为这条从来没写过。
func TestCatMissingMentionsOrphanTrash(t *testing.T) {
	home, _ := setup(t)
	addThenCrash(t, home, "global", "笔记")

	code, _, errOut := runCLI(t, "", "cat", "笔记", "--scope", "global")
	if code != 1 {
		t.Fatalf("缺失仍是运行时失败（1），提示不改退出码: %d %s", code, errOut)
	}
	if !strings.Contains(errOut, "记忆不存在：笔记") {
		t.Fatalf("该有的缺失提示丢了: %s", errOut)
	}
	if !strings.Contains(errOut, "global/.stele-trash-笔记.md") || !strings.Contains(errOut, "孤儿改名残留") {
		t.Fatalf("该指出残留在哪: %s", errOut)
	}
	// 数据安全：这条消息只能指「doctor / mv」，出现 --force 就是教用户删掉唯一副本。
	if !strings.Contains(errOut, "stele doctor") || !strings.Contains(errOut, "mv 回原文件名") {
		t.Fatalf("提示该给出安全动作（doctor / mv）: %s", errOut)
	}
	if strings.Contains(errOut, "--force") || strings.Contains(errOut, "clean") {
		t.Fatalf("提示里不该出现 clean/--force 这类删除动作: %s", errOut)
	}
}

// 没有残留时别硬凑提示。
func TestCatMissingWithoutTrashHasNoHint(t *testing.T) {
	home, _ := setup(t)
	trash := addThenCrash(t, home, "global", "笔记")
	if err := os.Remove(trash); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := runCLI(t, "", "cat", "笔记", "--scope", "global")
	if code != 1 {
		t.Fatalf("应返回 1: %d %s", code, errOut)
	}
	if strings.Contains(errOut, "改名残留") {
		t.Fatalf("没有残留时不该出现提示: %s", errOut)
	}
}

// 目标还在的残留（diverged/安全废纸）不能被称为「唯一的一份内容」：那条记忆明明读得到。
func TestCatNonOrphanTrashHasNoHint(t *testing.T) {
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "---\ntitle: 笔记\nwhen: 涉及笔记时\n---\n\n旧内容\n"
	if err := os.WriteFile(filepath.Join(gdir, "笔记.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, ".stele-trash-笔记.md"), []byte("---\ntitle: 笔记\nwhen: 涉及笔记时\n---\n\n更早内容\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 记忆在 global，问的是 project：project 里没有这条，global 的残留也不是孤儿。
	code, _, errOut := runCLI(t, "", "cat", "project/笔记")
	if code != 1 {
		t.Fatalf("project 里没有该记忆，应返回 1: %d %s", code, errOut)
	}
	if strings.Contains(errOut, "改名残留") {
		t.Fatalf("目标还在的残留不该被当成唯一副本: %s", errOut)
	}
	// 目标存在但不是普通文件（目录）时走的是读错误而不是「不存在」分支：
	// 既不该带出残留提示，也不该被说成孤儿。
	code, _, errOut = runCLI(t, "", "add", "--scope", "project", "--title", "占位", "--when", "占位时", "占位")
	if code != 0 {
		t.Fatalf("add 占位失败: %d %s", code, errOut)
	}
	mdir := scopeDirOf(t, home, "project")
	if err := os.Remove(filepath.Join(mdir, "占位.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(mdir, "形状.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mdir, ".stele-trash-形状.md"), []byte("旧内容\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runCLI(t, "", "cat", "形状", "--scope", "project")
	if code != 1 {
		t.Fatalf("不是普通文件应返回 1: %d %s", code, errOut)
	}
	if strings.Contains(errOut, "孤儿改名残留") {
		t.Fatalf("目标还在（只是形态不对）不该被说成孤儿: %s", errOut)
	}
	// 而 global 那条照旧读得到。
	if code, _, errOut := runCLI(t, "", "cat", "global/笔记"); code != 0 {
		t.Fatalf("global 的该记忆应能读到: %d %s", code, errOut)
	}
}

// --json 的口径：stdout 只有 JSON（含「没有任何直接 stdout 写入」），提示走 stderr，退出码照旧。
func TestCatJSONKeepsHintOnStderr(t *testing.T) {
	home, _ := setup(t)
	addThenCrash(t, home, "global", "笔记")

	var code int
	var out, errOut string
	stray := captureStdout(t, func() {
		code, out, errOut = runCLI(t, "", "cat", "笔记", "--scope", "global", "--json")
	})
	if code != 1 {
		t.Fatalf("--json 有缺失也该是 1: %d %s", code, errOut)
	}
	if strings.TrimSpace(stray) != "" {
		t.Fatalf("有东西绕过 ctx.out 直接写 stdout: %q", stray)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("stdout 该是纯 JSON: %v\n%q", err, out)
	}
	if len(items) != 0 || !strings.HasPrefix(strings.TrimSpace(out), "[") {
		t.Fatalf("空结果该是 []: %q", out)
	}
	if !strings.Contains(errOut, "孤儿改名残留") {
		t.Fatalf("提示该在 stderr: %s", errOut)
	}
}

// 写路径（edit/rm）的「不存在」走同一份提示。
func TestEditMissingMentionsOrphanTrash(t *testing.T) {
	home, _ := setup(t)
	addThenCrash(t, home, "global", "笔记")

	code, _, errOut := runCLI(t, "", "edit", "笔记", "--scope", "global", "--etag", "aaaaaaaaaaaa", "新内容")
	if code != 1 {
		t.Fatalf("应返回 1: %d %s", code, errOut)
	}
	if !strings.Contains(errOut, "孤儿改名残留") || !strings.Contains(errOut, "global/.stele-trash-笔记.md") {
		t.Fatalf("edit 的缺失提示也该带残留线索: %s", errOut)
	}
}

func TestRmMissingMentionsOrphanTrash(t *testing.T) {
	home, _ := setup(t)
	addThenCrash(t, home, "global", "笔记")

	code, _, errOut := runCLI(t, "", "rm", "笔记", "--scope", "global", "--etag", "aaaaaaaaaaaa")
	if code != 1 {
		t.Fatalf("应返回 1: %d %s", code, errOut)
	}
	if !strings.Contains(errOut, "孤儿改名残留") {
		t.Fatalf("rm 的缺失提示也该带残留线索: %s", errOut)
	}
}

// 带作用域前缀的 id 是最常见的写法（etag 不匹配时我们就指引用户敲 global/<id>）。
func TestCatScopedIDMentionsOrphanTrash(t *testing.T) {
	home, _ := setup(t)
	addThenCrash(t, home, "global", "笔记")

	for _, arg := range []string{"global/笔记", "global/笔记.md"} {
		code, _, errOut := runCLI(t, "", "cat", arg)
		if code != 1 {
			t.Fatalf("%s 应返回 1: %d %s", arg, code, errOut)
		}
		if !strings.Contains(errOut, "global/.stele-trash-笔记.md") {
			t.Fatalf("%s 该点名残留: %s", arg, errOut)
		}
	}
}

// 两个作用域都有孤儿残留时都要点到（别只报一个就闭嘴）。
func TestCatHintNamesBothScopes(t *testing.T) {
	home, _ := setupRepo(t)
	addThenCrash(t, home, "global", "重复")
	addThenCrash(t, home, "project", "重复")

	code, _, errOut := runCLI(t, "", "cat", "重复")
	if code != 1 {
		t.Fatalf("应返回 1: %d %s", code, errOut)
	}
	for _, want := range []string{"global/.stele-trash-重复.md", "project/.stele-trash-重复.md"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("两个作用域的残留都该点名，缺 %s: %s", want, errOut)
		}
	}
}

// 同一作用域多份残留：点第一份 + 计数，别把数量吞掉。
func TestCatHintCountsHiddenResidue(t *testing.T) {
	home, _ := setup(t)
	trash := addThenCrash(t, home, "global", "笔记")
	body, err := os.ReadFile(trash)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{".1", ".2"} {
		if err := os.WriteFile(trash+n, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	_, _, errOut := runCLI(t, "", "cat", "笔记", "--scope", "global")
	if !strings.Contains(errOut, "（等 3 份）") || !strings.Contains(errOut, "另有 2 份同名残留") {
		t.Fatalf("数量要说清（列出 1 份 + 另有 N 份）: %s", errOut)
	}
	if !strings.Contains(errOut, "stele doctor") {
		t.Fatalf("要看全部就指向 doctor: %s", errOut)
	}
}

// 残留文件名里的控制字符必须照旧转义：错误信息本身不能成为终端注入的入口。
func TestCatHintEscapesControlCharsInTrashName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不允许文件名含控制字符：这类残留建不出来")
	}
	home, _ := setup(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	weird := "坏\x01名.md"
	if err := os.WriteFile(filepath.Join(gdir, ".stele-trash-"+weird), []byte("内容\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := runCLI(t, "", "cat", "坏\x01名", "--scope", "global")
	if code != 1 {
		t.Fatalf("应返回 1: %d %s", code, errOut)
	}
	if !strings.Contains(errOut, "坏\\x01名") {
		t.Fatalf("残留名里的控制字符要转义: %q", errOut)
	}
	if bytes.ContainsRune([]byte(errOut), '\x01') {
		t.Fatalf("原始控制字符不能进终端: %q", errOut)
	}
}
