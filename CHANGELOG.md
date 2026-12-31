# Changelog

## [Unreleased]

## [0.8.1] - 2026-12-31

### Changed

- `stele rules install` 写入的默认规则段把开工入口改为 `stele ls --limit 20`，并补了
  `stele find <关键词>` 兜底；减少长记忆库的全量 `ls` 成本，同时保持 CLI 的 `stele ls` 默认全量，
  既有脚本不受影响。
- 内嵌 `SKILL.md` 同步改为开工先跑 `stele ls --limit 20`，统一裸 `stele` 为
  `stele ls --scope all`，命令表改为 `--limit N`（通常 20）。已有主档和 skill 需要分别重跑
  `stele rules install`、`stele skill install` 才会更新；可用 `stele rules install --dry-run` 和
  `stele skill status` 自查是否仍是旧内容。

## [0.8.0] - 2026-12-28

### Added

- `stele ls` 新增 `--limit N`：每个作用域最多显示 N 条，默认仍返回全量。截断时在 stderr 说明
  每个作用域还有多少条未显示；`--json` 仍返回数组，调用方无需换形状。非正整数是用法错误。

## [0.7.1] - 2026-12-28

### Fixed

- `stele sync --push --dry-run` 不再在缺少 `origin` 时假报「将推送」。未显式传 `--remote` 时，
  dry-run 会只读检查 global git 仓库是否已配置 `origin`，缺失则 exit 1；网络连通性与远端权限
  仍需真跑验证。
- sync 的 git 调用显式钉住 `global/.git` 与 work-tree，并在写 `.gitignore` 前校验已有仓库。
  无效或被悬空软链占据的 `global/.git` 不再可能被 git 向上发现并提交/推送到祖先仓库。

## [0.7.0] - 2026-12-28

### Added

- `stele find` 新增 `--stats`：文本模式在结果后显示总数；配合 `--json` 返回包含
  `query`、`total`、`returned`、`limit`、`truncated`、`results` 的对象。默认 `--json` 仍保持数组形状，
  既有脚本不受影响；stderr 的截断说明也保持不变。

## [0.6.2] - 2026-12-27

### Fixed

- 锁文件被拒绝时，真跑与 `--dry-run` 的错误都会提示运行 `stele doctor` 查看具体修复命令。
  Unix 在 `O_NOFOLLOW` 打开阶段（如 ELOOP）或 `fstat` 类型核对失败时、Windows 在打开失败、
  重解析点/目录属性检查或 `fstat` 类型核对失败时都会补这条指引；原始错误链保留，权限不足或
  父目录缺失仍返回原错误，不误指向 doctor。

### Security

- CI、nightly fuzz 与 release 工作流里的 GitHub Actions 改为固定到完整 commit SHA，并在注释里标出
  对应版本；checkout 同时显式 `persist-credentials: false`。major tag 可被重新指向，SHA 固定后
  tag 重指不会再把构建或发版引到替换后的 Action。Action 升级需人工核对 tag/SHA 后再改 pin。
- nightly fuzz 的 `workflow_dispatch` 输入先写入 `env:`，再由 `run:` 引用变量；工作流第一步用
  bash 校验只接受 `s`/`m` 且每目标不超过 240 秒，失败时只回显 `%q` 转义后的值，Makefile 的
  `-fuzztime` 参数也加引号，避免外部输入改变 shell 命令结构。该校验不依赖 GitHub 的 input schema，由工作流第一步显式完成。

## [0.6.1] - 2026-12-24

### Added

- `stele doctor` 会检查 `.stele.lock` 本身是否为常规文件。软链、FIFO、设备、目录，或无法
  `Lstat` 的锁路径均报阻断级 `bad_lock`，说明所有写入会拒绝取锁；普通文件锁不报错。
  检查使用 `Lstat`，所以指向普通文件的软链也不会被误判为健康；修复提示按当前平台给出带引号的
  `rm`/`rmdir` 或 `del`/`rmdir` 命令。

## [0.6.0] - 2026-12-23

### Added

- `add` / `edit` / `rm` 支持 `--dry-run`：按真跑的校验顺序预演并报告将写入/改名/删除的
  文件、etag 与 `renamed`/`deleted`，但不建目录、不取锁、不收紧权限、不改名、不删文件。
  撞名、密钥扫描、etag 缺失/不匹配、非法标题、软链与不可写目录/锁文件照样报错
  （退出码与真跑一致，失败时不留下任何目录或锁）；`--json` 始终带 `dry_run` 布尔字段，
  文本用「将写入/将更新/将重命名/将删除 …（dry-run，未写入/未删除）」表述。共享的权限
  预检抽到 `internal/perm`，`rules` 与写入 dry-run 共用同一套判断。

### Security

- 锁文件 `.stele.lock` 改为不跟随软链打开：unix 用 `O_NOFOLLOW`、Windows 用
  `FILE_FLAG_OPEN_REPARSE_POINT` 并核对句柄属性，`--dry-run` 预检同样用 `Lstat` 拒绝
  非普通文件（软链、FIFO、设备、目录）；真跑与预检都不再接受非普通锁文件，避免悬空软链把锁文件建到记忆目录外。

## [0.5.9] - 2026-12-23

### Added

- 「记忆不存在」现在会说清线索：`cat`/`edit`/`rm` 报缺失时，如果这个 id 在目录里有**孤儿**
  改名残留（`.stele-trash-<id>.md` 及其 `.N` 变体，目标文件已不在），提示里点名它并只给安全动作：
  `stele doctor` 看详情、把它 `mv` 回原文件名（不在这条消息里出现 `clean --force`——那等于教用户
  删掉唯一副本）。只认孤儿态，目标还在的 diverged 残留不声称「唯一一份」；带作用域前缀的 id
  （`global/<id>`）同样生效；每个作用域至多点一份，其余计数并指向 `doctor`。提示拼在既有缺失消息
  尾部走 stderr，`--json` 的 stdout 结构与退出码不变（新 `store.Scope.OrphanTrashFor` 只做只读
  列举，读目录失败按「没有残留」处理）。

### Fixed

- 设计文档与实现对齐，并补上两处原规划遗留：`DESIGN.md` 的 CLI 概览补 `sync`/`clean`/`doctor --json`/
  `version --verbose`，JSON 返回形状与「退出码是契约（ADR 0005）」写全，§1 修正「见 §5」为「见 §6」、
  写明五个 harness 的验证状态指向 `docs/HARNESS.md`，§2 补 `repo-id` 组成，§10 修正 slug 规则措辞，
  §11 补 `tests/versioning.sh` 与 CI 矩阵；新增 ADR 0008 记录 v0.2 的兼容性转向（读旧格式、不承诺
  布局与 ID）；新增 §12「未决与待验证」，把写入率未实测、agy 未验证、`find --json` 无 total、
  `rm` 硬删、预发布不支持、Windows 真机未手测等逐条登记。

## [0.5.8] - 2026-12-21

### Fixed

- `stele find` 用 `--limit` 截断时没有任何提示：结果里少了条目，用户和脚本都看不出
  是「只有这么多」还是「被截掉了」。现在截断时往 stderr 打一行「还有 N 条匹配未显示
  （用 --limit M 查看全部）」，`--json` 的 stdout 仍是纯数组（形状不变）。
- 文档补一句参数分隔符：查询词/正文以 `-` 开头时用 `--`（`stele find -- --push`、
  `stele add --title X -- "sync --push 失败时…"`）——`parseFlags` 本来就支持，只是没写。

## [0.5.7] - 2026-12-20

### Fixed

- 文档补一句「frontmatter 是简化 YAML」：标量值后面的 `#` 不当注释（`title: a # b` 的值
  就是 `a # b`，PyYAML 会读成 `a`；`title: #123` 的值是 `#123`，PyYAML 读成 null），写回
  会加引号、内容不丢；要和别的 YAML 工具互认，值里出现 `#`（开头或空白后）就加引号。
