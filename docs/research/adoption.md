# Agent 记忆采用与新鲜度调研

日期：2026-12-28。范围：`MisonL/stele` 当前机制，以及本机 Claude Code、Codex CLI、dsh、omp 的真实配置。
本调研不修改 `~/.agents/AGENTS.md`、`~/.claude`、`~/.codex`、`~/.dsh`，只读取证据。

## 结论

当前机制不能保证 Agent 使用记忆。它通过全局规则段、`SKILL.md` 和 CLI 提高发现概率，通过
无索引读取与原子写保证磁盘新鲜度；但模型是否调用命令、是否把新内容读回当前上下文，仍由模型
和 harness 决定。

瓶颈不在存储层，主要在四处：

1. 发现：harness 是否加载规则段，是否支持 skill。`agy` 尚未验证。
2. 触发：模型看到规则后是否真的在开工前运行 `stele ls` 或相关的 `stele find`。
3. 成本：本机 `stele ls --scope all` 已约 23.7KB。记忆增多后，每次全量扫描的上下文成本会上升。
4. 新鲜度：同一台机器上的磁盘写入即时可见，但模型上下文不会自动刷新；跨机器 `sync` 只有手动
   commit/push，没有自动 pull。

## 本机实测证据

### 投递通道

- `~/.agents/AGENTS.md` 共 136135 字节，规则段 `<!-- stele:start -->` 位于偏移 754，块本体
  960 字节，结束偏移 1714，远小于 dsh 的 65536 字节截断预算。
- `omp render-system` 的系统提示里同时出现：
  - `stele: 跨 Agent 的持久记忆...`，位于输出第 137 行；
  - `<repo-rules>` 位于第 319 行，stele 规则段从第 330 行开始。
- Claude Code 通过 `CLAUDE.md` 的 `@~/.agents/AGENTS.md` 载入主档；Codex 通过
  `~/.codex/AGENTS.md` 软链载入；dsh 通过 `~/.dsh/AGENTS.md` 软链只读前 65536 字节；omp 全文载入。
- dsh 未发现 skill 支持；agy 本机未安装，skill 落点与规则加载都未实测。

### 已有 hook 位

- `~/.claude/settings.json` 已配置 SessionStart、UserPromptSubmit、PostCompact、PreToolUse、
  PostToolUse、Stop 等多个 hook，命令由 Orca 和 LoongSuite Pilot 占用。
- `~/.codex/hooks.json` 同样有 SessionStart、UserPromptSubmit、PreToolUse、PostToolUse 等 hook，
  由 Orca 和 LoongSuite Pilot 占用。
- `~/.dsh/cordis.patch.yml` 的 hook 桥接由 Orca 托管，文件注明 managed by Orca。
- 虽然 Claude/Codex 的 hook 数组可以再追加条目，但当前安装链的红线是「不注册 hook、不写 MCP、
  不改 settings.json」，且 Orca 会管理这些配置；直接改文件有被覆盖和排障困难的风险。

### 本机记忆规模

只统计文件元数据，不读正文：

- `~/.stele` 下共有 195 个 `.md`：global 94 个，所有项目合计 101 个；当前 stele 项目 7 个。
- `stele ls --scope all` 当前输出 104 行、23727 字节；`stele ls --scope global` 22585 字节。
- 2026-12-17 到 2026-12-28 之间，global 与项目记忆的 mtime 持续增长；最近四天每天有数十条文件
  修改。这个数字只能说明文件有写入，不能等价于 Agent 采用率，也不区分人手工修改。

## 可选优化

| 选项 | 收益 | 代价与风险 | 结论 |
| --- | --- | --- | --- |
| 保持现状 | 零侵入、可移植 | 采用率不确定；全量 `ls` 成本随记忆增长 | 作为基线 |
| 调整规则段/skill 文案 | 成本低，可提高触发概率 | 仍是提示层承诺；写长会增加每会话上下文成本 | 值得小步迭代 |
| `ls` 限流或摘要入口 | 降低开工扫描成本；不碰宿主配置 | 新 CLI 面；限流可能漏掉旧但重要的条目 | 优先评估 |
| 由 stele 写 harness hook | 可自动注入、压缩后重载，确定性最高 | 与 Orca 共用且由其托管配置；跨 harness 落点不同；违反当前安装红线 | 暂不做默认能力 |
| MCP server | 工具发现更显式 | 需要常驻或协议层；模型仍可不用；宿主配置更多 | 不采用 |
| 自动捕获会话摘要写入记忆 | 提高写入率 | 需要解析会话、处理隐私和误提取；没有 hook 就做不到 | 暂不做 |
| 跨机自动 pull | 缩短多机新鲜度 | 需要处理分叉、未提交改动、冲突，不能静默覆盖 | 另立设计 |
| 遥测/本地统计 | 可量化采用率 | 新增采集面；当前设计明确不做遥测 | 用人工观察实验 |

## 建议的优化顺序

