# stele 设计

一个只做一件事的工具：让多个 Agent 共用同一份 **纯 Markdown 记忆**。

## 0. 一句话

文件就是真相，CLI 只是渲染器。

```
stele ls | stele cat F | stele add | stele edit F | stele rm F | stele find Q | stele doctor | stele sync | stele clean
```

## 1. 目标与非目标

**目标**

- 五个 harness 共用一份记忆：Claude Code、Codex、dsh/dsh-tui、omp、agy
  （各 harness 的投递方式、真机验证状态与置信度见 `docs/HARNESS.md`；agy 的 skill 支持尚未真机验证）。
- 安装 = 一个二进制 + 一个 `SKILL.md` + 一段全局规则。零配置文件生成。
  `SKILL.md` 与规则段都随二进制内嵌（ADR 0004、0007），安装链不依赖仓库。
- 冷启动 < 20ms，单文件二进制，纯标准库，无守护进程、无数据库、无网络。
  （设计目标 20ms；CI 的门禁放在 50ms——runner 更慢，按 20ms 卡会误报。）
- 人手可以直接往目录里丢 `.md`，不需要「重建索引」这种仪式。

**非目标**

- 不承诺与任何既有工具（SMem、Claude 原生记忆）的存储布局或 ID 兼容；只保留读兼容
  （`name`→`title`、`description`/`desc`→`when` 的键别名与未知键原样保留，见 ADR 0008）。
- 不做向量检索、embedding、自动摘要。
- 不做自动注入（那是 hook 的活，也是侵入的来源）。
- 不提供 MCP server（见 §6）。

## 2. 存储：没有索引

```
${STELE_HOME:-~/.stele}/
├── global/                 # 跨项目偏好
│   └── <slug>.md
└── projects/
    └── <repo-id>/          # 一个仓库一份
        └── <slug>.md
```

`repo-id` = `<主仓库目录名 slug>-<identity 的 sha256 前 10 位>`：目录名用 `store.dirSlug`
（只保留 `[a-z0-9]`、其余折成 `-`、强制小写；与 §10 里 `guard.Slug` 的标题文件名规则不同）。
identity 取归一化的
`remote.origin.url`（无 origin 时取主仓库真实路径，Windows 下路径小写）；worktree 归到主仓库，
因此同一仓库的多个 worktree 共享同一份 project 记忆。

**没有 `MEMORY.md`，没有索引文件，没有清单需要维护。** 目录里任何 `*.md` 就是一条记忆；`stele ls` 每次现场渲染。

这是 v0.2 相对 v0.1 最重要的决定，理由是可数的：

| 有索引 | 无索引 |
|---|---|
| 索引会与文件漂移，要 `doctor --fix` | 不可能漂移 |
| 文件名含括号要转义，否则解析错位 | 不存在解析 |
| upsert 去重、悬空链接、重复行 | 不存在 |
| 文件写成、索引写失败 → 部分成功 | 单文件原子写，要么成要么不成 |
| 手工加的文件不出现，要重建 | 放进去就出现 |

代价是 `ls` 要读一遍所有文件。实测 100 条 × 2KB 仍在 10ms 量级，且 `cat`/`find` 本来就要读。

## 3. 文件格式

```markdown
---
title: 发版审批人
when: 涉及生产发布或上线交接时触发
---

本项目每次发版前必须由小周审批，再执行 scripts/deploy.sh。

**Why:** 2026-11-23 起由小周接替。
**How to apply:** 准备交接单时固定填小周。
```

- 只有两个字段：`title`（标题）、`when`（**什么场景该想起它**，不是内容摘要）。
- 两个字段都可省略：`title` 退化到首个 `# 标题`，再退化到文件名；`when` 退化到首个非空非标题行（`desc` 只是兼容别名）。
- **其他 frontmatter 键原样保留**：`stele edit` 只改它认识的键，人写的自定义字段不会被抹掉。
- **支持的是简化 YAML，不是完整解析器**：值支持单引号/双引号/普通标量/块标量（`|`、`>`，
  含 chomping 与缩进指示符、块头注释），但不处理**标量值后面**的 `#` 注释——`title: a # b`
  的值就是 `a # b`（PyYAML 会读成 `a`），`title: #123` 的值是 `#123`（PyYAML 读成 null），
  引号标量后接注释（`title: "x" # 注释`）也一样把注释留在值里。写回时会加引号，内容不丢；
  要和别的 YAML 工具互认，值里出现 `#`（开头或空白后）就加引号。其他键的块标量连续行原样保留。