- `stele sync --push` 在「没有新变更」时直接报「无需同步」并 exit 0，即使上一次 push 失败、
  本地还有未推送的提交——远端会安静地缺这些记忆，而每次重跑都报成功。现在早退前先看
  `@{upstream}..HEAD`：有未推送提交（或还没有上游）就继续推送，输出说明补推了几个提交。
  补推范围是**整个分支**的未推送提交（含用户手工 git commit 进该仓库的），不是只限 stele
  自己提交的那些；`--push` 是显式动作、永不 force。
- `stele clean` 会删掉「改名崩溃后重新写过同名记忆」场景里的旧版本：用户重新 `add`
  一条同名但内容不同的记忆后，`.stele-trash-<X>` 的目标文件又存在了，孤儿判据失效，
  `clean` 把它当普通残留删掉，旧内容无提示消失。现在 trash 残留分四种：目标是目录/软链
  或不存在（孤儿）、目标在但内容不同（`diverged`）、读不出残留/目标内容或认不出原名
  （`unreadable`）、内容相同（可安全删）。前三类默认跳过（`--json` 的 `skipped[].reason`
  分别为 `orphan`/`diverged`/`unreadable`，doctor 对后两类报提示级 `diverged_trash`），
  `--force` 才删。

## [0.5.6] - 2026-12-20

### Fixed

- 读路径会被 YAML 块标量骗到：`title: >` 的标题被读成字面 `>`，`edit` 写回后留下
  悬空的续行；`title: |2` 这类带缩进指示符的写法更糟——续行被当成顶层键，写回后直接
  产出非法 YAML。块标量头现在按 YAML 规则识别（`|`/`>` + 可选 chomping/缩进指示符），
  续行折叠进该键的值（`>` 折空格、`|` 保留换行），写回时认识的键整体重写成合法形式；
  不认识的键（如 `notes: |`）连同续行原样保留，续行里的 `when:` 也不会被当成真键。
- 正文里只要出现字面的 `<private>` 字样（哪怕没有闭合标签）就会静默折叠连续空行：
  现在只有真的剔除掉至少一个 `<private>…</private>` 区块时才折叠，没剔除就一个字节不动。
- README 的 `cat` 输出示例写成 `# 发版审批人 (project/发版审批人.md)`，实际头部不带 `.md`
  （`ls`/`find`/`add` 都用去后缀的 id）；示例改成与实现一致。
- YAML 块标量头后面跟注释（`title: | # 备注`）是合法 YAML，但解析时整段被当成值
  （标题变成 `| # 备注`），`edit` 后续行留在原地变成孤儿、直接产出非法 YAML。现在识别
  块标量头时先剥掉行尾注释，续行照常折叠/写回。
- `scripts/bump.sh` 的用法注释宣传「`--set` 用于预发布等特殊场景」，但 `bump.sh` 与
  `release-notes.sh` 都只认三段式数字；`release` 工作流由 `v*` 触发，真打
  `v0.6.0-rc.1` 会先卡在 `make release-check` 或在「提取发布说明」一步失败。现在注释与
  ADR 0006 明确写「预发布暂不支持」，`release` 工作流新增独立步骤（抽成
  `scripts/check-release-version.sh`，`tests/versioning.sh` 有覆盖）在编译前拒绝非三段式
  tag，报错指向 ADR；`bump.sh` 的报错同样补上 ADR 指引。

## [0.5.5] - 2026-12-20

### Fixed

- README/HARNESS 把「五个 harness 共用一份主档」写得像安装产物，但 `install.sh` 只写二进制、
  skill 与 `~/.agents/AGENTS.md`，从不创建 `~/.codex/AGENTS.md`、`~/.dsh/AGENTS.md` 两条软链
  与 `~/.claude/CLAUDE.md` 的 `@import`——新机器上 Codex/dsh/Claude Code 实际读不到规则，
  而验收脚本自己造出入口再断言「就绪」，把这个缺口盖住了。现在 README/HARNESS 明确写「入口
  要自己建」并给出命令；`install.sh` 的检测看「真读得到规则段」（软链指错、复制了旧主档、
  注释掉的 @import 都算缺）并打印带 `mkdir -p`、路径加引号的可粘贴命令；`tests/acceptance.sh`
  第 2 步断言具体提示且没有自动创建，第 4 步把三条入口都造出来再验证解析。
- `stele clean` 会删掉「改名崩溃后唯一的一份记忆」：改名先把旧文件移成
  `.stele-trash-<X>`、再写新文件；在这两步之间被强杀/断电时，trash 就是该记忆唯一
  的一份内容。此前 `ls` 看不见它、`doctor` 说「确认无正在进行的写入后可删」、
  `clean` 直接删掉并 exit 0。现在 `clean` 默认跳过「目标 `<X>` 已不存在」的 trash
  残留并在输出/`--json` 的 `skipped` 里点名（`--force` 才删），`doctor` 报
  `orphan_trash` 阻断级，提示先 `mv` 回原文件名确认。
- `stele clean` 的失败态报告不实：删除失败时 stdout 仍打印「没有残留文件」（文件还在），
  `--dry-run` 说「将删除」而真跑因权限失败。现在失败时只说错误，`--dry-run` 在目录
  不可写时提前提示；目录根本不存在（fresh `STELE_HOME`）时不再误报「不可写」（真跑
  对不存在的目录什么都不做，提示 chmod 一条不存在的路径是假话）。
- `stele clean` 的孤儿判定只把「普通文件」当目标回来了：同名目录或软链说明这份记忆
  并没有回来（记忆只能是普通 `<slug>.md`，写路径也拒绝软链），按孤儿跳过。
- `stele sync` 把记忆文件名原样当 git pathspec：名为 `*.md` 的记忆会让 `git add -- '*.md'`
  跨目录递归匹配（`*` 能匹配 `/`），把子目录里从未被密钥扫描的文件带进提交，直接绕过
  「只提交扫描清单」的承诺；`:(icase)…` / `:(top)…` 这类 magic 前缀会让 sync 直接失败，
  `a?b.md`、`a[1].md` 会按 glob 展开出别的顶层名字。git 子进程现在带
  `GIT_LITERAL_PATHSPECS=1`，清单按字面传给 git（用户的同名变量先剔掉）。
- `stele sync` 的 git 子进程补剔 `GIT_CONFIG_GLOBAL` / `GIT_CONFIG_SYSTEM`：它们能把
  `core.hooksPath` 指到外部目录，让 sync 的 commit 执行别人的钩子（与已剔除的
  `GIT_CONFIG_COUNT` / `GIT_CONFIG_PARAMETERS` 是同一类注入）。
- 「备份在且主档未被手工改过」时不一定逐字节还原：插入与移除对分隔空行的处理并不
  严格互逆（移除在「两侧都有内容」时会多留一个空行），而 `restoreFromBackup` 只折叠
  连续空行，于是第一个二级标题紧跟在正文/列表/代码块后、或文件没有尾随换行的主档
  会静默降级成「内容等价移除」，永久多出一个空行。现在比较时忽略所有空白行差异，
  这些形态都能按备份逐字节还原。
- `stele rules install|uninstall --dry-run --json` 与真跑同形：没有 `dry_run` 字段，
  `action`/`changed` 也按「已经改了」报，脚本只能靠中文 `message` 里有没有
  `[dry-run]` 判断。现在 `Result` 带 `dry_run`（与 skill/clean/sync 一致）。
- 规则段可能落在 dsh 只读的 65536 字节预算之外（或被 65536 截断成没有结束标记的半截），
  安装却没有任何提示，`install.sh` 还无条件宣称「位置在文件前部」。现在 `rules install`
  按「起始 + 块长」判断：完全在外报「看不到」，跨过预算报「只能看到前 N 字节的半截规则」，
  警告送 stderr（`--json` 里是 `warning`），`--dry-run` 同样带警告；`install.sh` 用
  `rules status --json` 的实际偏移说真话（纯 POSIX `sed` 解析，不引入 python3 宿主依赖）；
  `verify.sh` 补了「大前言」形态的断言。
