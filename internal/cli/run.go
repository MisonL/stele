package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"stele/internal/store"
)

var (
	stdout io.Writer = os.Stdout
	stderr io.Writer = os.Stderr
	stdin  io.Reader = os.Stdin
)

var (
	errNoRepo   = errors.New("当前目录不在 git 仓库内，无法使用 project 作用域；请改用 --scope global，或先在当前目录 git init")
	errBadScope = errors.New("--scope 只能是 all、project 或 global")
)

// 退出码是 CLI 对外契约的一部分，脚本会依赖它：
//
//	0 成功
//	1 运行时失败（记忆不存在、etag 不匹配、密钥被拦、doctor 发现问题）
//	2 用法错误（参数不对、命令不存在、歧义需要显式指定作用域）
//	3 输出失败（非 EPIPE 的写错误：磁盘/配额满、写目标只读；管道提前关闭走 SIGPIPE=141）
const (
	ExitOK      = 0
	ExitFailure = 1
	ExitUsage   = 2
	ExitIOError = 3
)

// Run 执行一次 CLI，返回退出码。
func Run(argv []string) int {
	return run(argv, stdout, stderr, stdin)
}

// storelessCommands 是不需要记忆存储的命令：HOME 未设置或 ~/.stele 不可读时
// （容器、CI、sudo 后的 shell 很常见）它们也要能跑——版本查询和帮助恰恰是这种
// 场景下最先要用的。
func isStorelessVerb(verb string) bool {
	switch verb {
	case "help", "-h", "--help", "version", "-v", "--version":
		return true
	}
	return false
}

func run(argv []string, out, errw io.Writer, in io.Reader) int {
	// stdout 的写错误要被记住：结果没写出去就不能算成功。
	ow := &writer{w: out}
	c := &ctx{out: ow, errw: errw, in: in}
	// help / version 不打开存储：dispatch 里的这两个分支不碰 c.store，
	// 存储不可用时它们照样能用。
	if len(argv) == 0 || !isStorelessVerb(argv[0]) {
		st, err := store.Open()
		if err != nil {
			fmt.Fprintf(errw, "错误: %v\n", err)
			return ExitFailure
		}
		c.store = st
	}
	code := c.dispatch(argv)
	if ow.failed() != nil && code == 0 {
		fmt.Fprintf(errw, "错误: 输出失败: %v\n", ow.failed())
		return ExitIOError
	}
	return code
}

type ctx struct {
	store *store.Store
	out   io.Writer
	errw  io.Writer
	in    io.Reader
	// noProject 表示当前目录不在 git 仓库里，--scope all 因此只查到了 global。
	noProject bool
	// verb 是当前动词，用于把修复命令拼回去（edit/rm）。
	verb string
}

// checkHelpArgs 拒绝 help 后面的位置参数与未知 flag。
// help 没有自己的选项，只有 -h/--help 两种写法。
func (c *ctx) checkHelpArgs(args []string) int {
	for _, a := range args {
		switch a {
		case "-h", "--help":
		default:
			return c.usage("help 不接受参数（收到了 %q）", a)
		}
	}
	return 0
}

func (c *ctx) dispatch(argv []string) int {
	if len(argv) == 0 {
		return c.runLs(nil, true)
	}
	switch argv[0] {
	case "help", "-h", "--help":
		// help 也按命令解析：位置参数与未知 flag 是用法错误（2），
		// 与 version / ls 的口径一致（此前 help 静默忽略，exit 0）。
		if code := c.checkHelpArgs(argv[1:]); code != 0 {
			return code
		}
		c.printHelp()
		return 0
	case "version", "-v", "--version":
		return c.runVersion(argv[1:])
	}
	if strings.HasPrefix(argv[0], "-") {
		return c.runLs(argv, true)
	}
	cmd, rest := argv[0], argv[1:]
	c.verb = cmd
	switch cmd {
	case "ls":
		return c.runLs(rest, false)
	case "cat":
		return c.runCat(rest)
	case "add":
		return c.runAdd(rest)
	case "edit":
		return c.runEdit(rest)
	case "rm":
		return c.runRm(rest)
	case "find":
		return c.runFind(rest)
	case "doctor":
		return c.runDoctor(rest)
	case "sync":
		return c.runSync(rest)
	case "clean":
		return c.runClean(rest)
	case "rules":
		return c.runRules(rest)
	case "skill":
		return c.runSkill(rest)
	case "write":
		return c.usage("write 已拆成两个动词：新建用 stele add，更新用 stele edit")
	default:
		return c.usage("未知命令 %q", cmd)
	}
}

// noteNoProject 在 --scope all 静默少查了 project 时给一行提示。
// 否则「没有这条记忆」看起来是完整结论，实际只是没查。
func (c *ctx) noteNoProject() {
	if c.noProject {
		fmt.Fprintln(c.errw, "注意: 当前目录不在 git 仓库内，只查了 global（project 作用域不可用）")
	}
}

func (c *ctx) fail(format string, a ...any) int {
	fmt.Fprintf(c.errw, "错误: %s\n", stderrSafe(fmt.Sprintf(format, a...)))
	return 1
}

func (c *ctx) usage(format string, a ...any) int {
	fmt.Fprintf(c.errw, "错误: %s\n", stderrSafe(fmt.Sprintf(format, a...)))
	fmt.Fprintln(c.errw, "用 stele help 查看用法")
	return 2
}

func (c *ctx) writeJSON(v any) int {
	data, err := json.Marshal(v)
	if err != nil {
		return c.fail("生成 JSON 失败: %v", err)
	}
	fmt.Fprintln(c.out, string(data))
	return 0
}

// scopesFor 把 --scope 解析成一个或多个作用域；all 在非仓库里只返回 global。
func (c *ctx) scopesFor(name string) ([]*store.Scope, error) {
	switch name {
	case "all":
		scopes := make([]*store.Scope, 0, 2)
		if project, err := c.store.ProjectScope(); err == nil {
			scopes = append(scopes, project)
		} else if errors.Is(err, store.ErrNoRepo) {
			c.noProject = true
		} else {
			return nil, err
		}
		return append(scopes, c.store.GlobalScope()), nil
	case "project":
		project, err := c.store.ProjectScope()
		if err != nil {
			if errors.Is(err, store.ErrNoRepo) {
				return nil, errNoRepo
			}
			return nil, err
		}
		return []*store.Scope{project}, nil
	case "global":
		return []*store.Scope{c.store.GlobalScope()}, nil
	default:
		return nil, errBadScope
	}
}

// singleScope 解析只允许一个作用域的写操作参数。
func (c *ctx) singleScope(name string) (*store.Scope, int) {
	if name == "all" {
		return nil, c.usage("写操作必须指定作用域：--scope project 或 --scope global（all 只用于读）")
	}
	scopes, err := c.scopesFor(name)
	if err != nil {
		if errors.Is(err, errBadScope) {
			return nil, c.usage("%v", err)
		}
		return nil, c.fail("%v", err)
	}
	return scopes[0], 0
}

func dayIndex(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// ageOf 按 mtime 给出 today / yesterday / N days ago。
func ageOf(t time.Time) string {
	days := dayIndex(time.Now()) - dayIndex(t)
	switch {
	case days <= 0:
		return "today"
	case days == 1:
		return "yesterday"
	default:
		return fmt.Sprintf("%d days ago", days)
	}
}

func formatScore(score float64) string {
	return fmt.Sprintf("%.2f", score)
}
