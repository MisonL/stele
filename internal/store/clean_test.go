package store

import (
	"os"
	"path/filepath"
	"testing"
)

// TrashFor 只认「属于这条记忆」的改名残留：同名的 trash 与其 .N 变体。
// 别的记忆的残留、tmp 残留、同名目录、空名字都不该被算进去——读侧提示拿它当
// 「这条记忆可能还在」的证据，误报会把人引去删别的记忆。
func TestTrashForMatchesOriginalAndVariants(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("内容\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 目标 笔记.md 不在，这两份就是孤儿残留。
	write(".stele-trash-笔记.md")
	write(".stele-trash-笔记.md.1")
	// 干扰项。
	write(".stele-trash-别的.md")
	write(".stele-tmp-999")
	if err := os.MkdirAll(filepath.Join(dir, ".stele-trash-目录.md"), 0o700); err != nil {
		t.Fatal(err)
	}

	sc := &Scope{Kind: KindGlobal, Dir: dir}
	got := sc.TrashFor("笔记.md")
	if len(got) != 2 || got[0] != ".stele-trash-笔记.md" || got[1] != ".stele-trash-笔记.md.1" {
		t.Fatalf("只该命中这条记忆的改名残留: %#v", got)
	}
	if sc.TrashFor("") != nil {
		t.Fatal("空文件名不该匹配任何东西")
	}
	if sc.TrashFor("别的.md") == nil {
		t.Fatal("同名的另一份残留要能认出来")
	}
	missing := &Scope{Kind: KindGlobal, Dir: filepath.Join(dir, "不存在")}
	if missing.TrashFor("笔记.md") != nil {
		t.Fatal("目录读不到时按「没有残留」处理，不能报错也不能瞎猜")
	}
}