- `ls` 打印的 id 不总能拿去 `cat`/`edit`/`rm`：三处各自做有损归一——`normalizeID` 先
  `TrimSpace`（吃掉前导/尾随空格）、`unescapeID` 无条件反转义（字面 `a\x41.md` 被当成
  `aA.md`）、`Entry.ID()` 去掉最后一个扩展名（`x.md.md` 显示成 `x.md`）。这些文件在
  CLI 里不可达，`doctor` 却对前导空格说「不影响读取」。现在先按字面（带不带 `.md`）再按
  归一形式（去首尾空格 / 还原 `\xNN` / 补 `.md`）依次尝试，字面文件优先；读路径也允许
  unix 上的反斜杠文件名（Windows 仍拒，那里它是路径分隔符）。已知例外：同时存在
  `x.md` 与 `x.md.md` 时，`ls` 显示的 `x.md` 指向 `x.md`，后一份要写 `x.md.md`。
- 并发 `stele sync` 会互撞：两个进程同时首次同步时，后一个 `git init` 报
  `cannot copy .../templates/description: File exists`（exit 1）；与写入并发时扫描清单
  也可能过期。真跑现在在 global 目录锁内完成「扫描 → init → .gitignore → 提交 →
  真实索引对齐」，网络推送前先放锁（push 最长 60 秒，不该让 add/edit/rm 陪着等）；
  `--dry-run` 不取锁（锁会建 `.stele.lock`，dry-run 承诺不写盘）。
- 用户自定义 `.gitignore` 时 `.stele.lock` 会显示成未跟踪文件（`?? .stele.lock`）：现在
  sync 把三行忽略项补进仓库本地的 `.git/info/exclude`（只影响本克隆，不改用户的
  `.gitignore`，也不进提交）。

## [0.5.4] - 2026-12-20

### Added

- `stele clean`：清掉崩溃或强杀留下的中间态文件（`.stele-trash-*`、`.stele-tmp-*`）。
  `doctor` 会报出这类残留并说「确认无正在进行的写入后可删」，但 `stele` 的命令都不收
  点开头的名字——以前只能手工 `rm`。现在在目录锁内只删这两种前缀的普通文件（不碰
  `.stele.lock`、不跟随软链、目录不存在时不建目录），`--dry-run` 只列不删，
  `--json` 给出 `dry_run` 与 `removed`（scope/file/kind/size）。SKILL.md 也加了一行
  指引，升级后跑一次 `stele skill install` 让已装 skill 跟上（`stele skill status` 会
  提示 current:false）。

### Fixed

- `stele sync` 会把仓库暂存区里**预先 `git add` 的无关文件**一起提交：`git add` 只加扫描
  清单，但随后的 `git commit` 提交整个暂存区——未扫描的内容（比如手工放进 global 目录
  的文件）绕过了密钥扫描与「显式清单」的承诺。现在用独立的临时索引从 HEAD 起头、只加
  扫描清单再提交，提交后把真实索引里对应路径对齐到新 HEAD；用户自己暂存的其它内容原样
  留在暂存区。
- `stele sync` 会跟随并提交软链：`ls` 与写路径都把软链当作非记忆，sync 的扫描却用
  `os.ReadFile` 直接读穿了它，`git ls-files -s` 里出现 `120000` 的软链条目，悬空软链还会
  让 sync 以「读不动」失败。现在扫描跳过非普通文件（与 `ls` 同口径）；`.gitignore`
  是软链或目录时拒绝改写（不写穿到软链指向的文件）。
- `stele sync` 的扫描清单里读不动文件时的报错路径不变（仍然点名并 exit 1）。
- `stele sync --dry-run` 跳过 `.gitignore` 非普通文件的检查：真跑会因 `.gitignore`
  是软链/目录硬失败，dry-run 却报「将提交」（假绿）。检查移到 dry-run 返回之前。
- `stele sync` 与 `ls` 口径对齐：保留名（`MEMORY.md` 等）不再被扫描/提交（此前 ls
  看不见它，sync 却会因里面的密钥让整个同步失败）。
- `stele sync` 不提交已删记忆的删除：`rm` 或改名后旧路径永远留在同步仓库里，工作区
  显示 ` D`。现在对「已跟踪且磁盘上已不存在」的 `.md` 做 `git rm --cached` 并一起提交
  （用户暂存区里的其它路径不动）。
- `ls`/`find` 打印带控制字符的文件名时会转成 `\xNN`（防终端注入），但那个形式当 id 用
  会被拒（「文件名不能包含路径分隔符」）——照着列表粘进 `cat` 的用户会撞一句看不懂的错。
  现在 id 里认 `\xNN` 转义（十六进制大小写都认），列表里显示的形式可以直接粘回
  `cat`/`edit`/`rm`；错误信息里回显的 id 仍按转义形式打印。还原后越界的 id（`\x2f`→`/`、
  `\x2e\x2e`、`\x00` 等）照旧是用法错误（exit 2）。
- 标题首尾带单引号时引号会被永久吞掉：`add --title "'abc'"` 写成 `title: 'abc'`（没加引号），
  读的时候按 YAML 单引号标量剥成 `abc`，`edit` 一写回就落成 `title: abc`。现在这类值用
  双引号包住（`title: "'abc'"`），写出去、读回来、再写回都不变。
- 已存在的记忆目录权限不会被收紧：`Scope.Ensure` 只 `MkdirAll(0700)`，目录已存在时原样
  保留（比如手工建成的 0755），与 SECURITY/DESIGN 承诺的 0700 不符。现在写入时会把已存在
  的目录收紧到 0700（不是自己的目录改不动就跳过）；`doctor` 新增 `dir_perm` 提示级问题。
- 非 UTF-8 的输入会被原字节写进磁盘：`ls --json` / `cat --json` 又替换成 U+FFFD，同一份
  记忆两个样子（往返对不上）。`add` / `edit` 现在在入口拒绝非 UTF-8 的 `--title`、`--when`
  与正文（退出码 2，不落盘）。
- `add --when ""` 会静默成功：给了空串就绕过了「`--when` 或 `--no-when`」的显式决定，落成
  的文件没有 `when`（`edit --when ""` 本来就是用法错误）。现在 `add` 的空 `--when` 也是
  用法错误（退出码 2），并在报错里说明不需要就用 `--no-when`。
- `verify.sh` 没清 git 的重定向环境变量（`GIT_DIR`/`GIT_WORK_TREE`/`GIT_INDEX_FILE`/
  `GIT_COMMON_DIR`）：调用者带着它们跑验收时，脚本里的 `git init` / `git remote add`
  会作用到用户的真实仓库上。`tests/acceptance.sh`、`tests/versioning.sh` 早就清了，
  现在 `verify.sh` 对齐。
- `stele rules install|uninstall --dry-run` 不检查备份位置：备份被一个目录占着时
  真跑会硬失败，dry-run 却说「将插入规则段」（假绿）。现在备份的存在性/类型检查移到
  dry-run 返回之前。
- `stele rules uninstall` 的三处：卸载不再新建 `.bak-stele`（卸载时的主档带着刚写进去的
  规则段，存成「原始版本」会把还原点写脏；装到全新文件再卸以前会得到一份假的）；
  主档清空后删除文件，不留 0 字节 `AGENTS.md`（原本就存在的 0 字节主档 / 软链主档的
  空目标会按备份还原保留，不会被删）；卸载文案从「已更新主档」改成「已移除规则段」。
- `stele rules install|uninstall` 的备份类型检查晚于 `restoreFromBackup`：备份是 FIFO 时
  对 FIFO 做 `os.ReadFile` 会卡死，是软链时又被 `os.Stat` 当普通文件放过。现在类型检查
  前置并用 `os.Lstat`（软链/FIFO/目录/设备一律拒）；安装时为原本存在的主档写备份（含
  0 字节）使「按备份还原保留空文件」分支真正可达。
- `stele skill status/uninstall` 把相对软链误判成「指向别处」：`ln -s ../../../xxx/stele
  ~/.claude/skills/stele` 明明指向规范目录，却因为词法不同被跳过、也删不掉；指向别名
  路径（同一目录的另一条软链路径）同样误判。现在软链目标按链接所在目录解析成绝对路径，
  两边都解析软链后再比较。`uninstall` 还先删规范目录再比较落点，目标已不存在时
  `EvalSymlinks` 失败退回词法路径——别名 HOME 下真卸载会留下悬空软链；现在
  `resolvePath` 从最长存在的祖先解析再拼回后缀。
