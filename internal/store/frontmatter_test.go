package store

import (
	"strings"
	"testing"
)

func TestRenderAndParseRoundTrip(t *testing.T) {
	doc := Doc{
		Title: "生产发版审批人约定",
		When:  "涉及生产发布、上线交接或部署审批时触发",
		Body:  "本项目每次生产发版前必须由小周审批放行。\n\n**Why:** 2026-11-23 起由小周接替。",
	}
	rendered := RenderDoc(doc)
	want := "---\ntitle: 生产发版审批人约定\nwhen: 涉及生产发布、上线交接或部署审批时触发\n---\n\n本项目每次生产发版前必须由小周审批放行。\n\n**Why:** 2026-11-23 起由小周接替。\n"
	if rendered != want {
		t.Fatalf("渲染结果不对:\ngot:\n%s\nwant:\n%s", rendered, want)
	}
	if RenderDoc(doc) != rendered {
		t.Fatal("RenderDoc 不稳定")
	}

	parsed := ParseDoc("生产发版审批人约定.md", rendered)
	if parsed.Title != doc.Title || parsed.When != doc.When || parsed.Body != doc.Body {
		t.Fatalf("往返不一致: %#v", parsed)
	}
	if !parsed.HasFrontmatter || parsed.StoredTitle != doc.Title || parsed.StoredWhen != doc.When {
		t.Fatalf("frontmatter 识别不对: %#v", parsed)
	}
	if parsed.HasFrontmatter != true || len(parsed.FrontmatterLines()) != 2 {
		t.Fatalf("frontmatter 行 = %v", parsed.FrontmatterLines())
	}
}

func TestRenderOmitsEmptyFields(t *testing.T) {
	// 两个字段都可省略：add 没给 when 时不该写一行空 when。
	got := RenderDoc(Doc{Title: "只有标题", Body: "正文"})
	if got != "---\ntitle: 只有标题\n---\n\n正文\n" {
		t.Fatalf("got:\n%s", got)
	}
	// 连标题都没有时，不生成空的 frontmatter。
	if got := RenderDoc(Doc{Body: "纯正文"}); got != "纯正文\n" {
		t.Fatalf("got:\n%s", got)
	}
}

func TestParseDocDegradesToHeadingAndFileName(t *testing.T) {
	content := "# 发版审批人\n\n涉及生产发布时触发\n\n细节在 docs/deploy.md\n"
	parsed := ParseDoc("随便的名字.md", content)
	if parsed.HasFrontmatter {
		t.Fatal("不应识别出 frontmatter")
	}
	if parsed.Title != "发版审批人" {
		t.Fatalf("标题应退化到首个 # 标题: %q", parsed.Title)
	}
	if parsed.When != "涉及生产发布时触发" {
		t.Fatalf("when 应退化到首个非空非标题行: %q", parsed.When)
	}

	plain := ParseDoc("文件名兜底.md", "第一行就是 when\n")
	if plain.Title != "文件名兜底" {
		t.Fatalf("标题应退化到文件名: %q", plain.Title)
	}
	if plain.When != "第一行就是 when" {
		t.Fatalf("when = %q", plain.When)
	}

	onlyHeading := ParseDoc("空正文.md", "## 只有小标题\n")
	if onlyHeading.When != "" {
		t.Fatalf("没有非标题行时 when 应为空: %q", onlyHeading.When)
	}
	if onlyHeading.Title != "只有小标题" {
		t.Fatalf("标题 = %q", onlyHeading.Title)
	}
}

func TestParseDocAcceptsAliasKeys(t *testing.T) {
	content := "---\nname: 旧名字\ndescription: 旧触发条件\n---\n\n正文\n"
	parsed := ParseDoc("x.md", content)
	if parsed.Title != "旧名字" || parsed.When != "旧触发条件" {
		t.Fatalf("别名没有生效: %#v", parsed)
	}
	// 读时认别名，写回时保留用户原本写的键名（不要把人手写的历史字段改名）。
	out := RenderDoc(parsed)
	if !strings.HasPrefix(out, "---\nname: 旧名字\ndescription: 旧触发条件\n---\n") {
		t.Fatalf("写回不该改变原键名:\n%s", out)
	}
	if strings.Contains(out, "title:") || strings.Contains(out, "when:") {
		t.Fatalf("不该插入规范键名:\n%s", out)
	}

	desc := ParseDoc("y.md", "---\ntitle: T\ndesc: 用 desc 写的场景\n---\n\n正文\n")
	if desc.When != "用 desc 写的场景" {
		t.Fatalf("desc 别名没有生效: %#v", desc)
	}
}

