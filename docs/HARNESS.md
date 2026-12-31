# 五个 harness 的适配结论

调研记录（含证据与置信度）在 `docs/research/`：`claude.md`、`codex.md`、`dsh.md`、`agy.md`、`omp.md`。

## 关键发现

这台机器上已经存在一个事实上的共享中枢，`stele` 只是插进去，不新建接口：

```
~/.agents/AGENTS.md                 唯一规则主档（2026-12-31 实测 136251 字节）
  ├─ ~/.claude/CLAUDE.md            109 字节，就是 @~/.agents/AGENTS.md
  ├─ ~/.codex/AGENTS.md             软链
  ├─ ~/.dsh/AGENTS.md               软链（只读前 65536 字节）
  └─ omp                            <repo-rules> 全文注入

~/.agents/skills/<name>/SKILL.md    唯一 skill 源
  ├─ ~/.claude/skills/<name>        软链（本机 46/64 是软链）
  ├─ ~/.codex/skills/<name>         软链（本机 19/46 是软链）
  └─ omp                            skills.enableAgentsUser = true
```

## 矩阵

| harness | 版本 | 全局规则入口 | skill | shell | `stele` 投递 | 调研置信度 |
|---|---|---|---|---|---|---|
| Claude Code | 2.1.335 | `CLAUDE.md` → `@import` 主档 | `~/.claude/skills`（软链） | 有 | 规则 + skill | 高（本机实测） |
| Codex CLI | 本机已装 | `~/.codex/AGENTS.md` → 软链主档；项目链预算本机 163840 | `~/.codex/skills`（软链） | 有 | 规则 + skill | 高（本机实测） |
| dsh / dsh-tui | 0.2.2-rc.5 | `~/.dsh/AGENTS.md` → 软链主档，**只读前 65536 字节** | 未发现支持 | 有（danger-full-access） | 只投规则，必须靠前 | 中（未能 `--dump-config`） |
| agy (Antigravity) | **本机未安装** | 自动发现 `GEMINI.md`/`AGENTS.md`；单文件 24KB、always-on 20k token | `config/skills`（本机不存在，仅内置 13 个） | 有 | 规则 + skill | 低（无二进制可验） |
| omp | 19.6.0 | 主档全文进 `<repo-rules>` | `~/.agents/skills`（原生读） | 有 | 规则 + skill | 高（`render-system` 自证） |

## 三条硬约束

0. **入口是前置条件，不是安装产物。** `~/.codex/AGENTS.md`、`~/.dsh/AGENTS.md` 两条软链与
   `~/.claude/CLAUDE.md` 的 `@~/.agents/AGENTS.md` 要自己建；`install.sh` 不碰别的 harness
   的规则入口与配置文件（skill 软链另算），只检测并打印命令（`tests/acceptance.sh` 第 4 步
   自己造出这三条入口再验证解析）。
1. **规则段必须靠前。** dsh 的预算 65536 字节、截尾；本机主档 2026-12-31 实测 136251 字节。
   构建资产 `internal/rules/AGENTS.md.block` 为 1077 字节（含尾随换行），`DefaultBlock` 安装时
   裁掉尾随换行，安装进主档的规则段本体为 1076 字节。v0.8.1 已把本机 960 字节旧块从偏移 754
   换成新块，主档到 136251 字节、规则段结束偏移 1830，仍在预算内；四个已装 harness 已确认可见，
   agy 因未安装仅为推断/待验证。若追加到末尾，dsh 看不到。
2. **skill 只放一份。** `~/.agents/skills/stele/SKILL.md`，其余靠软链。复制四份必然漂移。
   唯一的例外是 Windows：没开开发者模式时建不了软链，`stele skill install` 会在
   harness 目录复制一份并留下 `.stele-managed` 标记。那份归 stele 管，每次 install
   都用内嵌内容刷新，不会漂成第四个版本；卸载也只按标记撤自己那份。
3. **不碰 hook。** Claude 的 hooks、Codex 的 `hooks.json`、dsh 的桥接 `configPath`（指向 `~/.orca/agent-hooks/dsh-hooks.json`）都已归 Orca 管。抢这条通道会与 Orca 冲突，而 `stele` 不需要它。

## 已完成的验收（隔离环境，未改真实配置）

用 `HOME=/tmp/fakehome` 造了一个只含 `.agents/AGENTS.md` + `.agents/skills/stele/SKILL.md` 的假家目录，跑了 `omp render-system`：