- `install.sh --uninstall` 在「找不到支持子命令的二进制、但主档里确实还有规则段 /
  skill 确实还装着」时仍 exit 0：提示了手工清理却报成功。现在这种情况 exit 1；
  真没东西可卸仍是 0（验收补了空 HOME 的断言）。残留判定也不再把外来的软链当成自己的
  （只认指向 …/skills/stele 的软链或含 SKILL.md 的复制目录）。dry-run 里 skill 计划
  生成失败也不再被 `|| say ...` 吞掉。
- `scripts/release-notes.sh` 放过 `0.5.2.` 这种尾点版本：shell 按 `.` 切分会丢掉末尾
  空段，于是它匹配到 `[0.5.2]` 段。改成精确的三段式正则校验（含行数与非数字字符检查，
  多行参数如 `$'0.5.2\n1.2.3'` 也拒；非法版本号 exit 2）。
- `tests/acceptance.sh` 的 omp 步骤裸用 `timeout`：macOS 没有 GNU `timeout` 时整步失败。
  现在探测 `command -v timeout`，有才限时。步骤分母以前写死 9，加了一步后打成「10/9」，
  改成按脚本里的 `say` 行数动态数。
- `Makefile` 的 `ci` 目标缺 `fuzz`（ci.yml 有跑，「本地与 CI 跑同一条命令」的前提破了）；
  `cover` 用 `go tool cover | tail -1` 把上游退出码吞掉；`lint` 在没装 golangci-lint 时
  静默跳过还返回 0——「质量门禁全过」成假话。三处都改成如实失败。
- `stele find` 用单个汉字查询恒为空结果（exit 0）：文档侧只索引整串与二元组，查询
  「审」时那个字不在任何字段的 token 集里。现在**文档侧**额外索引单字，**查询侧**仍是
  整串与二元组（单字查询本身就是一个单字段）：≥2 字查询的 token、命中集合与分数与以前
  完全一致。
- `stele add --json` 不输出跨作用域同名提醒（文本模式会打到 stderr）——只差一行提前
  return。现在 `--json` 下同样把提醒写到 stderr，stdout 仍是纯 JSON。
- 文档口径对齐实现：`--when` 在 `add` 里不是可选而是「`--when` 或 `--no-when`」二选一；
  在 `skill`/`rules` 子命令内，`--dry-run` 只属于 `install|uninstall`（`status` 不收，
  此前文档写成整组可用；`sync` 与 `install.sh` 另有自己的 `--dry-run`）；`stele help`
  的退出码补上 `3`（输出写失败，与 ADR 0005 一致）；`doctor` 的阻断与提示级按实际 kind
  列清（此前把提示级的缺 when、文件名不规范写进了阻断）；内嵌 `SKILL.md` 的小标题与
  实际条目数对齐；README 写明 `cat` 的正文原样输出（控制字符只在标题/when/文件名/列表
  与错误提示里转成 `\xNN`）。
- `cat` 的「记忆不存在」与 `ls`/`find` 的「读取失败」把原始文件名直接拼进报错：文件名
  里带 ESC 等控制字符时会原样进 stderr（终端注入）。现在这几处也过 `displayName`。

## [0.5.3] - 2026-12-19

### Fixed

- `install.sh --dry-run` 用 `$BIN_DIR/stele`（装好的那个）去跑 skill 的计划，而 dry-run
  不执行安装步骤——那时装好的位置可能还是不支持 rules/skill 的老版本。现在优先用仓库里
  刚构建的二进制。验收脚本补了一条「dry-run 不该调用装好的旧二进制」。
- `rules install` 的可写性检查只看属主的写位：别人拥有的 0755 目录（`/usr/local`、`/etc`）
  会被判成「可写」，dry-run 说「将插入规则段」、真跑却失败。现在按当前身份相对属主/属组
  挑 owner/group/other 位（root 与 Windows 上不下结论，交给写的那一步报真实错误）。
- `stele rules install --agents-file` 接受相对路径：主档目录不存在时会被建出来，相对路径按
  当前工作目录解释——拼错一个路径就会在 CWD 下建出一串目录。写操作现在要求绝对路径
  （用法错误 exit 2）；`created_dir` 字段与这条约束已写进 README 与 DESIGN。
- `stele rules install` 在主档目录不存在时报一句裸的 OS 错误
  （「写主档失败: 写入主档失败: open …: no such file or directory」）：前缀套了两层，
  也没说清是**目录**不存在。而 `stele rules install` 是 README 快速开始里的独立一条
  命令，不该要求用户先手工建 `~/.agents/`。现在会创建主档所在目录（dry-run 则说清
  「将创建目录 X」而不写盘），错误前缀也只剩一层。
- `stele rules install --dry-run` 不校验可写性：对不可写的目标报「将插入规则段」并
  exit 0，真跑却失败。现在目录不可写时 dry-run 与真跑都会早说清楚（并说明 chmod u+w）。
- `stele cat` 的跨作用域歧义退出码是 1，与 ADR 0005 和 README 写的「2 用法错误（歧义需
  显式作用域）」不符：脚本按文档分支处理会走错。现在返回 2（代码向文档对齐，不是改契约）。
- 非法 ID（空串、含路径分隔符如 `a/b.md`）此前被报成「记忆不存在」exit 1；按 ADR 0005
  属用法错误，现在 cat/edit/rm 都返回 2，并说明「ID 不合法」。
- 写操作的 `--scope` 语义不对称：`edit --scope project global/X` 会被静默写成 global
  （反方向的 `--scope global project/X` 却报冲突）；`--scope all` 在写路径被当成「没写」
  而静默自动定位（`add --scope all` 则拒绝）。现在两个方向都报冲突（exit 2），写路径也
  拒绝 `--scope all`（写必须落到一个具体作用域）。
- `stele version` / `stele help` 需要打开记忆存储：HOME 未设置时报「无法确定用户主目录」
  exit 1——而这两个命令根本不用存储，恰恰是容器、CI、sudo 之后最先要用的。现在不依赖
  存储（其余命令照旧在存储不可用时报错）。
- `stele help extra` / `stele help --bogus` 静默忽略并返回 0，而 `version extra`、
  `ls extra` 等都返回 2。现在 help 也按命令解析，位置参数与未知 flag 都是用法错误（2）。
- `scripts/release-notes.sh` 的临时文件名可预测（`/tmp/stele-release-notes.$$`）：同机其他
  用户预置一个同名软链，awk 的重定向就会跟着软链写进任意文件。改用 `mktemp`。
- `scripts/release-notes.sh` 不校验版本号，而版本号会被当成 awk 的正则传进去：
  `release-notes.sh '.*'` 会匹配到任意一段，把「这版的发布说明」变成另一个版本的。现在
  要求三段式数字（`0.5.2`），否则 exit 2。头注释里写了却没实现的 `--file` 也补上了
  （写到指定文件并在 stdout 打印路径，供 CI 的 `body_path`）。
- `tests/acceptance.sh` 不探测 GOCACHE 是否可写：`verify.sh` 有这个探测，验收脚本没有
  ——GOCACHE 指到只读目录时验收第 1 步就挂。现在同样探测并换临时目录。
- 验收脚本（`verify.sh`、`tests/acceptance.sh`、`scripts/bump.sh`）依赖宿主的 `python3`，
  缺了会在中途报一句看不懂的错。现在开头就检查并说清用途与装法；README 也写明。
- 文档与实际步骤数不符：README / DESIGN / Makefile 都写「`verify.sh` 八步」，脚本实际
  九步（v0.5.0 加了 skill 往返那步）。现在三处都改成九步并补上这步的内容。
- 冷启动门禁（50ms）与文档里的目标（20ms）没说清关系，README 看起来像「<20ms 是承诺」。
  现在写明：设计目标 20ms，CI 门禁 50ms（runner 更慢，按 20ms 卡会误报）。