// 人写的自定义键必须逐字节保留，且行序不能被打乱。
func TestParseAndRenderKeepsUnknownKeysInOrder(t *testing.T) {
	content := "---\n" +
		"title: 旧标题\n" +
		"owner: 小周\n" +
		"tags:\n" +
		"  - 发版\n" +
		"# 这一行是注释\n" +
		"when: 旧场景\n" +
		"custom: value:with:colons\n" +
		"---\n\n正文\n"
	doc := ParseDoc("x.md", content)
	// 模拟 edit 只改 title、其余继承原值。
	doc.Title = "新标题"
	doc.When = doc.StoredWhen
	out := RenderDoc(doc)

	want := "---\n" +
		"title: 新标题\n" +
		"owner: 小周\n" +
		"tags:\n" +
		"  - 发版\n" +
		"# 这一行是注释\n" +
		"when: 旧场景\n" +
		"custom: value:with:colons\n" +
		"---\n\n正文\n"
	if out != want {
		t.Fatalf("未知键没有原样保留:\ngot:\n%s\nwant:\n%s", out, want)
	}
}

func TestRenderInsertsMissingKeyAfterTitle(t *testing.T) {
	doc := ParseDoc("x.md", "---\ntitle: 标题\nowner: 小周\n---\n\n正文\n")
	doc.When = "新增的场景"
	out := RenderDoc(doc)
	want := "---\ntitle: 标题\nwhen: 新增的场景\nowner: 小周\n---\n\n正文\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}

	both := ParseDoc("y.md", "---\nowner: 小周\n---\n\n正文\n")
	both.Title, both.When = "新标题", "新场景"
	if got := RenderDoc(both); !strings.HasPrefix(got, "---\ntitle: 新标题\nwhen: 新场景\nowner: 小周\n---\n") {
		t.Fatalf("两个键都应补在开头:\n%s", got)
	}
}

func TestParseDocToleratesCRLF(t *testing.T) {
	content := "\ufeff---\r\ntitle: 标题\r\nwhen: 场景\r\nowner: 小周\r\n---\r\n\r\n正文第一行\r\n正文第二行"
	parsed := ParseDoc("x.md", content)
	if parsed.Title != "标题" || parsed.When != "场景" {
		t.Fatalf("CRLF 解析不对: %#v", parsed)
	}
	if parsed.Body != "正文第一行\n正文第二行" {
		t.Fatalf("body = %q", parsed.Body)
	}
	if lines := parsed.FrontmatterLines(); len(lines) != 3 || strings.Contains(lines[0], "\r") {
		t.Fatalf("frontmatter 行未去掉 CR: %q", lines)
	}
}

func TestParseDocTruncatesDerivedWhen(t *testing.T) {
	long := strings.Repeat("很", 200)
	parsed := ParseDoc("note.md", long)
	if got := []rune(parsed.When); len(got) != WhenLimit {
		t.Fatalf("when 长度 = %d, want %d", len(got), WhenLimit)
	}
}

func TestParseDocUnterminatedFrontmatterIsBody(t *testing.T) {
	content := "---\ntitle: 没有收尾\n\n正文"
	parsed := ParseDoc("broken.md", content)
	if parsed.HasFrontmatter {
		t.Fatal("未闭合的 frontmatter 不应被当作 frontmatter")
	}
	if !strings.Contains(parsed.Body, "没有收尾") {
		t.Fatalf("body = %q", parsed.Body)
	}
}

func TestParseDocFlattensMultilineValue(t *testing.T) {
	doc := ParseDoc("x.md", "# 标题\n\n正文\n")
	doc.Title = "多行\n标题"
	out := RenderDoc(doc)
	if !strings.Contains(out, "title: 多行 标题\n") {
		t.Fatalf("多行标题应压成一行:\n%s", out)
	}
	if strings.Contains(out, "多行\n标题") {
		t.Fatalf("frontmatter 里不能出现裸换行:\n%s", out)
	}
}

