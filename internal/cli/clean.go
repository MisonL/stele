package cli

import (
	"errors"
	"fmt"

	"stele/internal/store"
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
		if errors.Is(err, errBadScope) {
			return c.usage("%v", err)
		}
		// 非仓库里 --scope project 与 ls/cat/add 等一致：运行时失败（1），不是用法错误。
		return c.fail("%v", err)
	}
	dry := p.boolean("dry-run")
	res := cleanResult{DryRun: dry, Removed: []cleanRemoved{}}
	var firstErr error
	for _, sc := range scopes {
		items, err := sc.CleanLeftovers(dry)
		// 即使中途失败，已经删掉的也要报出来（此前丢弃 removed，stdout 为空）。
		for _, it := range items {
			res.Removed = append(res.Removed, cleanRemoved{
				Scope: string(sc.Kind), File: it.File, Kind: it.Kind, Size: it.Size,
			})
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if p.boolean("json") {
		if code := c.writeJSON(res); code != 0 {
			return code
		}
		return c.cleanFail(firstErr)
	}
	if len(res.Removed) == 0 {
		fmt.Fprintln(c.out, "没有残留文件")
		return c.cleanFail(firstErr)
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
	return c.cleanFail(firstErr)
}

// cleanFail 把删除失败报成运行时错误（1）；错误里的文件名按显示口径转义。
func (c *ctx) cleanFail(err error) int {
	if err == nil {
		return 0
	}
	var ce *store.CleanFileError
	if errors.As(err, &ce) {
		// OS 错误里带着完整路径（含原始文件名）——整条都要转义，不然控制字符还是进了终端。
		return c.fail("删除残留 %s 失败: %v", displayName(ce.File), displayName(ce.Err.Error()))
	}
	return c.fail("%v", err)
}
