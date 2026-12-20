package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// 标题带首尾单引号时：写进文件、读出来、edit 写回都不能把引号吞掉。
func TestSingleQuotedTitleSurvivesEdit(t *testing.T) {
	home, _ := setupRepo(t)
	code, out, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "'abc'", "--when", "触发", "第一版")
	if code != 0 {
		t.Fatalf("add 失败: %d %s", code, errOut)
	}
	gdir := filepath.Join(home, "global")
	raw, err := os.ReadFile(filepath.Join(gdir, "abc.md"))
	if err != nil {
		t.Fatalf("应写出 abc.md: %v\n%s", err, out)
	}
	if !strings.Contains(string(raw), `title: "'abc'"`) {
		t.Fatalf("标题应写成双引号包住的单引号值:\n%s", raw)
	}
	_, catOut, errOut := runCLI(t, "", "cat", "abc", "--scope", "global", "--json")
	if errOut != "" {
		t.Fatalf("cat 报错: %s", errOut)
	}
	var items []struct {
		ETag  string `json:"etag"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(catOut), &items); err != nil || len(items) != 1 {
		t.Fatalf("cat --json 不是合法 JSON: %v\n%s", err, catOut)
	}
	item := items[0]
	if item.Title != "'abc'" {
		t.Fatalf("标题应是 'abc'（带引号），实际 %q", item.Title)
	}
	etag := item.ETag
	code, _, errOut = runCLI(t, "", "edit", "abc", "--scope", "global", "--etag", etag, "第二版")
	if code != 0 {
		t.Fatalf("edit 失败: %d %s", code, errOut)
	}
	raw, _ = os.ReadFile(filepath.Join(gdir, "abc.md"))
	if !strings.Contains(string(raw), `title: "'abc'"`) {
		t.Fatalf("edit 写回后标题不该被改写:\n%s", raw)
	}
	_, catOut, _ = runCLI(t, "", "cat", "abc", "--scope", "global", "--json")
	var after []struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(catOut), &after); err != nil || len(after) != 1 {
		t.Fatalf("cat --json 不是合法 JSON: %v", err)
	}
	if after[0].Title != "'abc'" {
		t.Fatalf("edit 后标题应是 'abc'，实际 %q", after[0].Title)
	}
}

// 已存在的作用域目录权限过宽时：写入会收紧到 0700，doctor 报 dir_perm（提示级）。
func TestDirPermTightenedOnWriteAndReportedByDoctor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 权限位不是 POSIX 模式")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(gdir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 只读体检：报 dir_perm（提示级），exit 0。
	code, out, errOut := runCLI(t, "", "doctor", "--scope", "global", "--json")
	if code != 0 {
		t.Fatalf("dir_perm 是提示级，doctor 不该失败: %d %s", code, errOut)
	}
	var payload struct {
		Issues []struct {
			Kind string `json:"kind"`
		} `json:"issues"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("doctor --json 不是合法 JSON: %v\n%s", err, out)
	}
	found := false
	for _, it := range payload.Issues {
		if it.Kind == "dir_perm" {
			found = true
		}
	}
	if !found {
		t.Fatalf("doctor 应报 dir_perm:\n%s", out)
	}
	// 写一次：目录权限被收紧到 0700。
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "权限", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("add 失败: %s", errOut)
	}
	fi, err := os.Stat(gdir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("写入后目录权限应收紧到 0700，实际 %04o", fi.Mode().Perm())
	}
}

// 非 UTF-8 的标题/正文/--when 在入口就拒掉（exit 2），不落盘。
func TestRejectsInvalidUTF8Input(t *testing.T) {
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	bad := "t\xffz"
	cases := []struct {
		name string
		args []string
	}{
		{"title", []string{"add", "--scope", "global", "--title", bad, "--when", "触发", "正文"}},
		{"when", []string{"add", "--scope", "global", "--title", "标题", "--when", bad, "正文"}},
		{"body", []string{"add", "--scope", "global", "--title", "标题", "--when", "触发", "正文\xff"}},
	}
	for _, tc := range cases {
		code, _, errOut := runCLI(t, "", tc.args...)
		if code != 2 {
			t.Fatalf("%s 含无效字节应 exit 2，实际 %d：%s", tc.name, code, errOut)
		}
		if !strings.Contains(errOut, "UTF-8") {
			t.Fatalf("%s 的报错应说清是 UTF-8: %s", tc.name, errOut)
		}
	}
	if entries, err := os.ReadDir(gdir); err == nil && len(entries) != 0 {
		t.Fatalf("非法输入不该落盘，却有: %v", entries)
	}
	// edit 的正文同样拒。
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "好的", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("add 失败: %s", errOut)
	}
	code, out, _ := runCLI(t, "", "cat", "好的", "--scope", "global", "--json")
	if code != 0 {
		t.Fatalf("cat 失败: %d", code)
	}
	var items2 []struct {
		ETag string `json:"etag"`
	}
	if err := json.Unmarshal([]byte(out), &items2); err != nil || len(items2) != 1 {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI(t, "", "edit", "好的", "--scope", "global", "--etag", items2[0].ETag, "正文\xff"); code != 2 {
		t.Fatalf("edit 正文含无效字节应 exit 2，实际 %d：%s", code, errOut)
	}
}