// 标题首尾带单引号时，写出去再读回来不能把引号丢掉（quoteValue 必须加双引号包住）。
func TestSingleQuotedTitleRoundTrips(t *testing.T) {
	for _, title := range []string{"'abc'", "''", "'", "a'b", "'a", "a'"} {
		doc := Doc{Title: title, When: "触发", Body: "正文\n"}
		parsed := ParseDoc(title+".md", RenderDoc(doc))
		if parsed.Title != title {
			t.Errorf("title %q 往返后变成 %q（原始渲染：%q）", title, parsed.Title, RenderDoc(doc))
		}
		// 再渲染一次不能变样（edit 写回后不该继续丢东西）。
		again := ParseDoc(title+".md", RenderDoc(parsed))
		if again.Title != title {
			t.Errorf("title %q 二次往返变成 %q", title, again.Title)
		}
	}
}

// YAML 非字符串标量（bool/null/数字/日期/尾冒号）要加引号：否则 PyYAML 读出来
// 不是字符串（true→bool、123→int、null→None、2026-12-20→date、a: 直接解析失败）。
func TestYAMLScalarTitlesAreQuoted(t *testing.T) {
	cases := []struct {
		title string
		want  string // 渲染出来的 title 行
	}{
		{"true", `title: "true"`},
		{"False", `title: "False"`},
		{"yes", `title: "yes"`},
		{"null", `title: "null"`},
		{"~", `title: "~"`},
		{"123", `title: "123"`},
		{"-45", `title: "-45"`},
		{"3.14", `title: "3.14"`},
		{"2026-12-20", `title: "2026-12-20"`},
		{"a:", `title: "a:"`},
		{".inf", `title: ".inf"`},
	}
	for _, tc := range cases {
		doc := Doc{Title: tc.title, When: "触发", Body: "正文\n"}
		rendered := RenderDoc(doc)
		if !strings.Contains(rendered, tc.want+"\n") {
			t.Errorf("标题 %q 应渲染成 %s，实际:\n%s", tc.title, tc.want, rendered)
		}
		parsed := ParseDoc("x.md", rendered)
		if parsed.Title != tc.title {
			t.Errorf("标题 %q 往返后变成 %q", tc.title, parsed.Title)
		}
	}
	// 普通带数字的标题不该被误加引号。
	for _, title := range []string{"发版审批人", "3 条约定", "v2 发布", "2026 年计划"} {
		rendered := RenderDoc(Doc{Title: title, When: "触发", Body: "正文\n"})
		if !strings.Contains(rendered, "title: "+title+"\n") {
			t.Errorf("普通标题 %q 不该被加引号:\n%s", title, rendered)
		}
	}
}

// YAML 块标量（title: > / when: |）要按值解析，写回时整体重写成合法单行；不认识的键
// 的块标量要原样保留（以前 title 会被读成 ">"，续行变成悬空垃圾）。
func TestBlockScalarFrontmatter(t *testing.T) {
	const src = `---
title: >
  folded long title
when: |
  line one
  line two
notes: |
  keep me
  indented
---
body
`
	d := ParseDoc("x.md", src)
	if d.Title != "folded long title" {
		t.Fatalf("title 应折叠成 folded long title，实际 %q", d.Title)
	}
	if d.When != "line one line two" {
		t.Fatalf("when 应折叠（单行化），实际 %q", d.When)
	}
	if d.Body != "body" {
		t.Fatalf("正文被块标量吞了: %q", d.Body)
	}
	// 改标题：写回后 title 是单行，when 合法，不认识的块标量原样保留。
	d2 := ParseDoc("x.md", RenderDoc(Doc{Title: "新标题", When: d.When, Body: d.Body, fm: d.fm, HasFrontmatter: true}))
	if d2.Title != "新标题" {
		t.Fatalf("写回后再读标题不对: %q", d2.Title)
	}
	out := RenderDoc(Doc{Title: "新标题", When: d.When, Body: d.Body, fm: d.fm, HasFrontmatter: true})
	if strings.Contains(out, "title: >") || strings.Contains(out, "folded long title") {
		t.Fatalf("title 的块标量应被整体重写，不能留续行:\n%s", out)
	}
	if !strings.Contains(out, "notes: |") || !strings.Contains(out, "  keep me") || !strings.Contains(out, "  indented") {
		t.Fatalf("不认识的块标量应原样保留:\n%s", out)
	}
	// YAML 合法性用最简单的检查：title 行必须是单行、且没有孤立的续行。
	if strings.Count(out, "title:") != 1 {
		t.Fatalf("title 键应恰好一个:\n%s", out)
	}
	// 只读不写：ParseDoc 不碰格式。
	if again := ParseDoc("x.md", out); again.Title != "新标题" || again.When != "line one line two" {
		t.Fatalf("写回后往返不稳定: %q %q", again.Title, again.When)
	}
}