- 文件名 = `<slug(title)>.md`，保留中英文与数字，其余转 `_`，≤ 48 字；标题里没有任何可用字符（例如 `!!!`）时落成 `note.md`。
- **同名记忆视为重复**：`add` 报错并提示改用 `edit`（附带当前 etag），不静默产生两份。
  只有当「不同标题、同一个 slug」撞车（如 `a b` 与 `a/b`）时，才追加 `-2`、`-3`。

## 4. CLI

```
stele                                     # = stele ls --scope all，并附动作提示
stele ls   [--scope all|project|global] [--limit N] [--json]
stele cat  [--scope all] <id>... [--json]          # 一次最多 5 个
stele add  --title T (--when W | --no-when) [--scope project] [--stdin] [--dry-run] [--json] [正文...]
stele edit <id> [--scope project] --etag E [--title T] [--when W] [--stdin] [--dry-run] [--json] [正文...]
stele rm   <id> [--scope project] --etag E [--dry-run] [--json]
stele find <关键词...> [--scope all] [--limit 8] [--stats] [--json]   # 截断时 stderr 说明还剩几条；以 - 开头的词用 -- 分隔
stele doctor [--scope all] [--json]                # 阻断级问题 exit 1
stele sync [--scope global] [--remote <url>] [--message M] [--push] [--dry-run] [--json]
stele clean [--scope all|project|global] [--dry-run] [--json] [--force]   # 清崩溃残留；默认 all
stele rules install|uninstall [--dry-run] [--agents-file P] [--json]   # 写操作要求 P 是绝对路径；--dry-run 只属 install|uninstall
stele rules status [--agents-file P] [--json]
stele skill install|uninstall [--dry-run] [--json]
stele skill status [--json]
stele version [--verbose] [--json]
```

设计要点：

- **`add` 与 `edit` 分开**。v0.1 用一个 `write` 带模式开关，导致「按文档更新会失败」这类问题；拆开以后每个动词只有一种语义。
- **`add` 撞名直接报错**，提示改用 `stele edit`（附当前 etag），绝不静默覆盖。
- **`edit` 的元数据自动继承**：只给 `--etag` 和新正文也能改，`title`/`when` 保持原样；只给 `--when` 则只改触发条件、正文不动。
- **`rm` 必须带 etag**。
- **每个写入都能 `--dry-run`**（CONTRIBUTING 红线）：`add`/`edit`/`rm` 的 `--dry-run` 与真跑共用
  同一套校验顺序（建目录/取锁前置 → 软链 → etag → 合并/撞名 → 密钥扫描 → 落盘目录/替换障碍），
  只算不写：不建目录、不取锁、不收紧权限、不改名、不删文件；输出报告将写入/改名/删除的文件名、
  etag 与 `renamed`。目录/锁权限预检只看 POSIX 权限位（仅非 Windows、非 root 可信），并拒绝软链或
  非普通文件锁文件；**ACL 拒绝、只读卷、Windows ACL/文件占用，以及预检与真跑之间的并发变化无法在不尝试
  写入的前提下确认**。这些情况 dry-run 可能报「将写入/将删除」而真跑失败（真跑仍会如实 exit 1，
  不会假报成功）。`--json` 始终带 `dry_run` 布尔字段。
- `find` 默认 `--json` 仍是数组，兼容既有脚本；加 `--stats` 才返回对象
  `{query,total,returned,limit,truncated,results}`，空结果的 `results` 也是 `[]`。`total` 是实际匹配
  （得分大于 0）的可读条目数，不含读不动的文件（有读失败仍按既有契约 exit 1）；`query` 是位置参数
  用单个空格拼成的检索串。文本模式在结果后追加统计行；stderr 的截断提示保持不变。
