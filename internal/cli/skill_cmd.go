package cli

import (
	"fmt"

	"stele/internal/skill"
)

// runSkill 管理 Agent skill 的安装、卸载与状态。
//
//	stele skill install    装 skill（幂等；覆盖前会备份原内容）
//	stele skill uninstall  移除 skill 与各 harness 的接入口
//	stele skill status     报告落点与状态，不写任何东西
//
// skill 内容随二进制内嵌：纯下载二进制的用户也能装，不必 clone 仓库。
// 落点可用环境变量覆盖：STELE_SKILL_DIR / STELE_CLAUDE_SKILLS / STELE_CODEX_SKILLS。
func (c *ctx) runSkill(argv []string) int {
	if len(argv) == 0 {
		return c.usage("skill 需要子命令：install / uninstall / status")
	}
	p, err := parseFlags(flagSpec{
		"dry-run": false, "json": false,
	}, argv[1:])
	if err != nil {
		return c.usage("%v", err)
	}
	if len(p.pos) > 0 {
		return c.usage("skill 不接受位置参数")
	}
	layout, err := skill.DefaultLayout()
	if err != nil {
		// 落点配置错了属于用法问题：脚本要靠 exit 2 区分「改用法」和「重试」。
		return c.usage("%v", err)
	}

	switch argv[0] {
	case "install", "uninstall":
		dry := p.boolean("dry-run")
		var res skill.Result
		if argv[0] == "install" {
			res, err = skill.Install(layout, dry)
		} else {
			res, err = skill.Uninstall(layout, dry)
		}
		// 出错也把已经做掉的部分报出来：调用方要知道做到了哪一步，
		// 而不是只看到「失败」却不知道文件改了没有。
		if p.boolean("json") {
			if code := c.writeJSON(res); code != 0 {
				return code
			}
		} else {
			if res.Message != "" {
				fmt.Fprintln(c.out, res.Message)
			}
			c.printLinks(res.Links)
			for _, w := range res.Warnings {
				fmt.Fprintf(c.out, "注意: %s\n", w)
			}
		}
		if err != nil {
			return c.fail("%v", err)
		}
		return 0

	case "status":
		// status 不写盘，收下 --dry-run 只会造成误解。
		if p.has("dry-run") {
			return c.usage("status 不接受 --dry-run（它不写任何东西）")
		}
		st, err := skill.Status(layout)
		if err != nil {
			return c.fail("%v", err)
		}
		if p.boolean("json") {
			return c.writeJSON(st)
		}
		fmt.Fprintln(c.out, st.Message)
		fmt.Fprintf(c.out, "规范位置: %s\n", st.File)
		c.printLinks(st.Links)
		if !st.Present {
			fmt.Fprintln(c.out, "提示: stele skill install 可安装 skill")
		}
		return 0

	default:
		return c.usage("未知子命令 %q；skill 支持 install / uninstall / status（子命令要写在旗标前面）", argv[0])
	}
}

func (c *ctx) printLinks(links []skill.LinkReport) {
	for _, l := range links {
		if l.Detail != "" {
			fmt.Fprintf(c.out, "  %s: %s（%s）\n", l.Path, l.Action, l.Detail)
		} else {
			fmt.Fprintf(c.out, "  %s: %s\n", l.Path, l.Action)
		}
	}
}