- `find`、`stele cat` 的「现有：…」列表、doctor 的跨作用域同名检查仍用 `List()`：
  读不动的文件被静默跳过——检索结果少了文件却不报错，「没搜到」会被当成「不存在」。
  现在这三处都改用 `ListDetailed()`：读不动的文件会被点名（`find` 报到 stderr 并返回 1）。
- `doctor` 遇到读不了的记忆目录（权限掉了）会整体失败并报一句裸的 OS 错误，其它作用域
  的体检没跑完。现在报 `dir_unreadable` 提示级并继续查完其余作用域。
- 单个记忆文件读不动（权限不足、内容损坏）会让整个 `ls` 与 `doctor` 失败——一个坏文件让
  体检本身挂掉；`List` 的注释写着「doctor 会对 unreadable 单独报告」，但从来没有这个
  kind。现在读得动的照常列出，读不动的点名到 stderr 并返回非 0；doctor 新增 `unreadable`
  （提示级），并说明这份文件的内容没被体检覆盖（密钥扫描也扫不到）。
- `doctor` 把「记忆目录读不了」（路径不是目录、权限不足）当成「目录不存在」，报出
  「记忆目录健康」——实际上一条都没扫（同一状态下 `ls` 是报错的）。现在区分
  `os.IsNotExist` 与其它错误，后者报 `dir_unreadable`（提示级）。
- `stele rules status` 只数规则段标记的个数、不看顺序：标记顺序颠倒时它说「规则段在
  偏移 N」甚至提示「可插入规则段」，而 `rules install` 会拒绝改写——排查工具自相矛盾，
  容易误判成「装好了」。现在 `Inspect` 也查顺序（顺序颠倒即视为主档被改坏），status 的
  提示改成「install 会拒绝改写，请先手工检查」。
- `doctor` 的跨作用域同名报告的是小写 id：大小写敏感的文件系统上文件叫 `Topic.md`，
  报告里的 `topic` 照着根本找不到文件。现在报真实文件名与真实 id。
- `stele ls`/`find`/`cat`/`doctor` 的文本模式原样打印文件名与标题：手写的 `.md` 文件名或
  标题里带 ANSI 转义序列时，会把终端染色、甚至伪造一行输出。现在打印前把控制字符转成
  `\xNN`（覆盖标题、when、文件名列表、歧义提示、问题行、写操作回显；`--json` 本来就会
  转义）。注意：这类文件名在列表里显示的是转义形式（`\xNN`）；0.5.3 时这个形式还不是
  合法 id，要读它得按原始字节拼出来（`$'z\x1b[31m'`）——0.5.4 起 `\xNN` 可以直接当 id 用，
  见 0.5.4 段。
- 读路径对**隐藏的中间态**太松：`cat .stele-trash-xxx.md`（改名残留，`ls` 看不见）读得到、
  还能 `edit`。现在点开头的名字在 cat/edit/rm 里都是用法错误（2）。
- 写路径对 Windows 保留设备名（`NUL.md`、`CON.md`、`COM1.md`，含 `NUL.tar.gz.md` 这类
  按第一个点判断的形式）、控制字符与保留名（`MEMORY.md`）没有校验：在 Unix 上落盘正常，
  拿到 Windows 上用不了，或者落成一个与标题对不上的名字（`add --title NUL` →
  `NUL-2.md`，`add --title memory` → `memory-2.md`，两者都用「标题」查不到）。
  现在写路径拒绝并给出可执行的说法（exit 2，报错里带出标题与实际落成的文件名）。
  **读路径仍允许**已存在的这类文件：拒读会让记忆既读不到也删不掉，更会让 doctor 的
  密钥扫描静默跳过它们；doctor 改为报 `bad_name` 提示级。
- doctor 对改名残留与原子写临时文件说「可删」，但 `stele rm` 不收点开头的名字——
  实际上只能手工删。提示文案改成说清这一点。
- `stele sync --dry-run` 仍会创建 `~/.stele/global`：「只是看看」的命令在用户家目录里
  建出了目录。现在 dry-run 什么都不建。
- `stele add` 的跨作用域同名提醒打在 stdout 上：stdout 是命令的正经输出（脚本会拿它
  解析），提醒不该混进去。现在提醒走 stderr。
- `Edit` / `Remove` 的软链检查在取目录锁**之前**做（`Add` 在锁内）：检查与操作之间
  存在 TOCTOU 窗口——文件可能在两步之间被换成指向目录外的软链。三处现在统一在锁内检查。
  副作用：被软链拒绝的 `edit`/`rm` 现在会在目录里留下 `.stele.lock`（以前不会）。
- 改名时若上次的中间态还在（崩溃残留 `.stele-trash-<file>`），`atomicfile.Replace` 会
  直接把它覆盖，那份内容就没了。现在残留会被避开（改名另存 `.stele-trash-<file>.1`），
  `doctor` 仍会把它报出来。
- `sync` 写的 `.gitignore` 忽略的是 `*.tmp`，而实现真正产生的临时文件叫
  `.stele-tmp-*`（`*.tmp` 一条都匹配不到）——崩溃残留是未跟踪文件，会一直留在
  `git status` 里（`git ls-files --others` 能看到；提交用的是显式清单，不会误提交）。
  现在忽略 `.stele-tmp-*` 与 `.stele-trash-*`，并会把老安装的旧版 `.gitignore` 升级掉
  （DESIGN §9 同步）。
- `SECURITY.md` 说「作用域目录必须是真实目录」，而 DESIGN §8 与实现都**允许记忆目录
  本身是软链**（有意设计：家目录在别的盘上很常见）。现在 SECURITY.md 改成准确口径：
  目录本身可以是软链，但目录以下每一级都不许是软链。
- `stele rm` 不可撤销（没有回收站）此前只在 DESIGN 里间接提到，README 的命令表没写。
  现在 README 明确写出，并提示删前先 `stele cat` 看一眼。

### Changed

- `--json` 的字段命名有两套（`skill` 用 `dryRun`、`sync` 用 `dry_run`），且 `add` 与
  `edit` 的 JSON 完全同形，消费方无法区分新建与更新。现在统一 snake_case：
  **这是破坏性改名**，读 `dryRun` 的消费方要改成 `dry_run`；写操作的 JSON 另增
  `action` 字段（`add`/`edit`/`rm`）。
- `stele cat` 的跨作用域歧义退出码是 1，与 ADR 0005 和 README 写的「2 用法错误（歧义需
  显式作用域）」不符：脚本按文档分支处理会走错。现在返回 2（代码向文档对齐，不是改契约）。
- 非法 ID（空串、含路径分隔符如 `a/b.md`）此前被报成「记忆不存在」exit 1；按 ADR 0005
  属用法错误，现在 cat/edit/rm 都返回 2，并说明「ID 不合法」。
- 写操作的 `--scope` 语义不对称：`edit --scope project global/X` 会被静默写成 global
  （反方向的 `--scope global project/X` 却报冲突）；`--scope all` 在写路径被当成「没写」
  而静默自动定位（`add --scope all` 则拒绝）。现在两个方向都报冲突（exit 2），写路径也
  拒绝 `--scope all`（写必须落到一个具体作用域）。
- `stele version` / `stele help` 需要打开记忆存储：HOME 未设置时报「无法确定用户主目录」
  exit 1——而这两个命令根本不用存储，恰恰是容器、CI、sudo 之后最先要用的。现在不依赖
  存储（其余命令照旧在存储不可用时报错）。
- `stele help extra` / `stele help --bogus` 静默忽略并返回 0，而 `version extra`、
  `ls extra` 等都返回 2。现在 help 也按命令解析，位置参数与未知 flag 都是用法错误（2）。

## [0.5.2] - 2026-12-19