- `ls` 按 mtime 倒序（最近的在前），每行 `ID  AGE  TITLE — DESC`。`--limit N` 按作用域分别截取
  前 N 条（默认全量）；文本与 `--json` 都在 stderr 说明被隐藏的条数，`--json` 仍返回数组，
  不因截断改形状。`--limit` 非正整数是用法错误。两个提示类命令的 `--limit` 统一原则是
  「每个输出分组最多 N 条」：`find` 只有一个合并结果列表，`ls` 每个作用域是一组，所以
  `ls --scope all --limit N` 最多显示 2N 条。`--json` 数组不含截断字段，脚本若要判断是否截断
  目前只能看 stderr；以后若需要稳定信号另加字段或子命令，不在 patch 中改默认数组形状。
- **退出码是契约**（ADR 0005）：0 成功；1 运行时失败（不存在、etag 不匹配、密钥被拦、
  `doctor` 发现阻断级问题、读不动的文件导致结果有缺失）；2 用法错误（参数、歧义、非法名）；
  3 输出失败（磁盘/配额满、写目标只读；不是 SIGPIPE）。`--json` 与文本模式同码。
- 全部命令支持 `--json`：`ls`/`cat`/`find` 返回数组（空结果是 `[]`，不是 `null`），
  `doctor` 返回 `{ok, issues}` 对象（`ok` 只是给程序看的同一份判断，退出码仍是 1），
  `clean`/`sync`/`rules`/`skill`/`version` 各返回一个对象；`version` 的 `--verbose`
  只影响文本模式（多打构建身份），`--json` 两者输出同一份字段。写操作的 JSON 带
  `action`（`add`/`edit`/`rm`）与 `dry_run`，消费方不必靠字段组合去猜是新建还是更新。
- `--json` 的字段名统一 snake_case（`dry_run`，不是 `dryRun`）；stdout 只放 JSON，
  进度、截断提示、读失败名单一律走 stderr。
- 参数以 `-` 开头时用 `--` 分隔（`stele find -- --push`、`stele add ... -- "正文以 - 开头"`）；
  `parseFlags` 认 `--` 之后全部当位置参数。

## 5. 作用域模型：同名即歧义

v0.2.1 引入的核心规则只有一条：

> **「同名条目跨作用域并存」是唯一需要消歧的状态；其它一切保持现状。**

为什么需要这条规则：`etag` 是纯内容哈希（sha256 前 12 位），语义是「内容版本」而非「对象版本」。
project 与 global 各有一条同名条目时，拿 global 的 etag 去写 project 的那条，
v0.2 会报「etag 不匹配」——看起来是 etag 过期，实际是**改错了对象**。
更糟的变体：两边内容相同 → etag 相同 → `edit --etag <它>` 会**零报错地改 project**。

落地方式：

- **id 可带作用域前缀**：`project/<id>`、`global/<id>`。`cat` 刚打印过的形式可以直接复制粘贴。
- **读**：`cat` 默认 `--scope all`；任一 id 在 ≥2 个作用域并存 → 报错并列出两条（含 etag 与 age），
  不静默选一个。无并存时 `stele cat foo` 零额外输入。
- **写**：`edit`/`rm` 未显式给作用域时**自动定位**——只在唯一作用域存在就直接改它（比强制 `--scope` 更省），
  多个作用域并存则报错要求显式，一个都没有则报不存在并列出候选。
- **etag 归属诊断**：写入被 etag 拒绝时，先查这个 etag 是不是属于另一作用域的同名条目；
  是则报「这个 etag 属于 global 的 X，不是 project 的」，并给出带作用域的修复命令；
  内容相同（etag 同时匹配多个作用域）则强制显式。
- **add 预防**：写入成功但另一作用域已有同名条目时，当场提示一次——歧义是在这里制造的，
  也应该在这里说，而不是等下次 `cat` 撞墙。
