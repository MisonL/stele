package rules

import (
	"strings"
	"testing"
)

// 任意文本经过「插入 → 移除」必须回到原文。
// 主档是用户自己的文件，一个字节的偏差都不能有。
func FuzzPatchRoundTrip(f *testing.F) {
	f.Add(sampleDoc)
	f.Add("")
	f.Add("# 只有标题\n")
	f.Add("## 开头就是标题\n内容\n")
	f.Add("没有标题的文档\n只有正文\n")
	f.Add("pre\n\n<!-- stele:start -->\nbody\n<!-- stele:end -->\n\npost\n")
	f.Fuzz(func(t *testing.T, doc string) {
		// 已含标记的文档走 replace 路径，往返语义不同，不在本测试范围。
		if strings.Contains(doc, StartMarker) || strings.Contains(doc, EndMarker) {
			return
		}
		installed, _, _, err := Patch(doc, DefaultBlock(), false)
		if err != nil {
			t.Fatalf("插入失败: %v", err)
		}
		if strings.Count(installed, StartMarker) != 1 {
			t.Fatalf("插入后标记数不为 1: %d", strings.Count(installed, StartMarker))
		}
		back, _, _, err := Patch(installed, DefaultBlock(), true)
		if err != nil {
			t.Fatalf("移除失败: %v", err)
		}
		// 逐字节一致只对规范文档（标题前有空行、以单个换行结尾）成立；
		// 退化文档（无二级标题、标题在首行、无尾随换行）允许空白行差异，
		// 因为插入时添加的分隔空行在移除后无法与原有空行区分。
		if contentShape(back) != contentShape(doc) {
			t.Fatalf("往返后内容不等价:\n原: %q\n回: %q", doc, back)
		}
	})
}

// 插入必须幂等：装两次和装一次完全一样。
func FuzzPatchIdempotent(f *testing.F) {
	f.Add(sampleDoc)
	f.Add("## 标题\n")
	// 裸 CR 文档：曾因「整篇文本投票」在第二次安装时被自己的分隔符翻转成 CRLF。
	f.Add("a\r")
	f.Add("line1\rline2\r")
	f.Fuzz(func(t *testing.T, doc string) {
		if strings.Contains(doc, StartMarker) || strings.Contains(doc, EndMarker) {
			return
		}
		once, _, _, err := Patch(doc, DefaultBlock(), false)
		if err != nil {
			return // 空块等由单元测试覆盖，这里只关心不 panic
		}
		twice, _, _, err := Patch(once, DefaultBlock(), false)
		if err != nil {
			t.Fatalf("二次插入失败: %v", err)
		}
		if twice != once {
			t.Fatalf("二次插入改变了内容:\n一次: %q\n两次: %q", once, twice)
		}
	})
}

// 恰好一组标记的文档走 replace/remove 路径，同样要满足循环不变量：
// remove → insert → remove 与一次 remove 结果一致。
func FuzzPatchReplacePath(f *testing.F) {
	f.Add("pre\n\n" + StartMarker + "\n旧段\n" + EndMarker + "\n\npost\n")
	f.Add(StartMarker + "\n只段\n" + EndMarker)
	f.Fuzz(func(t *testing.T, doc string) {
		starts := strings.Count(doc, StartMarker)
		ends := strings.Count(doc, EndMarker)
		if starts != 1 || ends != 1 {
			return // 多组或残缺标记由单元测试覆盖（拒绝路径）
		}
		if strings.Index(doc, EndMarker) < strings.Index(doc, StartMarker) {
			return
		}
		r1, _, _, err := Patch(doc, DefaultBlock(), true)
		if err != nil {
			t.Fatalf("单组标记的移除不应失败: %v", err)
		}
		r2, _, _, err := Patch(r1, DefaultBlock(), false)
		if err != nil {
			t.Fatalf("移除后再插入不应失败: %v", err)
		}
		r3, _, _, err := Patch(r2, DefaultBlock(), true)
		if err != nil {
			t.Fatalf("二次移除不应失败: %v", err)
		}
		// 与 RoundTrip 同理：纯函数层只承诺内容等价（插入点的尾随换行
		// 无法在移除时复原），逐字节还原由 .bak-stele 在文件层保证。
		if contentShape(r3) != contentShape(r1) {
			t.Fatalf("replace 路径破坏了循环不变量:\n一次: %q\n两次: %q", r1, r3)
		}
	})
}

// contentShape 是 fuzz 的 oracle：只保留非空行（右裁空白）。
// 契约允许空白差异（见 ADR 0004），纯函数层无法复原插入点两侧的空白归属；
// 文件级的逐字节还原由 .bak-stele 备份保证，由单独的单元测试覆盖。
func contentShape(s string) string {
	var kept []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, " \t\v\f\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}
