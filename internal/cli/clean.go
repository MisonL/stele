package cli

import (
	"errors"
	"fmt"
)

// cleanRemoved 是一条被清掉的残留（JSON 形态）。
type cleanRemoved struct {
	Scope string `json:"scope"`
	File  string `json:"file"`
	Kind  string `json:"kind"`
	Size  int64  `json:"size"`
}

// cleanResult 是 stele clean 的 JSON 形态。
type cleanResult struct {
	DryRun  bool           `json:"dry_run"`
	Removed []cleanRemoved `json:"removed"`
}

// runClean 清掉作用域目录里崩溃/强杀留下的中间态文件（.stele-trash-*、.stele-tmp-*）。
//
// doctor 会把这类残留报出来、说「确认无正在进行的写入后可删」，但 stele 的命令都不收
// 点开头的名字——以前只能手工 rm。这里补上可执行的清理路径：目录锁内只删这两种前缀
// 的普通文件（不碰 .stele.lock、不跟随软链、目录不存在时不建目录）。
func (c *ctx) runClean(argv []string) int {
	p, err := parseFlags(flagSpec{"scope": true, "dry-run": false, "json": false}, argv)
	if err != nil {
		return c.usage("%v", err)
	}
	if len(p.pos) > 0 {
		return c.usage("clean 不接受位置参数")
	}
	scopes, err := c.scopesFor(p.str("scope", "all"))
	c.noteNoProject()
	if err != nil {
		if errors.Is(err, errBadScope) || errors.Is(err, errNoRepo) {
			return c.usage("%v", err)
		}
		return c.fail("%v", err)
	}
	dry := p.boolean("dry-run")
	res := cleanResult{DryRun: dry, Removed: []cleanRemoved{}}
	for _, sc := range scopes {
		items, err := sc.CleanLeftovers(dry)
		if err != nil {
			return c.fail("%v", err)
		}
		for _, it := range items {
			res.Removed = append(res.Removed, cleanRemoved{
				Scope: string(sc.Kind), File: it.File, Kind: it.Kind, Size: it.Size,
			})
		}
	}
	if p.boolean("json") {
		return c.writeJSON(res)
	}
	if len(res.Removed) == 0 {
		fmt.Fprintln(c.out, "没有残留文件")
		return 0
	}
	for _, it := range res.Removed {
		verb := "已删除"
		if dry {
			verb = "将删除"
		}
		fmt.Fprintf(c.out, "%s %s/%s\n", verb, it.Scope, displayName(it.File))
	}
	if dry {
		fmt.Fprintf(c.out, "（dry-run，未删除；共 %d 个）\n", len(res.Removed))
	} else {
		fmt.Fprintf(c.out, "清掉 %d 个残留文件\n", len(res.Removed))
	}
	return 0
}