- **doctor 兜底**：`cross_scope_dup` 报告所有跨作用域同名（内容相同时建议删一份）；
  `bad_lock` 报告非普通 `.stele.lock`（阻断级），让真跑拒绝的软链/FIFO/设备/目录在写入前先可见；
  读不动的记忆文件（`unreadable`）与读不了的记忆目录（`dir_unreadable`）也要报出来——
  体检没覆盖到它们（密钥扫描同样扫不到），静默跳过等于假装扫过了；
  `id_collision` 报告大小写敏感文件系统上 `foo.md` 与 `foo.MD` 映射成同一 id 的静默遮蔽；
  记忆目录权限过宽（`dir_perm`，不是 0700）也报提示级；`add`/`edit`/`rm`/`sync` 这些写路径
  会把已存在的目录收紧回 0700（`store.PermIsPOSIX` 判断权限位是否可信）。

为什么不用别的方案：

- 读默认改 `--scope project`：非 git 目录全部失效，跨项目记忆不可达。否决。
- 写默认强制显式：每次多两个 token，模型更容易漏。否决。
- etag 携带作用域：破坏「etag = 内容哈希」的已承诺语义，且等价收益已由归属诊断拿到。否决。

## 6. 投递：为什么不要 MCP

Agent 已经有 shell。一条命令比一个 server 省：不用常驻、不用重启、不用维护 JSON-RPC，出错信息直接可读。

| 通道 | 职责 | 失效场景 |
|---|---|---|
| 全局规则段（~1KB） | 让 Agent **知道**有这个工具 | 文档超预算被截断 |
| `SKILL.md` | 教**怎么用** | 客户端不看 skills |
| CLI | 真正**执行** | 没有 shell |

三条都不改客户端行为：不注册 hook、不接管 `autoMemoryDirectory`、不往仓库写文件。

## 7. 各 harness 落点

（见 `docs/HARNESS.md`，含证据与置信度）

## 8. 安全

- 写盘前扫 17 类凭证正则，命中即拒，**无绕过开关**。
- 自动剥离 `<private>...</private>`。
- 文件名只允许单段 `*.md`（大小写不敏感地排除 `MEMORY.md` 之类保留名）；逐级 `Lstat` 拒绝软链文件写入（允许记忆目录本身是软链）。
- 文件名里不许有控制字符，也不许用 Windows 保留设备名（`NUL.md`、`CON.md`、`COM1.md`…，
  按第一个点判断，所以 `NUL.tar.gz.md` 也不行）：前者会把终端搅乱，后者拿到 Windows 上
  根本用不了。写路径直接拒绝（用法错误）。**读路径允许**已经存在的这类文件——拒读会让
  记忆既读不到也删不掉，更会让密钥扫描静默跳过它们；`doctor` 把它们报成 `bad_name`
  提示级。`ls` 看不见的文件（`.stele-trash-*` 这类中间态）则读不到。
- 打印到终端前把控制字符转成 `\xNN`：文件名与标题都是用户写的内容，不能让它们
  带着 ANSI 序列进终端。
- 权限：目录 `0700`，文件 `0600`；原子写（临时文件 + `fsync` + `rename`）。
- `add` 在目录锁内完成「查重名 → 落盘」，并发不会产生两个同名文件。
- **假定本地文件系统**：`flock` 在 NFS/SMB 上语义不可靠；把 `~/.stele` 放到网络家目录时，
  并发保护会退化（读取不受影响）。`doctor` 会发现改名与原子写残留（`.stele-trash-*` / `.stele-tmp-*`），
  但不会修复它（doctor 只读；清理走 `stele clean`，它在目录锁内只删这两种前缀的普通文件）。
  锁文件也不是漏网项：`.stele.lock` 为软链、FIFO、设备或目录时，`doctor` 报阻断级 `bad_lock`。
  doctor 用 `Lstat` 做只读识别；dry-run 同样拒绝非普通锁文件；真跑通过不跟随软链打开并用 `fstat`
  核对类型。真跑与 dry-run 的拒绝错误都指向 `stele doctor` 输出的按类型修复命令。三条路径口径一致，
  机制随平台而别。
  例外有三类，`clean` 默认都跳过（`--force` 才删）：
  - `<X>` 已不存在的孤儿残留：改名先移走旧文件再写新文件，这中间崩溃时它就是该记忆
    唯一的一份内容——跳过并提示先 `mv` 回原文件名确认，`doctor` 报 `orphan_trash` 阻断级。
  - `<X>` 回来了但残留内容与它不同（逐字节比较）：崩溃后用户可能又写了一条同名记忆，
    残留里是未合并的旧版本——跳过并提示先 `diff` 确认，`doctor` 报 `diverged_trash` 提示级。
  - 读不出残留/目标内容或认不出原名（权限、异常形态）：判不了等不等，按「不确定」处理，
    同样跳过（`--json` 的 `skipped[].reason` 为 `unreadable`）。