### Fixed
- `stele sync` 继承会重定向或注入 git 配置的环境变量（`GIT_DIR` / `GIT_WORK_TREE` / `GIT_INDEX_FILE` / `GIT_COMMON_DIR` 等，以及 `GIT_CONFIG_COUNT` / `GIT_CONFIG_PARAMETERS` / `GIT_CONFIG_KEY_n` / `GIT_CONFIG_VALUE_n`）：带着指向用户仓库的 `GIT_DIR` 跑 sync，它会以「stele sync <时间>」为信息提交用户的无关仓库、还返回成功；带 config 注入则能把 `core.hooksPath` 指到外部目录，sync 时执行别人的钩子。只设 `cmd.Dir` 挡不住（这些变量优先级更高），现在 git 子进程一律清掉它们（身份类 `GIT_AUTHOR_*` / `GIT_COMMITTER_*` 不清）。
- `stele sync --json` 的 stdout 不是合法 JSON：无变更、dry-run、首次初始化三条路径都会在 JSON 前面多打一行说明文字（`stele sync --json | jq` 在最常见的第二次同步上直接解析失败）。说明文字改走 stderr。
- `stele sync` 静默跳过读不动的记忆文件：`os.ReadFile` 失败就 `continue`，于是「已同步 N 个文件」变成假话，这份文件从此既不提交也不扫描。现在报错并列出文件名（sync 之前先修权限）。
- `scripts/bump.sh` 的分支守卫被 `--tag` 绕过：守卫写成 `case "${MAKE_TAG}${GIT_ALLOW_ANY_BRANCH:-}" in 1*)`，`--tag` 时串是 `"1"` 直接跳过检查，而 `GIT_ALLOW_ANY_BRANCH=1` 时串是 `"01"` 反而仍被拒——正反都反了。功能分支上 `bump PATCH --tag` 能真的切版本、打 tag，而提示还写着「推 master」。现在守卫独立判断，逃生口真的能用；`tests/versioning.sh` 补了这两条拒绝/放行路径。
- `scripts/changelog-audit.sh` 用 bash 专有的 `$'\n'` 取第一个 tag：Ubuntu 的 `/bin/sh`（dash）下不展开，把整个 tag 列表当成一个版本号，于是「已发布但没打 tag」被放过。`release.yml` 在 ubuntu 上跑的发版门禁因此假绿，而 CI 里只有 macOS job 跑 `make versioning`（macOS 的 sh 是 bash，测不出来）。改成 POSIX 写法，ubuntu 的 test job 补跑 `make versioning`。
- `tests/acceptance.sh` 不清理调用者环境里的落点开关（`AGENTS_HOME` 等，install.sh 的公开开关，优先级高于 HOME）：残留一个就会让隔离验收把规则段写进真实 `~/.agents/AGENTS.md`，而且中途 `die` 时不会走卸载、残留留在那儿。脚本开头显式 `unset` 全部落点开关。
- `verify.sh` 的「密钥拦截」步骤恒过：`stele add` 少给 `--when/--no-when` 会先被用法错误拦下（exit 2），根本没走到内容扫描——把密钥扫描整个关掉，这一步照样绿。现在带 `--no-when`，并断言错误里说的是「密钥」。
- `install.sh` 的落点开关接受相对路径：会按调用者当前目录解释，可能把规则段写进正在克隆的仓库；现在要求绝对路径。卸载时规则段那一步步也先探测二进制是否支持 `rules` 子命令（不支持的老版本会让 `set -e` 在 skill 卸载与收尾提示之前中止）。
- `stele doctor --json` 检出阻断级问题时仍返回 0（文本模式返回 1）：退出码不该随
  输出格式变化（ADR 0005 的理由就是「脚本会 `if stele ls; then`」）。现在两种模式
  同码，CI 用 `--json` 判健康才有效。
- `stele doctor` 把两种**正常状态**判成阻断：`cross_scope_dup`（同名条目跨作用域
  并存是 DESIGN §5 支持的状态，读会要求消歧、写必须显式指定）与 `orphan_project`
  （别的仓库的记忆目录）。任何同时用了 project 与 global、或有第二个仓库的装机，
  `stele doctor` 都会恒 exit 1，健康检查失去区分能力。两条都降为提示级——仍然报出来，
  只是不影响退出码。
- `stele doctor --scope global` 会把当前仓库自己的 `projects/` 目录也误报成「不属于
  当前仓库的记忆目录」：定位当前仓库 id 时用的是「这次请求的 scope 里有没有 project」，
  `--scope global` 时拿到空值，于是拿空串去比对、所有目录（含自己的）都被当成孤儿。
  现在当前仓库 id 与请求的 scope 无关地解析（`--scope all` 取 project scope）：`--scope
  global` 也能认出自己的目录、不报它；不在 git 仓库里时文案改说「当前目录不在 git
  仓库里，无法判断这个项目目录是不是孤儿」，不再谎称「不属于当前仓库」。孤儿目录始终
  可见（Linux 容器专项第 6 步钉着这条），但只是提示级、不影响退出码。

## [0.5.1] - 2026-12-19

### Fixed
- `stele skill status` 与 `stele skill uninstall` 对复制目录的判断粒度不一致：目录里
  还有用户文件时卸载会整目录跳过，status 却仍报 `unchanged`。现在两边一致——status
  会列出多余文件并说明卸载不会动它；目录里只有 stele 的文件加你的 `.stele-backup`
  时照旧报 `unchanged`，并说明卸载时备份会保留。
- 卸载时删除标记文件失败的结果被丢弃（`_ = os.Remove`）：现在作为警告报出来，
  不会留下一个「卸载了但标记还在」的目录而不吭声。
- 预发布构建写进复制目录的标记是固定文本、不含哈希，这类目录一律被判成「被改过」
  而卸不掉。现在内容正好等于当前内嵌版时也认作 stele 写的、可以正常卸载；内容
  不同仍保留。（0.5.0 段注记里说的「手工删一次再装」到本条已被取代。）

### Changed
- 跨进程锁测试的「已到加锁点」标记改由加锁实现内部在阻塞调用之前一刻写出
  （新增包内测试钩子，生产环境为空操作）：此前标记写在 `acquireLock` 外面，留下
  一小段「标记已写、还没进 flock/LockFileEx」的窗口，无操作的锁也能在窗口里蒙混
  过关（实测虽然会红，但理论上仍有假绿可能）。
- 补一条混排主档（CRLF 与裸 LF 同文件）的说明性测试：钉住纯函数路径的三条不变量
  （用户内容不丢、幂等、卸完再装内容完整），并把「拿不到分隔空行归属、卸载可能差
  一个尾终止符，文件级靠 `.bak-stele` 逐字节还原」这条契约写进测试说明。

## [0.5.0] - 2026-12-19

### Added
- `stele skill install|uninstall|status [--dry-run] [--json]`：Agent skill 的内容
  随二进制内嵌（和规则段同一原则，见 ADR 0007）。原先 `SKILL.md` 只在仓库里，
  从 GitHub Release 只下二进制的用户装不上 skill，升级时也容易掉队（本机实测
  装着的 skill 就比仓库里旧了一行）。规范落点 `~/.agents/skills/stele/SKILL.md`，
  只给已存在的 `~/.claude/skills`、`~/.codex/skills` 建软链；Windows 没有软链权限
  时退化为复制一份并说明。归属用 `.stele-managed` 标记 + 内容哈希判定：覆盖不是 stele 写的内容
  前先留 `.stele-backup` 隐藏备份（每次刷新为最新一份），卸载只删自己写下的东西——
  用户改过的、没有标记的、指向别处的软链、带用户文件的目录都保留并说明。
  从 v0.4.4 的 `install.sh` 升上来的机器没有标记，`stele skill install` 会补齐
  （内容一致也补），之后卸载才认得出这是 stele 的文件。落点可用
  `STELE_SKILL_DIR` / `STELE_CLAUDE_SKILLS` / `STELE_CODEX_SKILLS` 覆盖（只收绝对路径）。
  `install.sh` 改为调用二进制（旧二进制没有该子命令时给出手工清理提示并继续收尾）；
  仓库里的 `skills/stele/` 副本移除。
  注：0.4.5 之前的预发布构建写进复制目录的标记是固定文本（不含哈希），这类目录会被
  判成「被改过」而不再自动卸载；手工删一次该技能目录再装即可。
