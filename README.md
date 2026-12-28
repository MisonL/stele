# stele

让多个 AI Agent 共用同一份 Markdown 记忆：**一个 CLI、一个 skill、一段规则**。不注册 hook，不接管客户端原生记忆，不往你的仓库里写文件。

名字取自竖石碑（stele）：古代把要长期生效的公共记录刻在石头上，谁都能看、谁都能拓。这套记忆就是这么干的——纯文本、人机共读、多个工具共用一份。

[![CI](https://img.shields.io/github/actions/workflow/status/MisonL/stele/ci.yml?branch=master&style=flat-square&label=CI&labelColor=0A0A0A)](https://github.com/MisonL/stele/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/MisonL/stele?style=flat-square&labelColor=0A0A0A)](https://github.com/MisonL/stele/releases/latest)
[![Go](https://img.shields.io/badge/Go-1.25%2B-2370E8?style=flat-square&labelColor=0A0A0A)](https://go.dev)
[![Deps](https://img.shields.io/badge/Deps-Stdlib%20Only-2BA676?style=flat-square&labelColor=0A0A0A)](#设计取舍)
[![Index](https://img.shields.io/badge/Index-None-F3ACF0?style=flat-square&labelColor=0A0A0A)](#没有一个索引文件)
[![License](https://img.shields.io/badge/License-MIT-0A0A0A?style=flat-square)](LICENSE)

```
$ stele ls
# project  ~/.stele/projects/demo-88e588b094
发版审批人  today  发版审批人 — 涉及生产发布或上线交接时触发

# global  ~/.stele/global
（暂无记忆）
```

## 没有一个索引文件

记忆就是 `~/.stele/` 下的 `.md`。**没有 `MEMORY.md`，没有清单，没有「重建索引」**。`stele ls` 每次现场扫目录渲染，你往目录里丢一个 `.md`，下一次 `ls` 它就在。

这条决定省掉的是真实故障，不是理论上的优雅：索引会与文件漂移、文件名带括号要转义、upsert 要去重、写文件成功而写索引失败会留下半截状态、手工添加的文件不重建就不出现。没有索引，这五类问题一个都不存在。

`ls` 要读一遍所有文件。实测（每条约 2KB，含进程启动）：10 条 20ms、50 条 30ms、200 条 70ms；单条扫描成本约 0.25ms。`cat`/`find` 本来就要读文件，不额外付费。

## 快速开始

不用装 Go——直接用 Release 里的预编译二进制（macOS / Linux / Windows，amd64 与 arm64 都有）。
下面以 macOS amd64 为例，换平台改文件名即可（`stele-darwin-arm64`、`stele-linux-amd64` 等）：

```sh
# 1. 下载产物与校验和（releases/latest/download 免 API、不会被限流）
curl -fsSLO https://github.com/MisonL/stele/releases/latest/download/stele-darwin-amd64
curl -fsSLO https://github.com/MisonL/stele/releases/latest/download/SHA256SUMS

# 2. 校验（macOS 用 shasum；Linux 换成 sha256sum -c -）
grep ' stele-darwin-amd64$' SHA256SUMS | shasum -a 256 -c -

# 3. 装二进制、装 skill、写规则段（skill 与规则块都内嵌在二进制里，不依赖别的）
mkdir -p ~/.local/bin
install -m 0755 stele-darwin-amd64 ~/.local/bin/stele
~/.local/bin/stele skill install        # skill 放到 ~/.agents/skills/stele，软链进已存在的 .claude/.codex
~/.local/bin/stele rules install        # 往 ~/.agents/AGENTS.md 插规则段，可重复执行

# 4. 验证（确保 ~/.local/bin 在 PATH 里）
stele version && stele doctor && stele ls
```

skill 的内容随二进制内嵌：`stele skill install` 把 `SKILL.md` 放到
`~/.agents/skills/stele/`，并给已存在的 `~/.claude/skills`、`~/.codex/skills`
建软链（Windows 上没有软链权限时退化为复制一份）。覆盖不是 stele 写的内容前会先留一份隐藏备份
`.stele-backup`；`uninstall` 只删自己写下的东西（标记 + 内容哈希对得上才删），
用户改过的、没标记的、指向别处的软链都保留并说明。`status` 只读报告装没装、是不是当前版本。

或者从源码构建（要 Go 1.25+）：

```sh
git clone https://github.com/MisonL/stele stele && cd stele
make                            # 构建带版本元数据的二进制
./install.sh --dry-run          # 先看要改什么
./install.sh                    # 装二进制、装 skill、插规则段
stele ls
```

规则段与 skill 的安装/卸载都由二进制自己完成（`stele rules ...`、`stele skill ...`），
不依赖宿主的 python3 或仓库文件；内容内嵌在二进制里，`install.sh` 只是壳。

**退出码是契约**（脚本可以放心依赖）：
`0` 成功；`1` 运行时失败（不存在、etag 不匹配、密钥被拦、doctor 阻断级、**读不动的记忆文件
导致结果有缺失**——`ls`/`find` 会把读不动的文件报到 stderr 并返回 1）；
`2` 用法错误（参数不对、歧义需显式作用域）；`3` 非 EPIPE 的输出写失败
（磁盘满等；`| head` 这类管道提前关闭走 SIGPIPE，退出码 141）。

`install.sh` 只做三件事：

1. 二进制放到 `~/.local/bin/stele`（`STELE_BIN_DIR` 可覆盖）
2. `stele skill install`：`SKILL.md` 放到 `~/.agents/skills/stele/`，软链进已存在的 `~/.claude/skills`、`~/.codex/skills`
3. 往 `~/.agents/AGENTS.md` 插入约 1KB 规则（`<!-- stele:start -->` 标记，可重复执行）

它**不**碰 `~/.claude.json`、`~/.claude/settings.json`、`~/.codex/config.toml`、`~/.codex/hooks.json`，也不碰任何 Git 仓库。`--uninstall` 还原规则段：有备份且主档未被手工改过时逐字节还原（比较时忽略空白行差异——只调整空行的编辑会被当成「没改过」按备份还原），否则内容等价移除。卸载不会新建 `.bak-stele`；移除后主档为空且没有安装前备份（即主档本来就是 stele 建的）时删掉文件，原本就存在的空主档会按备份保留。`install.sh --uninstall` 在找不到支持子命令的二进制、而规则段或 skill 确实还在时 exit 1（真没东西可卸是 0）。标记不完整、不止一组、顺序颠倒、主档只读、悬空软链这五种情况一律拒绝改写。

## 用法

| 命令 | 作用 |
|---|---|
| `stele` / `stele ls` | 列出记忆（最近改过的在前），裸 `stele` 附带动作提示；`--limit N` 每个作用域最多显示 N 条，截断时 stderr 说明还有几条，默认全量 |
| `stele cat <id>` | 读一条，顺便拿到 etag（一次最多 5 条）；报「不存在」时，如果这个 id 有孤儿改名残留（目标已不在）会点名它，并提示先 `mv` 回原名、用 `stele doctor` 看详情，别当成从没写过 |
| `stele add --title T (--when W \| --no-when) [--dry-run]` | 新建；`--when` 是触发条件（「涉及…时」），不需要就显式 `--no-when`；正文接位置参数或 `--stdin`；`--dry-run` 只校验并报告将写入的文件与 etag，不建目录、不落盘（校验失败照样 exit 1） |
| `stele edit <id> --etag E [--dry-run]` | 更新正文／`--title`／`--when`，只给什么就改什么；唯一作用域时自动定位；`--dry-run` 预演更新或改名（报告新文件名与 etag），不改文件 |
| `stele rm <id> --etag E [--dry-run]` | 删除（**不可撤销**：没有回收站；global 记忆若已 `sync` 过，内容仍留在同步仓库的历史里——删除本身会在下一次 `sync` 时提交。删前先 `stele cat` 看一眼）；`--dry-run` 只校验 etag 与权限并报告将删除的文件，不删文件 |
| `stele find <词>` | 检索（中文二元切分 + 英文标识符拆分）；默认最多 8 条，`--limit N` 改上限，被截断时 stderr 说明还剩几条；加 `--stats` 在文本末尾显示总数，配合 `--json` 返回 `{query,total,returned,limit,truncated,results}`（`total` 只数可读匹配，不含读不动的文件；`query` 是多个位置参数用单空格拼成的串；默认 JSON 仍是数组）；查询词以 `-` 开头时用 `--` 分隔（`stele find -- --push`），`add`/`edit` 的正文同理 |
| `stele doctor` | 只读体检。**阻断（exit 1）**：缺标题、超过 32KB、命中密钥、保留名、id 撞车、改名/原子写残留、改名中断且目标已丢失的残留（`orphan_trash`，可能是唯一副本）、非普通锁文件（`bad_lock`，软链/FIFO/设备/目录都会让取锁失败）；**提示级（不影响退出码）**：缺 when、偏大（8KB 起）、文件名不规范、when 不像触发条件、跨作用域同名、孤儿目录、读不动的文件与目录、目录权限过宽、目标还在但残留内容与它不同的改名残留（`diverged_trash`，可能是未合并的旧版本） |
| `stele sync` | 把 global 记忆提交到私有 git 仓库（`--push` 才推，提交前扫密钥；首次零文件也会建一个只含 `.gitignore` 的基线提交；`--dry-run` 可检查仓库/`origin` 配置，但网络与远端权限仍要真跑验证） |
| `stele clean` | 清掉崩溃/强杀留下的中间态文件（`.stele-trash-*`、`.stele-tmp-*`，默认 `--scope all`）；目录锁内只删这两种前缀的普通文件，`--dry-run` 只列。`--force` 才删两类保守跳过的改名残留：目标已不存在的（可能是唯一副本，先 `mv` 回去确认）与目标还在但内容不同的（可能是未合并的旧版本，先 `diff` 确认） |
| `stele skill install\|uninstall [--dry-run] [--json]`、`stele skill status [--json]` | 管理 Agent skill（内容随二进制内嵌；卸载只删自己写下的东西） |
| `stele rules install\|uninstall [--dry-run] [--agents-file P] [--json]`、`stele rules status [--agents-file P] [--json]` | 管理主档里的规则段；`--agents-file` 三个子命令都收，写操作要求绝对路径，主档目录不存在会先建好。`--json` 字段：`path`/`action`/`changed`/`dry_run`/`offset`/`backup`/`created_dir`/`warning`/`message`；`--dry-run` 只属于 `install|uninstall` |

`cat` 的正文原样输出（那是 Markdown 本身，转义会破坏格式）：控制字符只在标题、`when`、
文件名、列表与错误提示里转成 `\xNN`。

文件名 = `<slug(标题)>.md`：保留中英文与数字，其余转 `_`，最多 48 字；标题里没有可用
字符时落成 `note.md`。

`ls` 打印的 id 可以直接拿去 `cat`/`edit`/`rm`，带不带 `.md` 都认。文件名里有控制字符时
显示成 `\xNN` 转义形式（防终端注入），这个转义形式也能直接当 id 用（十六进制大小写都认）。
查找顺序是「先字面、再归一」：先按原样（带不带 `.md` 各试一次），再按去首尾空格、还原
`\xNN`、补 `.md` 的归一形式依次尝试；字面存在的怪名字（前导/尾随空格、字面反斜杠）优先
命中。归一形式内部顺序不保证，只保证「字面文件永远优先」。特例：目录里同时有 `x.md` 与
`x.md.md` 时，`ls` 显示的 `x.md` 指向 `x.md`；要读后一份得写 `x.md.md`。
id 还可以带作用域前缀：`stele cat global/foo`。project 和 global 出现同名条目时，
读会报歧义并列出两条，写必须显式指定——不会替你选，也不会改错对象。

真实输出：

```
$ stele add --title "发版审批人" --when "涉及生产发布或上线交接时触发" "本项目发版前必须由小周审批。"
已写入 project/发版审批人.md（etag 77db843f2479）

$ stele cat 发版审批人
# 发版审批人 (project/发版审批人)
etag: 77db843f2479 | age: today
when: 涉及生产发布或上线交接时触发

本项目发版前必须由小周审批。

$ stele find 审批
8.00  project/发版审批人  发版审批人 — 涉及生产发布或上线交接时触发
```

## 文件格式

```markdown
---
title: 发版审批人
when: 涉及生产发布或上线交接时触发
---

本项目每次发版前必须由小周审批，再执行 scripts/deploy.sh。
```

只有两个字段，都能省：`title` 退到首个 `# 标题`、再退到文件名；`when` 退到首个非空非标题行。
解析器是简化版 YAML：标量值后面的行尾 `#` 不当注释（`title: a # b` 的值就是 `a # b`，
`title: "x" # 注释` 也一样），块标量头支持 `|`/`>`。要和别的 YAML 工具互认，值里出现 `#`
（在开头或空白之后）就加引号。
`when` 写的是**什么场景该想起它**，不是内容摘要——字段名本身就在要求这件事。

`stele edit` 只改它认识的这两个键，你手写的其他 frontmatter 字段原样保留。

## 五个 harness

调研记录与证据在 `docs/research/`，结论表在 `docs/HARNESS.md`。

| harness | 规则入口 | skill | 投递方式 |
|---|---|---|---|
| Claude Code | `~/.claude/CLAUDE.md` → `@~/.agents/AGENTS.md` | 软链 `~/.agents/skills/stele` | 规则 + skill |
| Codex CLI | `~/.codex/AGENTS.md` → 软链同一份 | 软链 | 规则 + skill |
| dsh / dsh-tui | `~/.dsh/AGENTS.md` → 软链同一份，只读前 65536 字节 | 不支持 | 只投规则，靠前 |
| omp | `<repo-rules>` 全文注入同一份 | 原生读 `~/.agents/skills` | 规则 + skill |
| agy (Antigravity) | 自动发现 `AGENTS.md` / `GEMINI.md` | 未验证 | 规则 + skill |

三段文本是同一份真源，所以「五个 harness」在磁盘上是两条软链加一个 import，没有第二份副本。

**这三条入口要自己建**（`install.sh` 只写二进制、skill 与 `~/.agents/AGENTS.md`，
不新建也不修改别的 harness 的规则入口与配置文件——skill 软链另算；检测不到时它会在
输出里给出可直接粘贴的命令）：

```sh
mkdir -p ~/.codex ~/.dsh ~/.claude                      # 新机器上这些目录可能还不存在
ln -sfn ~/.agents/AGENTS.md ~/.codex/AGENTS.md          # Codex CLI
ln -sfn ~/.agents/AGENTS.md ~/.dsh/AGENTS.md            # dsh / dsh-tui
printf '@~/.agents/AGENTS.md\n' >> ~/.claude/CLAUDE.md  # Claude Code（已存在就编辑，别重复追加）
```

新机器上只装 `stele` 而不建这些入口时，Codex / dsh / Claude Code 读不到规则段
（dsh 又不支持 skill，等于对它完全不可见）。

## 设计取舍

**文件是真相，CLI 是渲染器。** 见上。

**`add` 与 `edit` 分开。** 一个动词带模式开关时，模型很容易用错（「更新」写成新建、或反之）。拆开以后每个动词只有一种语义：`add` 撞名直接报错并给出当前 etag，`edit` 必须带 etag。

**etag 不是并发设施。** 并发靠目录锁和原子写。etag 的作用是拦住「没读过就覆盖」，并让失败后的重试有确定依据。
拿错了作用域的 etag？写入被拒时 stele 会先诊断它属于谁，给出带作用域的修复命令，而不是让你误以为 etag 过期。

**密钥拦截没有逃生口。** 17 类高置信度凭证正则命中即拒，刻意不提供 `--allow-secret`：一个能被 prompt 诱导使用的开关等于没有防线。

**单二进制，纯标准库，无网络。** 冷启动：Linux 容器 7ms、macOS 约 15–20ms（同一台机器上 `/bin/echo` 的进程启动基线约 12ms）；所有数据都是 `~/.stele` 下的 Markdown。设计目标是 20ms 以内，`verify.sh` 的门禁放在 50ms——CI runner 更慢，按 20ms 卡会误报。

## 验收

```sh
make all          # 格式、vet、单测、竞态、覆盖率、lint、构建
make verify       # 九步仓库验收
make acceptance   # 隔离安装验收（假 HOME，不碰真实家目录）
make docker       # Linux 容器专项（大小写碰撞、并行写、权限）
```

`verify.sh` 九步：构建 → `go vet` → `go test -race` → 冷启动计时 → add/cat/edit/rm 往返 → etag 冲突拒绝 → 密钥拦截与删除 → 规则段插入/幂等/卸载逐字节还原 + 大前言时的「超出 dsh 预算」警告（走 Go 实现）→ skill 装/幂等/状态/卸载。全部在临时目录里跑。

验收脚本需要 `python3`（冷启动计时与取 JSON 字段用；macOS 自带，Linux 与 CI runner 一般自带）；缺了会直接告诉你，而不是跑到一半报一句看不懂的错。

贡献流程见 `CONTRIBUTING.md`；安全边界见 `SECURITY.md`；设计决定的来龙去脉见 `docs/adr/`。

## 回退

```sh
./install.sh --uninstall     # 删规则段（还原到原字节）、撤掉 stele 装的 skill
rm -rf ~/.stele                # 记忆在这里；要留档就先拷走
rm ~/.local/bin/stele
```

## 许可

MIT，见 [LICENSE](LICENSE)。