- **读侧不静默**：`cat`/`edit`/`rm` 报「不存在」时，如果这个 id 有**孤儿态**的改名残留
  （目标已不在），消息里点名它，并只给安全动作：`stele doctor` 看详情、把残留 `mv` 回原文件名。
  只认孤儿态——目标还在的残留（diverged）那条记忆并没有丢，不该被说成「唯一的一份内容」；
  也**不**在这条消息里出现 `clean --force`（那等于教用户删掉唯一副本），清理交给 `clean`/doctor
  自己的保守口径。每个作用域至多点一份，其余计数并指向 `doctor`。提示拼在既有缺失消息尾部
  走 stderr，`--json` 的 stdout 结构与退出码都不变——多知道一条线索，不该以破坏契约换。
- 已知限制：`Read` 回显的文件名取自用户输入而非磁盘真实名（大小写不敏感文件系统上
  `cat FOO` 回显 `FOO` 而真实文件是 `foo`）；危害仅限显示，`doctor` 的 `id_collision`
  检查能发现真正的遮蔽冲突。
- Windows：锁用 `LockFileEx`（排他、阻塞等待，语义对齐 flock）。`LockFileEx` 对
  同一进程重复锁同一区间直接返回成功，所以另加了一层进程内互斥——两层都拿满才
  和 unix 的 `flock` 行为一致。CI 在 `windows-latest` 上跑编译、`go vet` 与**全量**
  单元测试（`go test ./...`）；lint 也在 linux 上以 `GOOS=windows` 跑一遍，否则
  windows 专属文件不参与分析。
- Windows 上的原子替换（`internal/atomicfile`）：`MoveFileEx` 在目标被别的进程
  占用时会失败（目标需要以 `FILE_SHARE_DELETE` 打开），`Replace` 对
  `ERROR_ACCESS_DENIED` / `ERROR_SHARING_VIOLATION` 做 20/40/80/160/320ms 的退避重试
  （最多 6 次尝试、约 620ms）；持续占用仍然报错，不静默吞掉。目标带只读属性时
  必然失败，直接给出「带只读属性」的原因，不做无谓重试。已知差异：unix 上覆盖
  只读文件（目录可写）是成功的，Windows 上不行。
- 已知限制：Windows 上的文件权限位（`0600`/`0700`）沿用 Go 的 chmod 语义，不映射到
  Windows ACL——测试里这些断言按平台跳过；软链需要开发者模式或管理员，没有时
  `stele skill install` 退化为复制并说明。

## 9. 同步与备份

`~/.stele/global/` 是普通的 Markdown 目录，可以用 git 做多机同步或备份。`stele sync` 把它包了一层：

```
stele sync [--remote <url>] [--push] [--message M] [--dry-run]
```

- 只同步 `global` 作用域。project 记忆属于具体仓库，不进个人同步仓库。
- 首次运行会 `git init` 并写 `.gitignore`（忽略 `.stele.lock`、`.stele-tmp-*`、`.stele-trash-*`——
  与实现里真正产生的临时文件前缀一致）。即使还没有任何记忆，也会创建一个只含 `.gitignore` 的
  基线提交：没有 HEAD 时首次 `--push` 无法建立远端跟踪分支；之后无变更不再提交。该边界由 sync
  回归测试锁定。