- `internal/atomicfile`：把散在三处的「同目录临时文件 + fsync + 原子替换」收敛成一个
  共享原语（记忆文件 0600、用户主档保留原权限、skill 文件 0644）。

### Fixed
- 规则段的换行决策改成只看规则段**外侧**的文本，不再拿整篇主档投票
  （独立评审抓到的 P1/P2 回归）。原先的 `dominantEOL` 会扫到旧版自己写进去的
  CRLF 段：被旧版在 Windows 上写脏的 LF 主档（LF 文档 + CRLF 段）install 时被判成
  「无需改动」修不好，uninstall 也还原不回备份；LF 主档里偶发一处 CRLF 会把整段
  规则改写成 CRLF；裸 CR 文档第二次安装会被自己上次写的分隔符翻转成 CRLF；
  `TrimRight(head, "\r\n")` 还会吃掉用户内容末尾的裸 CR。
  现在换行风格按写入点外侧的终止符决定（CRLF/LF），裁剪按选定的终止符成对进行。
  新增五条回归测试（脏主档修复、混排主档、裸 CR 幂等、裸 CR 保留、CRLF 替换路径），
  在旧实现上全部变红；`FuzzPatchIdempotent` 补裸 CR 种子。
- Windows 上的原子替换在目标被别的进程占用时直接失败（`Access is denied`）：
  `MoveFileEx` 打开目标时需要 `FILE_SHARE_DELETE`，而读路径不取目录锁，
  杀软/索引器/同时跑的 `stele ls` 都可能握住句柄。`atomicfile.Replace` 现在对
  `ERROR_ACCESS_DENIED` / `ERROR_SHARING_VIOLATION` 做 20/40/80/160/320ms
  的退避重试（最多 6 次尝试、约 620ms），持续占用仍报错。目标带只读属性时
  必然失败，不做无谓重试，直接说明「带只读属性」。`rm` 的改名走同一条路。
- Windows 进程内锁的 key 用原始路径字符串：同一个目录写成相对/绝对或大小写不同
  时会拿到两把 `sync.Mutex`，而 `LockFileEx` 对同进程重复锁同一区间直接返回成功，
  进程内互斥会静默失效。现在 key 归一化（绝对路径 + 解软链 + 折叠大小写）。
- `UnlockFileEx` 的返回值未检查，`GOOS=windows` 下 errcheck 会报（以前没人看到，
  因为 lint 只在 ubuntu 上跑）。
- `doctor` 现在也会报出原子写被强杀留下的 `.stele-tmp-*`（新的 `unfinished_write`
  与 `unfinished_rename` 同级，退出码 1）：此前这类残留既不满足 `.md` 过滤、也不在
  改名残留的检查里，对所有用户可见路径都是隐形的。

### Changed
- CI 的 lint 现在额外以 `GOOS=windows` 跑一遍 golangci-lint：带 `//go:build windows`
  的文件在 linux 上根本不参与分析。windows job 更名为「windows（编译 + 全量测试）」
  以匹配它实际做的事。
- 锁测试加了 `//go:build unix || windows`（此前在 plan9 之类无操作锁的平台上必红），
  跨进程那条加了「子进程已到加锁点」的握手：没有握手时，子进程还没跑到 `acquireLock`
  也算通过，无操作的锁能假绿。

## [0.4.4] - 2026-12-19

### Fixed
- 规则段在 Windows 上混进 CRLF，破坏「幂等安装」与「逐字节还原」两条不变量：
  Windows 检出时 `core.autocrlf=true` 把内嵌的 `AGENTS.md.block` 变成 CRLF，
  `go:embed` 原样嵌进二进制。现在 `.gitattributes` 强制检出为 LF，
  `DefaultBlock()` 归一化内嵌块，`Patch()` 按主档的换行风格（LF/CRLF）
  写入规则段与分隔空行——CRLF 主档卸载后同样逐字节还原。新增四条 CRLF 测试
  （故障注入时变红）。CI 的 windows job 现在跑全量单元测试，
  Unix 专属的 0600/0700 权限断言在 Windows 上显式跳过（Go 的 chmod 只映射只读位）。

## [0.4.3] - 2026-12-18

### Fixed
- Windows 上的进程间写锁从无操作改为真正的 `LockFileEx` 实现：此前并发写同一
  记忆目录在两个 Windows 进程间完全不互斥（`lock_other.go` 的注释还写着
  “退化成本进程内串行”，但那层串行也不存在）。同时补进程内互斥——`LockFileEx`
  对同进程重复锁同一区间不阻塞。CI 的 windows job 真跑跨进程 + 跨 goroutine 锁测试。
  其余非 unix/Windows 平台仍是无操作，注释已改成实话。

## [0.4.2] - 2026-12-18

### Changed
- CI 门禁去掉两个 flaky 来源（都在首次真跑 CI 时实测到）：
  时间盒真模糊（`-fuzz` + `-fuzztime`）挪到 `fuzz-nightly.yml`（每天一次、可手动指定时长），
  门禁只跑确定性的种子与回归语料——Go 在 fuzztime 到点时有竞态，
  worker 没在宽限期停下就报 `context deadline exceeded`，同一提交三次里挂一次；
  macOS 从三个 runner 槽位（lint/test/验收）收成一个串行 job——实测排队 15 分钟会被
  GitHub 取消，三槽等于三倍取消概率。`make fuzz-real` 支持 `FUZZTIME=` 参数。
- CI 的 actions 升级到当前大版本：checkout@v7、setup-go@v7（关掉缓存——
  零依赖仓库没有 go.sum，每次构建都报 Restore cache failed）、
  upload-artifact@v7、action-gh-release@v3、golangci-lint-action@v9。
  golangci-lint 仍固定 v2.16.0（与本地验证的版本一致）。
- README 快速开始给出免编译安装路径：`releases/latest/download` 直链下载
  （不依赖 GitHub API，不会被匿名限流），grep + shasum/sha256sum 校验，
  `stele rules install` 一条命令写规则段；clone 地址换成真实仓库。
  全部命令在假 HOME 实测过。
- 公开发布到 GitHub（MisonL/stele）：README 加 CI / Release 徽章、补仓库 topics。
  推送前清洗：调研记录里的本机路径改为通用写法，git 历史重写为干净版本；
  guard 测试里两条占位凭据字面量拆成拼接，避开 push protection 误判。

## [0.4.1] - 2026-12-18

### Fixed
- frontmatter 字段里的裸 `\r` 会带进 title/when，把 `ls` 的列表行拆成多行
  （CI 真模糊抓到，输入形如 `000\r00000`）。解析出口统一单行化，
  frontmatter 取值与正文降级两条路径都覆盖；语料留在
  `internal/store/testdata/fuzz/FuzzFrontmatter/`。

## [0.4.0] - 2026-12-17

工程化：把单人脚本式仓库做成有门禁、可复现构建、契约清楚的项目。

### Added
- `stele rules install|uninstall|status`：规则段管理进二进制（`go:embed`），
  安装链不再依赖宿主有 python3。幂等、可逆、只动标记段。
- `stele version --verbose|--json`：输出 commit、构建时间、树状态、Go 版本；
  版本号单一来源在 `internal/version`，构建时用 `-ldflags -X` 注入。
- `Makefile`：`make all` / `verify` / `acceptance` / `docker` / `release-check` 等，
  本地与 CI 跑同一条命令。
- fuzz 目标：规则段往返与幂等（`internal/rules`）、frontmatter 解析（`internal/store`）、
  `Slug` 与密钥扫描（`internal/guard`）。
- 基准测试：`ls`/`add`/`doctor`/`find` 热路径（`internal/cli/bench_test.go`）。
- `.golangci.yml`（errcheck/govet/staticcheck/unused/ineffassign/misspell 全绿）、
  `.editorconfig`、Issue/PR 模板、`CONTRIBUTING.md`、`SECURITY.md`、`docs/adr/`（5 篇）。
