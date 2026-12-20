package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"stele/internal/rules"
)

// agentsFile 是规则段的默认落点。
// 可用 --agents-file 或环境变量 STELE_AGENTS_FILE 覆盖——
// 有些机器把共享主档放在别处（例如 dotfiles 仓库里）。
func agentsFile() string {
	if v := strings.TrimSpace(os.Getenv("STELE_AGENTS_FILE")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".agents/AGENTS.md"
	}
	return filepath.Join(home, ".agents", "AGENTS.md")
}

// runRules 管理共享主档里的 stele 规则段。
//
//	stele rules install    插入规则段（幂等）
//	stele rules uninstall  移除规则段（有备份且内容未改时逐字节还原）
//	stele rules status     报告规则段位置与状态，不写任何东西
//
// 这条命令就是 install.sh 唯一的规则段实现：没有 python3，没有正则拼接。
func (c *ctx) runRules(argv []string) int {
	if len(argv) == 0 {
		return c.usage("rules 需要子命令：install / uninstall / status")
	}
	p, err := parseFlags(flagSpec{
		"agents-file": true, "dry-run": false, "json": false,
	}, argv[1:])
	if err != nil {
		return c.usage("%v", err)
	}
	if len(p.pos) > 0 {
		return c.usage("rules 不接受位置参数")
	}
	// 显式传了 --agents-file 但值是空的（脚本里 `--agents-file "$VAR"` 且 VAR 为空
	// 是常见写法）绝不能静默回退到真实主档——调用方以为写去了别处。
	if p.has("agents-file") && strings.TrimSpace(p.str("agents-file", "")) == "" {
		return c.usage("--agents-file 的值不能为空；不传则用默认主档 %s", agentsFile())
	}
	target := p.str("agents-file", "")
	if target == "" {
		target = agentsFile()
	}

	switch argv[0] {
	case "install", "uninstall":
		// 写路径必须是绝对路径：主档目录不存在时我们会把它建出来，相对路径
		// 会按当前工作目录解释——一个拼错的路径就会在 CWD 下建出一串目录。
		if !filepath.IsAbs(target) {
			// 说清值是哪来的：用户可能没传旗标，而是设了 STELE_AGENTS_FILE。
			from := "--agents-file"
			if !p.has("agents-file") {
				from = "STELE_AGENTS_FILE"
			}
			return c.usage("%s 必须是绝对路径（当前值 %q 会按当前工作目录解释）", from, target)
		}
		dry := p.boolean("dry-run")
		res, err := rules.Apply(target, rules.DefaultBlock(), argv[0] == "uninstall", dry)
		return c.reportRules(res, err, p)
	case "status":
		// status 不接受 --dry-run：它不写盘，收下这个旗标只会造成误解。
		if p.has("dry-run") {
			return c.usage("status 不接受 --dry-run（它不写任何东西）")
		}
		st, err := rules.Inspect(target)
		if err != nil {
			return c.fail("%v", err)
		}
		if p.boolean("json") {
			return c.writeJSON(st)
		}
		fmt.Fprintf(c.out, "%s\n", st.Message)
		fmt.Fprintf(c.out, "主档: %s\n", st.Path)
		switch {
		case st.Corrupt:
			// 主档被改坏时 install 会拒绝改写——不能说「可插入」。
			fmt.Fprintln(c.out, "提示: 主档的规则段标记有问题，stele rules install 会拒绝改写，请先手工检查")
		case !st.Present:
			fmt.Fprintln(c.out, "提示: stele rules install 可插入规则段")
		}
		return 0
	default:
		return c.usage("未知子命令 %q；rules 支持 install / uninstall / status（子命令要写在旗标前面）", argv[0])
	}
}

func (c *ctx) reportRules(res rules.Result, err error, p *parsed) int {
	if err != nil {
		return c.fail("%v", err)
	}
	// 提示一律走 stderr：--json 的 stdout 必须是纯 JSON（脚本会解析它）。
	if res.Warning != "" {
		fmt.Fprintf(c.errw, "注意: %s\n", res.Warning)
	}
	if p.boolean("json") {
		return c.writeJSON(res)
	}
	fmt.Fprintln(c.out, res.Message)
	if res.Backup != "" {
		fmt.Fprintf(c.out, "备份: %s\n", res.Backup)
	}
	if res.Offset >= 0 && (res.Action == rules.ActionInserted || res.Action == rules.ActionReplaced) {
		fmt.Fprintf(c.out, "规则段偏移: %d 字节\n", res.Offset)
	}
	return 0
}