- **提交前对全部文件做密钥扫描**：CLI 写入已经拦过，但人手改的文件绕过了那条路。
  命中就整体拒绝并列出文件与规则名（不回显原文），不产生半个提交。
- `--push` 才推送，且永不 force；首次推送会自动 `--set-upstream`。
- sync 的全部 git 子命令（`git init` 自身除外）都显式使用 `--git-dir=<global>/.git` 与
  `--work-tree=<global>`，且调用方不能在子命令前自带 `--git-dir`/`--work-tree`/`-C`/`--namespace`
  等全局选项；真跑和 `--dry-run` 在写 `.gitignore` 前先检查已有 `.git` 是否可用。缺 `.git` 才初始化，
  存在但无效时直接报错，避免 git 的向上发现机制落到祖先仓库。前提是 global `.git` 为自包含目录仓库，
  gitfile/bare 等特殊布局不保证；校验失败时 fail closed，不会写入。
- `--push --dry-run` 会只读检查仓库是否已有 `origin`：未显式传 `--remote`，且 global 仓库或
  `origin` 不存在时直接 exit 1，不再承诺「将推送」；无论是否显式传 `--remote`，仓库存在但不可用
  都报仓库检查失败，不误指「缺 remote」。网络连通性、远端权限与 URL 有效性仍要真跑才能验证；
  dry-run 的结果只反映检查时刻的本地状态（不取锁，检查与真跑之间仓库可能变化）。真跑 `--push`
  若仓库没有 `origin` 且未传 `--remote`，仍会先完成本地提交、在 push 阶段报错；本地提交保留，
  补配 remote 后重跑可推送。
- 仓库里只有 `.md` 与 `.gitignore`：没有隐藏状态，也没有需要维护的索引。
- 真跑在 global 目录锁内串行（与 `add`/`edit`/`rm` 同一把锁）：并发 sync 不会在首次
  `git init` 时互撞，扫描清单与提交内容来自同一份快照；网络推送前先放锁，写记忆不会被
  一次 push 卡住。`--dry-run` 不取锁，也不建目录。锁与临时文件的忽略项除了写进
  `.gitignore`（不存在或是已知旧版时），还会补进 `.git/info/exclude`——用户自定义
  `.gitignore` 时锁文件也不会显示成未跟踪（只影响本克隆，不进提交）。
- 已跟踪的记忆被删或改名后，下一次 `sync` 会把删除（旧路径）一并提交：只对「已跟踪
  且磁盘上不存在」的 `.md` 做 `git rm --cached`，用户暂存区里的其它内容不动。
- 同步范围与 `ls` 同口径：顶层 `.md`、非保留名（`MEMORY.md` 之类不算记忆）、
  普通文件（软链不扫描也不提交）。

`project` 作用域如果也要同步，做法是它本来就在 `~/.stele/projects/<repo-id>/` 下，
按需对单个项目目录 `git init` 即可——`stele` 不替你做这个决定。

## 10. id 的两种写法

`add` 用标题生成文件名：Unicode 字母（含中文）与数字、`_` 保留，其余字符一律换成 `_`，
去掉首尾的 `_`，最多 48 字符（`guard.Slug`）。所以标题「带 空格 标题」落盘为
`带_空格_标题.md`，而 `ls` 打印的 id 就是文件名。

用户和模型手里拿到的往往是**标题原文**，不是文件名。两种都要能命中：

- 精确文件名优先（`带_空格_标题`）
- 找不到时按标题 slug 再试一次（`带 空格 标题` → `带_空格_标题.md`）
- id 的候选顺序是「先字面（带不带 `.md`），再归一（去首尾空格 / 还原 `\xNN` / 补
  `.md`）」：字面存在的文件永远优先，不会被转义解码顶掉；归一形式内部顺序不保证。
  `ls` 打印的形状（含前导空格、`x.md.md`、字面反斜杠）都能回读。特例：同时存在
  `x.md` 与 `x.md.md` 时，`ls` 显示的 `x.md` 指向 `x.md`，后一份要写 `x.md.md`。