- 输出写失败追踪：非 EPIPE 写错误（磁盘满、失效 fd）返回退出码 3，
  不再「成功但没写出去」。实测确认管道提前关闭（`| head`）走 SIGPIPE、退出码 141，
  是 Unix 标准行为——退出码 3 不覆盖该场景，文档已写明边界。
- CI 矩阵（ubuntu/macos/windows）：lint、竞态测试、fuzz、隔离验收、Linux 容器专项、
  六平台交叉编译产物 + SHA256SUMS；`release.yml` 在 tag 上产出草稿 Release。
- 版本号与 CHANGELOG 体系（ADR 0006）：`scripts/bump.sh`（切版一条命令，
  七类前置校验，禁止堆叠未发布版本与空 Unreleased）、`scripts/changelog-audit.sh`
  （版本号 / CHANGELOG / tag 三方一致性状态机）、`scripts/release-notes.sh`
  （Release 正文与 CHANGELOG 段同源）；`make bump / release-tag / changelog-audit / versioning`；
  端到端测试 `tests/versioning.sh` 在临时克隆真跑完整与拒绝路径，进 CI。

### Changed
- 正确性评审收口：`make check` 此前没有规则定义（GNU make 打印 Nothing to be done
  还返回 0，门禁被静默跳过）——已显式定义；`make ci` 与 ci.yml 各 job 对应；
  fuzz 目标此前用 `-run Fuzz` 只跑种子语料、从不真模糊且漏掉 internal/rules——
  改为 `make fuzz-real` 逐目标真跑；Windows 移出测试矩阵（权限语义与 flock 未适配），
  改为编译冒烟；`release.yml` 去掉必然失败的 workflow_dispatch；
  构建时间戳支持 SOURCE_DATE_EPOCH 实现可复现构建；
  `--agents-file ""`（空值）不再静默回退到真实主档；
  `install.sh --dry-run` 在全新 checkout 上不再因缺二进制而失败；
  规则段插入位置：无二级标题的文档插到第一个段落之后，而不是文件末尾；
  备份位置不是普通文件时拒绝改写。
- fuzz 真跑后修的四处（此前 `make fuzz` 只跑种子语料，等于没 fuzz）：
  无 H2 文档用 split/join 重建会在插入点边界丢换行——改用原始字节偏移；
  文档以空白行开头时前导换行被丢弃——插入与移除都保留；
  尾段只剩垂直空白（\v/\f）时被粘到正文上——保留原始换行结构；
  规则段在文件末尾时凭空多出换行——尾段为空不再补分隔空行。
- 退出码定为对外契约：0 成功 / 1 运行时失败 / 2 用法错误 / 3 输出失败（见 ADR 0005）。
- 规则段内容的唯一来源移到 `internal/rules/AGENTS.md.block`（原 `rules/AGENTS.md.block`）；
  回灌了线上主档新增的降级说明行（「环境里没有 stele 就跳过本节」）。
- 安装脚本 `install.sh` 只负责放二进制、skill 与软链；规则段交给二进制。
- 代码与测试清理：处理了 23 处 lint 发现（空分支、未用函数、错误串标点、无效赋值等）。

### Fixed
- 对抗性评审发现（4 处，均已补回归测试）：
  主档出现两组标记时会静默覆盖第一组里的用户内容——现在拒绝并报计数；
  只读主档（0400）被 temp+rename 绕过改写——现在拒绝并说明原因；
  悬空软链会把软链替换成普通文件——现在拒绝；
  退化主档卸载后多出空行——现在优先按 `.bak-stele` 备份逐字节还原。
- 孤立主档形态（无二级标题、以标题开头、无尾随换行）下「装完再卸」会多一个换行：
  fuzz 发现后改为内容等价契约（规范文档仍逐字节还原）。
- `stele rules status` 在软链主档上报告的是解析后的真实路径。

## [0.3.1] - 2026-12-17

### Fixed
- 标题带空格时落盘名为 slug（`带 空格 标题` → `带_空格_标题.md`），
  但用标题原文 `cat`/`edit`/`rm` 会报「记忆不存在」，而 `ls` 里明明列着它。
  现在两条路径口径一致：精确名优先，找不到时按标题 slug 再试一次。
  这是首次真机装机后第一条记忆就撞上的问题。
- `tests/acceptance.sh`：基线构造不干净——真实主档已含规则段时，剥段后留下
  两个连续空行，导致「卸载逐字节还原」必然失败。现在剥段后归一连续空行。
- 两个验收脚本增加仓库根校验：`HERE` 由脚本位置推导，脚本被复制到别处时它会
  指向 `/`，随后的 `cp -R "$HERE"` 会去复制整个文件系统根（实测写出 16GB）。
  现在缺少 `rules/AGENTS.md.block` 或 `install.sh` 就直接报错退出。

### Added
- 首次真机安装后的实机验收记录（见 `docs/HARNESS.md`）。
- 标题带空格时落盘名为 slug（`带 空格 标题` → `带_空格_标题.md`），
  但用标题原文 `cat`/`edit`/`rm` 会报「记忆不存在」而 `ls` 里明明列着它。
  现在两条路径口径一致：精确名优先，找不到时按标题 slug 再试一次。
  这是首次真机装机后第一条记忆就撞上的问题。

### Added
- `tests/docker/`：Linux 容器验收（`run.sh` 只读挂载仓库，镜像只含工具链）。
  覆盖 `verify.sh` + `acceptance.sh` + 6 项 Linux 专项（大小写 ID 碰撞、并发 add、
  同标题竞争、软链、权限、孤儿目录）。
- 脚本跨平台：哈希命令自动选 `sha256sum` / `shasum -a 256`。

## [0.3.0] - 2026-12-16

### Added
- `stele sync`：把 global 记忆同步到私有 git 仓库；提交前对全部文件做密钥扫描，
  命中即整体拒绝（`--push` 才推送，永不 force）。
- `tests/acceptance.sh`：隔离安装验收，在临时 HOME 里跑完整安装并验证
  omp 真实系统提示、规则段注入位置与卸载逐字节还原。

## [0.2.1] - 2026-12-16

### Changed
- 作用域进入 id（`project/<id>`、`global/<id>`）；跨作用域同名即歧义，
  读不再静默选一条，写必须显式指定，etag 归属错误会被单独诊断。
- 写操作在唯一作用域时自动定位，不需要 `--scope`。
- `add` 缺 `--when` 报错，`--no-when` 显式省略；`when` 降级跳过结构性行。
- `doctor` 判 `StoredWhen`；新增 `id_collision` / `cross_scope_dup` /
  `orphan_project` / `unfinished_rename`；发现问题文本模式 exit 1。
- 改标题走点文件暂存，消除新旧并存的读取窗口。
- 别名键（name/desc）写回保留原键名；frontmatter 值按 YAML 规则转义。
- 规则段 925 → 777 字节；明确禁止直接编辑记忆文件。

### Fixed
- 正文以 `---` 分隔线开头的手写文件被吃成 frontmatter（内容对读取不可见）。
- 跨作用域同名且内容相同时 etag 相同，写操作会零报错改错对象。
- `doctor` 在密钥命中文件上回显原文（含 when 降级值预览）。
- find 同分时 project 不优先；非 git 目录读操作静默降级为 global。

## [0.2.0] - 2026-12-16

### Changed
- 去掉 `MEMORY.md` 索引：目录里任何 `*.md` 就是一条记忆，`ls` 现场渲染。
- 存储格式改为 `title` + `when` 两个字段，均可省略并降级；未知键保留。
- `write` 拆成 `add` / `edit`；`ls` 打印的 id 可直接用于 `cat`/`edit`/`rm`。
- `doctor` 改为只读体检；repo-id 改为 10 位 hash，不再追求与 SMem 兼容。

### Added
- 17 类凭证规则；`verify.sh` 八步验收；`tests/` 隔离安装验收。

## [0.1.0] - 2026-12-15

### Added
- 首个版本：`mem` 命名，CLI + SKILL.md + 全局规则段三件套，
  无索引纯 Markdown 存储（当时仍带索引）、五 harness 投递设计。
