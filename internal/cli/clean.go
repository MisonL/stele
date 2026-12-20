package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"stele/internal/store"
)

// cleanRemoved 是一条被清掉的残留（JSON 形态）。
type cleanRemoved struct {
	Scope string `json:"scope"`
	File  string `json:"file"`
	Kind  string `json:"kind"`
	Size  int64  `json:"size"`
}

// cleanSkipped 是一条没删的残留（目标文件已不存在、可能是唯一副本）。
type cleanSkipped struct {
	Scope  string `json:"scope"`
	File   string `json:"file"`
	Size   int64  `json:"size"`
	Reason string `json:"reason,omitempty"` // orphan：目标已不存在；diverged：内容与目标不同；unreadable：读不出内容
}

// cleanResult 是 stele clean 的 JSON 形态。
type cleanResult struct {
	DryRun  bool           `json:"dry_run"`
	Removed []cleanRemoved `json:"removed"`
	Skipped []cleanSkipped `json:"skipped"`
}

// runClean 清掉作用域目录里崩溃/强杀留下的中间态文件（.stele-trash-*、.stele-tmp-*）。
//
// doctor 会把这类残留报出来、说「确认无正在进行的写入后可删」，但 stele 的命令都不收
// 点开头的名字——以前只能手工 rm。这里补上可执行的清理路径：目录锁内只删这两种前缀
// 的普通文件（不碰 .stele.lock、不跟随软链、目录不存在时不建目录）。
func (c *ctx) runClean(argv []string) int {
	p, err := parseFlags(flagSpec{"scope": true, "dry-run": false, "json": false, "force": false}, argv)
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
	force := p.boolean("force")
	res := cleanResult{DryRun: dry, Removed: []cleanRemoved{}, Skipped: []cleanSkipped{}}
	var firstErr error
	for _, sc := range scopes {
		items, skipped, err := sc.CleanLeftovers(dry, force)
		// 即使中途失败，已经删掉的也要报出来（此前丢弃 removed，stdout 为空）。
		for _, it := range items {
			res.Removed = append(res.Removed, cleanRemoved{
				Scope: string(sc.Kind), File: it.File, Kind: it.Kind, Size: it.Size,
			})
		}
		for _, it := range skipped {
			reason := "orphan"
			switch {
			case it.Unreadable:
				reason = "unreadable"
			case it.Diverged:
				reason = "diverged"
			}
			res.Skipped = append(res.Skipped, cleanSkipped{
				Scope: string(sc.Kind), File: it.File, Size: it.Size, Reason: reason,
			})
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// dry-run 说「将删除」而真跑可能因权限失败：目录不可写时先提示（与 sync/rules 的
	// dry-run 早说清楚一致）。
	if dry {
		for _, sc := range scopes {
			if !dirWritable(sc.Dir) {
				fmt.Fprintf(c.errw, "注意: %s 目录不可写，真跑会删除失败（先 chmod u+w）\n", sc.Dir)
			}
		}
	}
	if p.boolean("json") {
		if code := c.writeJSON(res); code != 0 {
			return code
		}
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
		if len(res.Removed) > 0 {
			fmt.Fprintf(c.out, "（dry-run，未删除；共 %d 个）\n", len(res.Removed))
		}
	} else if len(res.Removed) > 0 {
		fmt.Fprintf(c.out, "清掉 %d 个残留文件\n", len(res.Removed))
	}
	// 删除失败时不能说「没有残留文件」（文件还在），只报错误。
	if len(res.Removed) == 0 && len(res.Skipped) == 0 && firstErr == nil {
		fmt.Fprintln(c.out, "没有残留文件")
	}
	for _, it := range res.Skipped {
		// 这类残留可能是唯一副本：不删，但要明确告诉用户怎么处理。
		if it.Reason == "unreadable" {
			fmt.Fprintf(c.out, "跳过 %s/%s：读不出残留或目标的内容（权限/形态异常），按不确定处理；确认不要了再加 --force 删\n",
				it.Scope, displayName(it.File))
			continue
		}
		if it.Reason == "diverged" {
			fmt.Fprintf(c.out, "跳过 %s/%s：目标记忆回来了，但这份残留的内容与它不同（可能是崩溃前未合并的旧版本）；先 diff 确认，确认不要了再加 --force 删\n",
				it.Scope, displayName(it.File))
			continue
		}
		fmt.Fprintf(c.out, "跳过 %s/%s：目标记忆已不存在，这可能是改名崩溃前唯一的一份内容；先用 mv 移回原文件名确认，确认不要了再加 --force 删\n",
			it.Scope, displayName(it.File))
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

// dirWritable 用权限位判断目录能不能写（只在权限位可信时下结论：Windows 上是合成位，
// root 也不看模式位——这两种情况返回 true，交给真跑报错）。
func dirWritable(dir string) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	if os.Geteuid() == 0 {
		return true
	}
	fi, err := os.Stat(dir)
	if err != nil {
		// 目录不存在（fresh STELE_HOME）或状态未知：不下「不可写」结论——真跑对
		// 不存在的目录什么都不做，提示 chmod 一条不存在的路径是假话。
		return true
	}
	perm := fi.Mode().Perm()
	return perm&0o200 != 0 || perm&0o020 != 0 || perm&0o002 != 0
}