`cat`/`edit`/`rm` 三条路径口径一致。这不是宽容，是修补一个真实的坑：
第一次装机后第一条记忆就用标题原文 `cat`，结果「记忆不存在」——而 `ls` 里明明列着它。

## 11. 验收

`verify.sh` 九步：构建 → `go vet` → `go test -race` → 冷启动 → add/cat/edit/rm 往返 → etag 冲突 → 密钥拦截 → 规则段插入/幂等/卸载逐字节还原 + 预算外警告 → skill 往返。全部在临时目录里跑。

`tests/acceptance.sh` 做隔离安装验收：在临时 HOME 里跑 `install.sh`，验证规则段注入位置
（< 65536 字节）、skill 软链、`omp render-system` 的真实系统提示里同时出现规则与技能、
卸载后主档逐字节还原，并在前后比对真实 `~/.agents/AGENTS.md` 的哈希确认零改动。

`tests/versioning.sh` 端到端验证版本体系（`bump.sh` / `release-notes.sh` / `changelog-audit` /
`check-release-version.sh` 的三段式版本号、CHANGELOG 与 tag 三方一致）；`scripts/changelog-audit.sh`
在发版门禁里跑。CI 三平台都跑全量测试（linux 与 macos 带 `-race`，另有 `verify.sh` 与隔离安装验收）；
`go vet` 在 linux 的 lint job（`make fmt-check vet`）与 windows 的构建 job 上显式跑，
macos job 不单独跑 vet。release 工作流在 tag 上构建 6 平台产物与 `SHA256SUMS`。

`tests/docker/run.sh` 把上面两套放进 Linux 容器再跑一遍（只读挂载仓库，测试在容器内副本里做）。
容器补上 macOS/APFS 测不到的语义：`foo.md` 与 `foo.MD` 的 ID 碰撞（case-sensitive 文件系统上真实存在）、
20 路并发 `add`、同标题并发只成功一个、`flock` 行为、权限 600/700、软链文件跳过、孤儿目录报告。

## 12. 未决与待验证

诚实记录「提过但没做」「做了但没验」「故意不做」三类，避免把它们混成「已完成」：

- **写入率/采用率实测：读取侧成本 n=1，写入率仍无数据**：ADR 0002 写过「写入率要靠实测，不能假设」。2026-12-29
  做了一次读取侧受控观察（n=1）：默认规则会让 agent 跑全量 `stele ls`，global 199 条时一次
  开工就进入 203 行；据此由 ADR 0010 把规则段和 skill 开工入口改为 `--limit 20`。写入率仍是
  0 自动数据，长期采用率和是否漏掉旧相关记忆也还没有；机制上 stele 不记录调用（无 hook、无守护
  进程），要继续靠人工观察取样，不做遥测。采用与新鲜度的边界、证据和后续优化顺序见 ADR 0009、
  ADR 0010 与 `docs/research/adoption.md`。
- **agy 的 skill 支持（未验证）**：本机未安装 agy，`docs/HARNESS.md` 标为低置信度；
  规则段靠它自动发现 `AGENTS.md`/`GEMINI.md`，skill 落点未实测。
- **`rm` 是硬删除（取舍）**：只有 etag 保护，没有回收站；删错只能靠 git（`sync`）或备份恢复。
- **预发布版本不支持（取舍）**：release 工作流第一步拒绝 `v0.6.0-rc.1` 这类 tag；要支持需同时改
  `bump.sh`/`release-notes.sh`/`check-release-version.sh` 与 `changelog-audit`，见 ADR 0006。
- **Windows 真机未手测**：CI 跑编译、`go vet` 与全量测试，权限位与软链语义有平台差异
  （见 §8），但没有人真的在 Windows 上跑完整装机流程。
- **`clean` 对 `diverged` 按逐字节比较（取舍）**：内容等价但格式不同（如重新 `add` 后未知键被
  规范化）也会被判 diverged，默认留下提示级 doctor 项，需 `--force` 收尾。方向保守。