1. 先写清楚决策边界，不把核心安装改成 hook 或 MCP。保留零守护进程、零配置依赖的定位。
2. 评估 `stele ls --limit N`（每个作用域最多 N 条，默认全量保持兼容），让 Agent 在记忆很多时有一个
   低成本的开工扫描入口；截断提示走 stderr（沿用 find 的做法），`--json` 默认数组形状不变。实现前
   评审要确认条目排序、是否每作用域限流、总数/截断信息如何呈现。是否默认写进规则段，等实现、测试
   和一次采用观察之后再做。
3. 规则段和 `SKILL.md` 只在有证据时调整：保持「开工读、任务相关查、决定当场写、改删先 cat/etag」
   四件事，不增加解释性长文；每次改动重新核对 dsh 65536 预算与 omp 真实系统提示。
4. 采用率用观察实验而非遥测：在固定观察期记录会话是否执行 `stele ls`/`find`、成功写回次数、
   记忆被后续纠正的次数，区分人手工写入。实验结论写回 DESIGN §12。
5. 跨机同步先用现有 `sync --push` 和用户手动 `git pull`；自动 pull 另行设计，不把它和采用率混在一起。

## 落地进度（2026-12-28）

已按 ADR 0009 实现 `stele ls --limit N`：按作用域分别限流，默认全量，`--json` 保持数组，
截断说明走 stderr。规则段先暂不修改，等真实会话观察；2026-12-29 受控观察后的调整见 ADR 0010。

## 实测快照（2026-12-29）

- 相对 2026-12-28 快照（global 94 条、当前 stele 项目 7 条），本机记忆规模已变为
  global 130 条、当前 stele 项目 7 条。
- `stele ls --scope all` 全量实测 32387 字节、140 行。
- `stele ls --scope all --limit 20` 实测 5808 字节、30 行（project 全量 7 条 + global 前 20 条）。
- 复测口径：两处都只重定向 stdout 后用 `wc -c` / `wc -l` 统计；stderr 的截断说明不计入。
- 2026-12-31 实测：新内嵌规则段资产文件为 1077 字节（含尾随换行）；`DefaultBlock` 安装时裁掉
  尾随换行，规则段本体 1076 字节。旧块 960 字节（同为本体口径），差 116 字节。v0.8.1 实际重装后
  规则段仍插在偏移 754，主档 136135 字节变为 136251 字节，结束偏移 1830，仍远低于 dsh 的
  65536 字节截断预算。
- 旧内容自查实测：新二进制 `stele rules install --dry-run` 报告「将替换规则段」；旧 skill 上
  `stele skill status` 报告「skill 已安装，是旧版本（stele 装的），跑一次 stele skill install 即可升级」。
  `skill status` 实现在 `internal/skill/skill.go` 的 `Status`，其中「stele 装的旧版本」分支由
  `internal/skill/skill_test.go` 的 `TestStatusReportsOldVersion` 覆盖。
- 也就是说，只把开工扫描入口换成 `--limit 20`，这一步列表输出的**字节量**降到全量的约 18%
  （5808 / 32387；按行数是 30 / 140 ≈ 21%）。这不等于等比例降低整个会话成本，也不证明不会
  漏掉旧但相关的记忆；只是确认了「记忆增多后全量 `ls` 的上下文成本确实在涨，且 `--limit`
  能把它压回一个小常数」。
- 规则段原保持 `stele ls` 不变；下面的受控观察（n=1）给出了把默认开工入口改成
  `stele ls --limit 20` 的证据，结论见 ADR 0010。

## 受控观察（n=1，2026-12-29）

- 观察方式：在 `/tmp/stele-observe` 建空 git 仓库，派一个独立 subagent 执行小任务；任务只说
  「按当前环境已经加载的默认开工约定准备上下文」，没有显式点名 `stele`。
- 该会话确实加载了 stele 规则段和 skill，先 `command -v stele`，再跑 `stele ls`。
- 当时 global 有 199 条记忆，`stele ls` 全量输出 203 行；agent 把整份列表读进了上下文。
- 之后它才跑 `stele ls --limit 3` 验证限流可用，并从 199 条里只 `cat` 了 4 条与 /tmp、
  启动目录、并发日志等风险相关的记忆。它明确复盘：如果重来一次，应先 `--limit N` 拿规模，
  而不是先全量。
- 这次没有启用限流，所以不构成漏检证据；它只证明旧规则确实会让 agent 把全量 `ls` 当开工入口。
- 观察仓是新建空 git 仓库，project 侧为 0 条。project 超过 20 条后被每个作用域截断的实际效果
  还没观察到，继续留在待验证里。
- 因此把规则段和 skill 的开工入口改为 `stele ls --limit 20`；CLI 默认仍保持全量，兼容不受影响。

## 待验证

- 规则段改成 `--limit 20` 后，Agent 是否真的更常调用 `stele`，以及是否出现「相关旧记忆不在
  每个作用域前 20 条、后来靠 `find` 找回」的案例，需要继续会话观察。project 超过 20 条后的
  截断效果尤其还没观察到。
- agy 安装后才能验证规则与 skill 落点。
- 本机文件 mtime 只能作为写量背景，不能作为采用率指标。