- `<repo-rules>` 段里出现 `<!-- stele:start -->` 整段规则（1 处，位于主档第 759 字节处，规则段本体 903 字节，远小于 dsh 的 65536 预算）
- `<skills>` 清单里出现 `- stele: 跨 Agent 的持久记忆…`，说明 omp 直接读 `~/.agents/skills`

其余四个是**文件级验证**，没有跑真实会话：Claude 走 `CLAUDE.md` 的 `@import`、Codex 与 dsh 走 `~/.codex/AGENTS.md` / `~/.dsh/AGENTS.md` 软链，三者都指向同一份文件，路径解析已逐个确认（`readlink` 全部指向 `~/.agents/AGENTS.md`）。agy 本机未安装，无法验证。

## 各 harness 的验证命令

```sh
# omp：唯一能自证注入内容的（把真实系统提示打出来）
omp render-system | grep -A2 '<repo-rules>'
omp render-system | sed -n '/<skills>/,/<\/skills>/p' | grep stele

# Claude Code
grep -c '@~/.agents/AGENTS.md' ~/.claude/CLAUDE.md
readlink ~/.claude/skills/stele

# Codex
readlink ~/.codex/AGENTS.md ~/.codex/skills/stele
grep -n 'project_doc_max_bytes' ~/.codex/config.toml

# dsh：看 workspace instruction 是否被截断（预算 65536）
python3 -c "import sys;d=open('$HOME/.agents/AGENTS.md','rb').read();i=d.find(b'stele:start');j=d.find(b'stele:end');print('偏移',i,'可见' if j>=0 and j+len(b'stele:end')<=65536 else '不可见/被截断')"

# agy：本机未安装，装了之后看
#   ~/.gemini/AGENTS.md 或项目内 AGENTS.md/GEMINI.md（单文件 <24000 字节）
```

## 已知的不确定项

- dsh 是否支持 MCP、是否支持别的 skill 机制：`dsh --profile dsh-tui --dump-config` 会写 profile 的 `cordis.yml`，在只读环境下报 `EPERM`，因此**没有验证**。设计上不依赖这两点。
- agy 全部结论来自配置与随包文档，本机没有可执行文件；`agy` 装在别的机器上需要重新验一遍规则文件落点。
- `autoMemoryDirectory` 在 Claude Code 2.1.335 的确切语义未验证——但 `stele` 不使用它，不影响结论。

## 真机验收记录（2026-12-17）

首次安装到本机后的实测结果，全部可复现：

| 检查项 | 结果 |
| --- | --- |
| 变更面 | 只动 4 处：`~/.local/bin/stele`、`~/.agents/skills/stele/`、两条 harness 软链、`~/.agents/AGENTS.md` 插 777 字节规则段 |
| 主档改动 | 与安装前备份逐行 diff：+12 行 / -0 行，仅规则段本身 |
| 其它配置文件 | `~/.claude/settings.json`、`~/.codex/config.toml`、`~/.codex/hooks.json` 哈希未变 |
| `~/.claude.json` | 哈希有变，但**与安装无关**：mtime 17:34:24 早于安装时刻 17:36:38，内容无 stele 字样，且有 `.claude.json.tmp.*` 写入文件——是 Claude/Orca 自己的会话状态在写 |
| 规则段位置 | 偏移 759 字节，远小于 dsh 的 65536 预算；`omp render-system` 里 `<repo-rules>` 与 `<skills>` 同时出现规则段与 `- stele:` 条目 |
| 端到端 | 会话技能目录即时出现 `stele`；`add`/`ls`/`cat`/`doctor` 全部通过，`doctor` exit 0 |

### 装机后立刻暴露的两个问题

1. **标题带空格时 id 解析不一致**：`add --title "带 空格 标题"` 落盘为
   `带_空格_标题.md`，而 `ls` 显示的 id 与标题原文不同——照标题 `cat` 会报
   「记忆不存在」。已修（见 CHANGELOG）。
2. **`~/.agents/.skill-lock.json` 不是权威清单**：锁里只有 44 个技能，磁盘上有 131 个，
   说明它是安装台账而非会清理未知目录的清单。手工放 `~/.agents/skills/stele` 与
   现有 87 个做法一致，不会被技能管理器清掉。

### 卸载可逆性

`install.sh --uninstall` 把主档逐字节还原到安装前状态（验收脚本第 7 步断言；`verify.sh` 第 8 步另断言大前言时的预算外警告）。
注意基线必须是「未装过规则段且空行规范」的文件：从真实主档剥段后要归一连续空行，
否则会差一个字节——那是基线不干净，不是产品缺陷。
