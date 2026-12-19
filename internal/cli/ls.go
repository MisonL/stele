package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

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
	clean := true
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			fmt.Fprintf(&b, "\\x%02x", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (c *ctx) runLs(argv []string, footer bool) int {
	p, err := parseFlags(flagSpec{"scope": true, "json": false}, argv)
	if err != nil {
		return c.usage("%v", err)
	}
	if len(p.pos) > 0 {
		return c.usage("ls 不接受位置参数（收到了 %q）", strings.Join(p.pos, " "))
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
	for _, sc := range scopes {
		entries, err := sc.List()
		if err != nil {
			return c.fail("%v", err)
		}
		lists = append(lists, listing{scope: sc, entries: entries})
		for _, e := range entries {
			items = append(items, itemFor(sc, e))
		}
	}

	if p.boolean("json") {
		return c.writeJSON(items)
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
	return 0
}
