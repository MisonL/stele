package store

import (
	"os"
	"path/filepath"
	"testing"
)

// OrphanTrashFor 只认「目标已经不在了」的那份残留：读侧提示要靠它说「这条记忆可能只剩一份」，
// 把目标还在的残留（diverged / 已安全）也算进来就是谎报，会把人引去删掉有用的文件。
func TestOrphanTrashForOnlyMatchesMissingTarget(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 孤儿：目标 笔记.md 不在，两份（含 .N 变体）都算。
	write(".stele-trash-笔记.md", "唯一内容\n")
	write(".stele-trash-笔记.md.1", "另一份旧内容\n")
	// 目标还在：一份内容相同（安全废纸）、一份内容不同（diverged），都不该被点名。
	write("safe.md", "正文\n")
	write(".stele-trash-safe.md", "正文\n")
	write("diverged.md", "新内容\n")
	write(".stele-trash-diverged.md", "旧内容\n")
	// 干扰项：别的记忆的残留、tmp 残留、同名目录。
	write(".stele-trash-别的.md", "无关\n")
	write(".stele-tmp-999", "半截\n")
	if err := os.MkdirAll(filepath.Join(dir, ".stele-trash-dir.md"), 0o700); err != nil {
		t.Fatal(err)
	}

	sc := &Scope{Kind: KindGlobal, Dir: dir}
	if got := sc.OrphanTrashFor("笔记.md"); len(got) != 2 ||
		got[0] != ".stele-trash-笔记.md" || got[1] != ".stele-trash-笔记.md.1" {
		t.Fatalf("孤儿残留（含 .N 变体）都要列出来: %#v", got)
	}
	for _, name := range []string{"safe.md", "diverged.md"} {
		if got := sc.OrphanTrashFor(name); got != nil {
			t.Fatalf("%s 的目标还在，不该被当成孤儿残留: %#v", name, got)
		}
	}
	// 「别的.md」自己也是孤儿，但它不能被算到 笔记.md 名下（上面的 len==2 已守），
	// 这里守的是：没有任何残留的名字必须返回空。
	if got := sc.OrphanTrashFor("没残留.md"); got != nil {
		t.Fatalf("没有残留的名字不该返回东西: %#v", got)
	}
	if sc.OrphanTrashFor("") != nil {
		t.Fatal("空文件名不该匹配任何东西")
	}
	if got := sc.OrphanTrashFor("不存在.md"); got != nil {
		t.Fatalf("没有残留时返回空: %#v", got)
	}
	missing := &Scope{Kind: KindGlobal, Dir: filepath.Join(dir, "不存在")}
	if missing.OrphanTrashFor("笔记.md") != nil {
		t.Fatal("目录读不到时按「没有残留」处理，不能报错也不能瞎猜")
	}
}
