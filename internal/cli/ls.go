package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"stele/internal/guard"
	"stele/internal/store"
)

// itemJSON 是 ls/cat/find 里一条记忆的 JSON 形态。
type itemJSON struct {
	Scope    string `json:"scope"`
	Dir      string `json:"dir"`
	ID       string `json:"id"`
	File     string `json:"file"`
	Title    string `json:"title"`
	When     string `json:"when"`
	Age      string `json:"age"`
	ETag     string `json:"etag"`
	Size     int    `json:"size"`
	Modified string `json:"modified"`
}

func itemFor(sc *store.Scope, e store.Entry) itemJSON {
	return itemJSON{
		Scope:    string(sc.Kind),
		Dir:      sc.Dir,
		ID:       e.ID(),
		File:     e.File,
		Title:    e.Doc.Title,
		When:     e.Doc.When,
		Age:      ageOf(e.MTime),
		ETag:     e.ETag,
		Size:     e.Size,
		Modified: e.MTime.UTC().Format(time.RFC3339),
	}
}

// listLine 渲染一行：ID  AGE  TITLE — WHEN。
func listLine(e store.Entry) string {
	line := fmt.Sprintf("%s  %s  %s", displayName(e.ID()), ageOf(e.MTime), displayName(e.Doc.Title))
	if e.Doc.When != "" {
		when := e.Doc.When
		// 截断的 when 不加省略号会被当成完整句子。
		if r := []rune(when); len(r) > store.WhenLimit {
			when = string(r[:store.WhenLimit]) + "…"
		}
		line += " — " + displayName(when)
	}
	return line
}

// displayName 把文件名里的控制字符转成可见形式再打印。
// 手写 .md 是受支持的输入：文件名叫 "\x1b[31mred.md" 时，原样打印会把终端染色、
// 甚至伪造一行输出。JSON 模式不受影响（编码器自己转义）。
func displayName(s string) string {
	if !guard.HasControlChar(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if guard.IsControlRune(r) {
			fmt.Fprintf(&b, "\\x%02x", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// stderrSafe 把控制字符转成可见形式，保留换行与制表符（错误里的多行上下文要能读）。
// CLI 的报错一律过它：错误信息里可能嵌着文件名或 OS 返回的原始路径，裸控制字节进终端
// 就是注入入口（例如 open .../u\x1b[31m.md: permission denied）。
func stderrSafe(s string) string {
	if !guard.HasControlChar(s) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
			continue
		}
		if guard.IsControlRune(r) {
			fmt.Fprintf(&b, "\\x%02x", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (c *ctx) runLs(argv []string, footer bool) int {
	p, err := parseFlags(flagSpec{"scope": true, "limit": true, "json": false}, argv)
	if err != nil {
		return c.usage("%v", err)
	}
	if len(p.pos) > 0 {
		return c.usage("ls 不接受位置参数（收到了 %q）", strings.Join(p.pos, " "))
	}
	limit := 0
	if p.has("limit") {
		n, err := strconv.Atoi(p.str("limit", ""))
		if err != nil || n <= 0 {
			return c.usage("--limit 需要正整数（收到 %q）", p.str("limit", ""))
		}
		limit = n
	}
	scopes, err := c.scopesFor(p.str("scope", "all"))
	c.noteNoProject()
	if err != nil {
		if errors.Is(err, errBadScope) {
			return c.usage("%v", err)
		}
		return c.fail("%v", err)
	}

	type listing struct {
		scope   *store.Scope
		entries []store.Entry
	}
	lists := make([]listing, 0, len(scopes))
	items := make([]itemJSON, 0)
	var unreadable []string
	type truncatedNote struct {
		scope  string
		hidden int
	}
	var truncated []truncatedNote
	for _, sc := range scopes {
		res, err := sc.ListDetailed()
		if err != nil {
			return c.fail("%v", err)
		}
		entries := res.Entries
		if limit > 0 && len(entries) > limit {
			truncated = append(truncated, truncatedNote{scope: string(sc.Kind), hidden: len(entries) - limit})
			entries = entries[:limit]
		}
		lists = append(lists, listing{scope: sc, entries: entries})
		for _, e := range entries {
			items = append(items, itemFor(sc, e))
		}
		for _, name := range res.Unreadable {
			unreadable = append(unreadable, string(sc.Kind)+"/"+displayName(name))
		}
	}

	if len(unreadable) > 0 {
		// 读不动的文件不能只被跳过：那样「列全了」是假的。名单走 stderr
		// （--json 的 stdout 必须是纯 JSON），退出码非 0 与「有缺失」一致。
		for _, name := range unreadable {
			fmt.Fprintf(c.errw, "读取失败: %s（权限或内容损坏，未列入）\n", name)
		}
	}
	for _, t := range truncated {
		fmt.Fprintf(c.errw, "%s 还有 %d 条未显示（增大 --limit 或省略 --limit 查看全部）\n", t.scope, t.hidden)
	}
	if p.boolean("json") {
		if code := c.writeJSON(items); code != 0 {
			return code
		}
		if len(unreadable) > 0 {
			return 1
		}
		return 0
	}
	for i, l := range lists {
		// 始终打印作用域头：否则「（暂无记忆）」看不出是 project 还是 global。
		if i > 0 {
			fmt.Fprintln(c.out)
		}
		fmt.Fprintf(c.out, "# %s  %s\n", l.scope.Kind, l.scope.Dir)
		if len(l.entries) == 0 {
			fmt.Fprintln(c.out, "（暂无记忆）")
			continue
		}
		for _, e := range l.entries {
			fmt.Fprintln(c.out, listLine(e))
		}
	}
	if footer {
		c.printActions()
	}
	if len(unreadable) > 0 {
		return 1
	}
	return 0
}
