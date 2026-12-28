package cli

import "fmt"

func (c *ctx) printActions() {
	fmt.Fprint(c.out, `
可用动作:
  stele ls                            列出记忆（最近改过的在前）
  stele cat <id>                      读一条记忆，顺便拿到 etag
  stele add --title T --when W "正文"  新建一条记忆
  stele edit <id> --etag <e> "新正文"  更新一条记忆
  stele rm <id> --etag <e>            删除一条记忆
  stele find <关键词>                  检索记忆
  stele doctor                        只读体检，不改任何文件
  add / edit / rm 加 --dry-run         只预演将写入/改名/删除的文件与 etag，不动磁盘
  find 加 --stats                      文本末尾显示总数；配合 --json 返回 query/total/returned/limit/truncated/results
  ls 加 --limit N                      每个作用域最多显示 N 条；截断时 stderr 说明还有几条，默认全量
`)
}

func (c *ctx) printHelp() {
	fmt.Fprint(c.out, `stele - 跨 Agent 的纯 Markdown 记忆层

用法:
  stele                                   无参数等价于 stele ls --scope all，并附可用动作
  stele ls   [--scope all|project|global] [--limit N] [--json]
  stele cat  [--scope all] <id>... [--json]            一次最多 5 条
  stele add  --title <标题> [--when <触发条件> | --no-when]
           [--scope project] [--stdin] [--dry-run] [--json] [正文...]
  stele edit <id> [--scope project] --etag <etag>
           [--title <标题>] [--when <场景>] [--stdin] [--dry-run] [--json] [正文...]
  stele rm   <id> [--scope project] --etag <etag> [--dry-run] [--json]
  stele find <关键词...> [--scope all] [--limit 8] [--stats] [--json]
  stele doctor [--scope all] [--json]   # 只读体检；发现阻断问题时 exit 1（--json 同码）
  stele sync [--scope global] [--remote <url>] [--message <说明>] [--push] [--dry-run] [--json]
                                                              # 把 global 记忆同步到私有 git 仓库；--push --dry-run 会检查 origin
  stele clean [--scope all|project|global] [--dry-run] [--json] [--force]  # 清掉崩溃残留（默认 all；孤儿/内容有分歧的残留默认跳过）
  stele rules install|uninstall|status [--agents-file P] [--dry-run] [--json]
                                                              # 管理全局主档里的规则段（--dry-run 只属 install|uninstall）
  stele skill install|uninstall [--dry-run] [--json]          # 管理 Agent skill（内容随二进制内嵌）
  stele skill status [--json]
  stele version [--verbose] [--json]

作用域:
  all       project（若在 git 仓库内）+ global
  project   当前仓库共享的记忆（worktree 归到主仓库）
  global    跨项目记忆

存储:
  每条记忆就是一个 .md 文件，没有索引。目录里任何 *.md 都是一条记忆。
  frontmatter 只有两个字段：title（标题）、when（什么场景该想起它）；
  都可以省略，title 依次退化到 `+"`# 标题`"+` 与文件名，when 退化到首个非空非标题行。
  人写的自定义键原样保留，edit 只改它认识的键。

纪律:
  add 撞名会报错并给出当前 etag，改用 stele edit 更新，绝不覆盖。
  edit / rm 必须带 --etag：etag 缺失时错误信息会直接给出当前 etag。
  edit 未给的 --title / --when 继承原值，未给正文则正文不变。
  add / edit / rm 都支持 --dry-run：只校验并报告将写入/改名/删除的文件与 etag，
  不建目录、不取锁、不改文件；校验失败与权限不足照样报错（exit 1）。
  id 可带作用域前缀：project/<id> 或 global/<id>（跨作用域同名时必须显式）。
  多行正文用 --stdin（位置参数会按空格拼成一行）。

退出码:
  0 成功  1 运行错误  2 用法错误  3 输出失败（非 EPIPE 的写错误）
`)
}