// 缩进指示符（|2 / |+2）也是合法块标量头；不认识的键的块标量里出现 `when:` 不能当
// 真键（以前续行会被逐行解析，把块里的内容读成 when，写回时还把块清空）。
func TestBlockScalarIndentAndUnknownKey(t *testing.T) {
	ind := ParseDoc("a.md", "---\ntitle: |2\n  indented title\nwhen: x\n---\nbody\n")
	if ind.Title != "indented title" {
		t.Fatalf("title: |2 应折叠成 indented title，实际 %q", ind.Title)
	}
	out := RenderDoc(Doc{Title: ind.Title, When: ind.When, Body: ind.Body, fm: ind.fm, HasFrontmatter: true})
	if strings.Contains(out, "title: |2") || strings.Contains(out, "  indented title") {
		t.Fatalf("写回后不该留缩进指示符/悬空续行:\n%s", out)
	}
	if again := ParseDoc("a.md", out); again.Title != "indented title" || again.When != "x" {
		t.Fatalf("往返不稳定: %q %q", again.Title, again.When)
	}

	unk := ParseDoc("b.md", "---\ntitle: t\nwhen: w\nnotes: |\n  when: 每次发布\n  keep me\n---\nbody\n")
	if unk.When != "w" {
		t.Fatalf("块标量里的 when: 不该被当成真键，实际 %q", unk.When)
	}
	out2 := RenderDoc(Doc{Title: "新", When: unk.When, Body: unk.Body, fm: unk.fm, HasFrontmatter: true})
	if !strings.Contains(out2, "notes: |") || !strings.Contains(out2, "  when: 每次发布") || !strings.Contains(out2, "  keep me") {
		t.Fatalf("不认识的块标量应原样保留:\n%s", out2)
	}
	if !strings.Contains(out2, "when: w") {
		t.Fatalf("真 when 应保留:\n%s", out2)
	}
}

// 块标量头后面的注释（`title: | # 备注`）是合法 YAML；不能把它当值，也不能把续行留成孤儿。
// 负例（引号里的 #、普通标量里的 #）不能被误剥。
func TestBlockScalarHeaderWithComment(t *testing.T) {
	cases := []struct {
		name, fm, wantTitle string
	}{
		{"竖线带注释", "title: | # 备注\n  commented title\nwhen: w\n", "commented title"},
		{"折叠带注释", "title: >- # x\n  folded title\nwhen: w\n", "folded title"},
		{"缩进指示符加注释", "title: |2 # y\n  indented title\nwhen: w\n", "indented title"},
		{"when 块标量带注释", "title: t\nwhen: | # when 注释\n  ww\n", "t"},
	}
	for _, tc := range cases {
		d := ParseDoc("c.md", "---\n"+tc.fm+"---\nbody\n")
		if d.Title != tc.wantTitle {
			t.Fatalf("%s: 标题应为 %q，实际 %q", tc.name, tc.wantTitle, d.Title)
		}
		out := RenderDoc(Doc{Title: "新", When: d.When, Body: d.Body, fm: d.fm, HasFrontmatter: true})
		if strings.Contains(out, "commented title") || strings.Contains(out, "folded title") || strings.Contains(out, "indented title") {
			t.Fatalf("%s: 写回后不该留下孤儿续行:\n%s", tc.name, out)
		}
		if again := ParseDoc("c.md", out); again.Title != "新" {
			t.Fatalf("%s: 往返不稳定: %q", tc.name, again.Title)
		}
	}
	// 负例 1：引号里的 # 不是注释（首字符不是 |/>，不该被剥）。
	q := ParseDoc("q.md", "---\ntitle: \"> # not a comment\"\nwhen: w\n---\nbody\n")
	if q.Title != "> # not a comment" {
		t.Fatalf("引号里的 # 不该被剥，实际 %q", q.Title)
	}
	// 负例 2：普通标量带 # —— 与改动前一致（值含 #），且写回不丢。
	p := ParseDoc("p.md", "---\ntitle: a # b\nwhen: w\n---\nbody\n")
	if p.Title != "a # b" {
		t.Fatalf("普通标量里的 # 与既有行为不一致: %q", p.Title)
	}
	if back := ParseDoc("p.md", RenderDoc(Doc{Title: p.Title, When: p.When, Body: p.Body, fm: p.fm, HasFrontmatter: true})); back.Title != "a # b" {
		t.Fatalf("普通标量写回丢内容: %q", back.Title)
	}
}