// add --when "" 不再静默通过（绕过「--when 或 --no-when」的显式决定）。
func TestAddRejectsEmptyWhen(t *testing.T) {
	setupRepo(t)
	code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "空的", "--when", "", "正文")
	if code != 2 {
		t.Fatalf("空 --when 应 exit 2，实际 %d：%s", code, errOut)
	}
	if !strings.Contains(errOut, "--no-when") {
		t.Fatalf("报错应提示可以用 --no-when: %s", errOut)
	}
	// 显式 --no-when 仍然可以。
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "没有when", "--no-when", "正文"); code != 0 {
		t.Fatalf("--no-when 应可写: %d %s", code, errOut)
	}
}

// edit 的 --title / --when / --stdin 正文同样拒绝非 UTF-8（与 add 同口径）。
func TestEditRejectsInvalidUTF8Input(t *testing.T) {
	home, _ := setupRepo(t)
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "好的", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("add 失败: %s", errOut)
	}
	gdir := filepath.Join(home, "global")
	before, err := os.ReadFile(filepath.Join(gdir, "好的.md"))
	if err != nil {
		t.Fatal(err)
	}
	etag := ""
	_, out, _ := runCLI(t, "", "cat", "好的", "--scope", "global")
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "etag: ") {
			etag = strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "etag: "), " ", 2)[0])
		}
	}
	bad := "t\xffz"
	cases := []struct {
		name string
		args []string
	}{
		{"title", []string{"edit", "好的", "--scope", "global", "--etag", etag, "--title", bad}},
		{"when", []string{"edit", "好的", "--scope", "global", "--etag", etag, "--when", bad}},
		{"body", []string{"edit", "好的", "--scope", "global", "--etag", etag, "正文\xff"}},
	}
	for _, tc := range cases {
		code, _, errOut := runCLI(t, "", tc.args...)
		if code != 2 {
			t.Fatalf("edit %s 含无效字节应 exit 2，实际 %d：%s", tc.name, code, errOut)
		}
		if !strings.Contains(errOut, "UTF-8") {
			t.Fatalf("edit %s 的报错应说清是 UTF-8: %s", tc.name, errOut)
		}
	}
	// --stdin 也要拒。
	code, _, errOut := runCLI(t, "正文\xff", "edit", "好的", "--scope", "global", "--etag", etag, "--stdin")
	if code != 2 || !strings.Contains(errOut, "UTF-8") {
		t.Fatalf("edit --stdin 含无效字节应 exit 2 并报 UTF-8，实际 %d：%s", code, errOut)
	}
	after, _ := os.ReadFile(filepath.Join(gdir, "好的.md"))
	if string(after) != string(before) {
		t.Fatalf("非法输入不该改动文件:\n%s", after)
	}
}

// edit / rm / sync 这些写路径也要收紧已存在目录的权限（不只 add）。
func TestEditAndRemoveTightenDirMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 权限位不是 POSIX 模式")
	}
	home, _ := setupRepo(t)
	gdir := filepath.Join(home, "global")
	if err := os.MkdirAll(gdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(gdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "权限", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("add 失败: %s", errOut)
	}
	// add 已收紧到 0700；手动放宽，再分别用 edit / rm 验证各自会收紧。
	for _, step := range []string{"edit", "rm"} {
		if err := os.Chmod(gdir, 0o755); err != nil {
			t.Fatal(err)
		}
		_, out, _ := runCLI(t, "", "cat", "权限", "--scope", "global")
		etag := ""
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "etag: ") {
				etag = strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "etag: "), " ", 2)[0])
			}
		}
		var code int
		var errOut string
		if step == "edit" {
			code, _, errOut = runCLI(t, "", "edit", "权限", "--scope", "global", "--etag", etag, "新正文")
		} else {
			code, _, errOut = runCLI(t, "", "rm", "权限", "--scope", "global", "--etag", etag)
		}
		if code != 0 {
			t.Fatalf("%s 失败: %d %s", step, code, errOut)
		}
		fi, err := os.Stat(gdir)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s 后目录权限应收紧到 0700，实际 %04o", step, fi.Mode().Perm())
		}
	}
}

// 作用域目录本身是软链时：写入收紧的是软链指向的真实目录（os.Stat/Chmod 跟随软链）。
func TestSymlinkedScopeDirTightened(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 软链语义不同")
	}
	home, _ := setupRepo(t)
	real := filepath.Join(home, "real-global")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "global")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("本机不能建软链: %v", err)
	}
	if code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", "软链目录", "--when", "触发", "正文"); code != 0 {
		t.Fatalf("add 失败: %s", errOut)
	}
	fi, err := os.Stat(real)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("软链指向的目录应收紧到 0700，实际 %04o", fi.Mode().Perm())
	}
	if li, err := os.Lstat(link); err != nil || li.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("作用域目录本身应仍是软链: %v", li)
	}
}
