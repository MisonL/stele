# 0010 规则段与 skill 的开工入口限流到 20 条

## 问题

ADR 0009 把采用率优化放在提示层和 CLI 上，并保留 `stele ls` 的默认全量语义。规则段最初写的是
「开工先 `stele ls`」。2026-12-29 的一次受控观察显示，这个入口会把 agent 引向全量列表：本机
global 已有 199 条，agent 按默认规则先跑了全量 `stele ls`，把 203 行记忆列表读进上下文，之后才
用 `--limit` 和少量 `cat` 做后续筛选。

问题不是 agent 不使用 stele，而是提示层默认开工入口在长记忆库上成本过高。需要决定是否把规则段
和 skill 的入口改成限流扫描。

## 选项

1. **保持 `stele ls`**：语义最简单，也不会漏掉任何旧条目，但列表长时每次开工都扫描全量。
2. **规则段和 skill 写 `stele ls --limit 20`**：开工只扫每个作用域最近 20 条，stderr 说明还有
   多少条未显示；限流列表里没找到时靠 `stele find <关键词>` 找回。
3. **把 `ls` 默认输出改成 20 条**：入口更短，但破坏既有脚本和「默认全量」契约。
4. **写 hook 自动注入**：更确定，但违反当前不注册宿主 hook 的边界。

## 决定

采纳选项 2：

- `internal/rules/AGENTS.md.block` 的开工入口改为 `stele ls --limit 20`，并把 `stele find <关键词>`
  作为规则段里的兜底入口。
- `internal/skill/SKILL.md` 的「先跑这条」、说明段和命令表同步推荐 `--limit N`，开工通常用 20。
- CLI 行为不变：`stele ls` 默认仍全量，`--limit N` 是显式限流；裸 `stele` 仍等价于
  `stele ls --scope all` 并附动作提示。

## 原因

- 受控观察已经看到全量 `ls` 的实际成本：global 199 条时，一次 `stele ls` 就进入 203 行。
  成本不是推断；见 `docs/research/adoption.md` 的「受控观察（n=1，2026-12-29）」。
- `ls` 是发现入口，不是读取正文；`cat` 仍按需精读，`find` 仍可关键词定位旧记忆。
- `ls` 按 mtime 倒序取前 N 条，`--limit` 拿到的是每个作用域最近的 N 条。这个语义由
  `docs/DESIGN.md` 的 `ls` 契约和 `internal/cli/cli_test.go` 的
  `TestLsLimitKeepsNewestPerScope` 钉住。
- `--limit` 截断不是隐藏状态：`internal/cli/ls.go` 输出
  `<scope> 还有 N 条未显示（增大 --limit 或省略 --limit 查看全部）`，并由
  `internal/cli/cli_test.go` 的 `TestLsLimitPerScope` 覆盖文本/stderr 截断提示。
- 选 20 不是理论最优，只是基于本机快照取的第一档常数：global 130 条、项目 7 条时，
  `stele ls --scope all` 全量 stdout 为 32387 字节，`--limit 20` stdout 为 5808 字节。它的目标是
  把第一道扫描压到小常数，不是声称 20 条一定够。
- 只改提示层和 skill，不新增配置、遥测、hook 或 MCP。

## 后果

- 规则段变长，但仍远小于 dsh 的 65536 字节预算；本机安装后的偏移与字节数记录在
  `docs/research/adoption.md`，不固化进 ADR。
- 已有主档要重新运行 `stele rules install` 才会更新规则段；skill 要重新运行 `stele skill install`。
  旧块不会自动失效。自查方式：`stele rules install --dry-run` 若报告将替换规则段，说明主档里的
  块仍是旧内容；`stele skill status` 会显示内嵌 skill 是否落后。实测证据见
  `docs/research/adoption.md` 的实测快照。
- `--limit 20` 仍可能漏掉很久没更新但仍相关的记忆。本次受控观察没有启用限流，所以不构成
  漏检证据。漏掉旧条目的观察继续保留在 `docs/research/adoption.md` 的待验证项里。
- 本次观察环境是新建空 git 仓库，project 侧为 0 条，只观察到 global 侧限流成本；project 侧超过
  20 条后被截断的实际效果仍待观察。
- 如果后续观察到真实漏检，不再靠加大默认 limit 硬扛，而应另立 ADR 重新设计发现入口。
