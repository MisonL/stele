package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeOrphanTrash 先用 CLI 建一条 global 记忆，再手工把它的文件移成改名残留，
// 模拟崩溃落在「移走旧文件 → 写新文件」之间：此时残留是该记忆唯一的一份内容。
func makeOrphanTrash(t *testing.T, home, title string) string {
	t.Helper()
	code, _, errOut := runCLI(t, "", "add", "--scope", "global", "--title", title, "--when", "涉及"+title+"时", "正文")
	if code != 0 {
		t.Fatalf("add 失败: %d %s", code, errOut)
	}
	dir := filepath.Join(home, "global")
	trash := filepath.Join(dir, ".stele-trash-"+title+".md")
	if err := os.Rename(filepath.Join(dir, title+".md"), trash); err != nil {
		t.Fatal(err)
	}
	return trash
}

// cat 找不到时，如果这个 id 有改名残留就说出来：否则用户只看到「不存在」，
// 以为这条记忆从来没写过，而那份内容其实就在目录里。
func TestCatMissingMentionsOrphanTrash(t *testing.T) {
	home, _ := setup(t)
	makeOrphanTrash(t, home, "笔记")

	code, _, errOut := runCLI(t, "", "cat", "笔记", "--scope", "global")
	if code != 1 {
		t.Fatalf("缺失仍是运行时失败（1），提示不改退出码: %d %s", code, errOut)
	}
	if !strings.Contains(errOut, "记忆不存在：笔记") {
		t.Fatalf("该有的缺失提示丢了: %s", errOut)
	}
	if !strings.Contains(errOut, "global/.stele-trash-笔记.md") || !strings.Contains(errOut, "改名残留") {
		t.Fatalf("该指出残留在哪、下一步怎么办: %s", errOut)
	}
	if !strings.Contains(errOut, "stele doctor") || !strings.Contains(errOut, "stele clean") {
		t.Fatalf("提示要给出可执行动作: %s", errOut)
	}
}

// 没有残留时别硬凑一句提示：读不到就是读不到。
func TestCatMissingWithoutTrashHasNoHint(t *testing.T) {
	home, _ := setup(t)
	_ = makeOrphanTrash(t, home, "笔记")
	if err := os.Remove(filepath.Join(home, "global", ".stele-trash-笔记.md")); err != nil {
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

// --json 的口径不能因为新提示而变：stdout 只有 JSON，提示走 stderr，退出码照旧。
func TestCatJSONKeepsHintOnStderr(t *testing.T) {
	home, _ := setup(t)
	makeOrphanTrash(t, home, "笔记")

	code, out, errOut := runCLI(t, "", "cat", "笔记", "--scope", "global", "--json")
	if code != 1 {
		t.Fatalf("--json 有缺失也该是 1: %d %s", code, errOut)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("stdout 该是纯 JSON: %v\n%q", err, out)
	}
	if len(items) != 0 || !strings.HasPrefix(strings.TrimSpace(out), "[") {
		t.Fatalf("空结果该是 []: %q", out)
	}
	if !strings.Contains(errOut, "改名残留") {
		t.Fatalf("提示该在 stderr: %s", errOut)
	}
}

// 写路径（edit/rm）的「不存在」走同一份提示：崩溃后先试 edit 的用户同样该被提醒。
func TestEditMissingMentionsOrphanTrash(t *testing.T) {
	home, _ := setup(t)
	makeOrphanTrash(t, home, "笔记")

	code, _, errOut := runCLI(t, "", "edit", "笔记", "--scope", "global", "--etag", "aaaaaaaaaaaa", "新内容")
	if code != 1 {
		t.Fatalf("应返回 1: %d %s", code, errOut)
	}
	if !strings.Contains(errOut, "改名残留") || !strings.Contains(errOut, "global/.stele-trash-笔记.md") {
		t.Fatalf("edit 的缺失提示也该带残留线索: %s", errOut)
	}
}
