#!/bin/sh
# stele 安装脚本：放进二进制、装一个 skill、往共享主档插一段规则。
# 不注册 hook，不写 MCP 配置，不碰任何仓库里的文件。
#
#   ./install.sh              # 安装
#   ./install.sh --dry-run    # 只打印将要做的事
#   ./install.sh --uninstall  # 移除（保留 ~/.stele 里的记忆）
#
# 规则段的插入/移除由 stele 自己完成（stele rules install/uninstall）：
# 没有宿主依赖，规则块随二进制内嵌。
set -eu

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
DRY=0
UNINSTALL=0
for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY=1 ;;
    --uninstall) UNINSTALL=1 ;;
    -h|--help) sed -n '2,10p' "$0"; exit 0 ;;
    *) echo "未知参数：$arg" >&2; exit 2 ;;
  esac
done

AGENTS_HOME=${AGENTS_HOME:-$HOME/.agents}
RULES="$AGENTS_HOME/AGENTS.md"
SKILL_DIR="$AGENTS_HOME/skills/stele"
BIN_DIR=${STELE_BIN_DIR:-$HOME/.local/bin}
CLAUDE_SKILLS=${CLAUDE_SKILLS:-$HOME/.claude/skills}
CODEX_SKILLS=${CODEX_SKILLS:-$HOME/.codex/skills}
# skill 的内容随二进制内嵌，落点由 stele 自己解析；脚本只负责把上面这几个
# 变量传下去（AGENTS_HOME / CLAUDE_SKILLS / CODEX_SKILLS 的覆盖才继续生效）。
export STELE_SKILL_DIR="$SKILL_DIR"
export STELE_CLAUDE_SKILLS="$CLAUDE_SKILLS"
export STELE_CODEX_SKILLS="$CODEX_SKILLS"

say() { printf '%s\n' "$*"; }
run() {
  if [ "$DRY" -eq 1 ]; then say "  [dry-run] $*"; else "$@"; fi
}

# rules_target 选出用来执行规则段操作的二进制：
# 卸载时机器上通常已经有 ~/.local/bin/stele；全新安装则用刚构建的那个。
# 都没有就明确失败——绝不能用 python3 或临时正则代替，那正是要消灭的东西。
rules_target() {
  if [ -x "$BIN_DIR/stele" ]; then
    echo "$BIN_DIR/stele"
    return 0
  fi
  if [ -x "$HERE/stele" ]; then
    echo "$HERE/stele"
    return 0
  fi
  return 1
}

# 卸载时挑一个**真的支持 skill 子命令**的二进制：仓库里可能留着旧构建，
# 机器上装的也可能太老。按候选逐个探测（skill status 只读；不支持时 exit 2）。
uninstall_target() {
  for cand in "$HERE/stele" "$BIN_DIR/stele"; do
    if [ -x "$cand" ] && "$cand" skill status > /dev/null 2>&1; then
      echo "$cand"
      return 0
    fi
  done
  return 1
}

if [ "$DRY" -eq 1 ]; then say "stele 安装（dry-run）"; else say "stele 安装"; fi

if [ "$UNINSTALL" -eq 1 ]; then
  say "- 移除规则段"
  if RB=$(rules_target); then
    run "$RB" rules uninstall --agents-file "$RULES"
  else
    say "  找不到 stele 二进制，无法移除规则段；可从仓库重新构建后运行 stele rules uninstall"
  fi
  say "- 移除 skill 与各 harness 的接入口"
  if RB=$(uninstall_target); then
    run "$RB" skill uninstall
  else
    # 没有支持 skill 子命令的二进制（用户先删了程序，或装的是太老的版本）：
    # 只能提示手工清理。
    say "  找不到支持 skill 子命令的 stele 二进制，请手动删除 $SKILL_DIR/SKILL.md"
    say "  以及 $CLAUDE_SKILLS/stele、$CODEX_SKILLS/stele 两条软链"
  fi
  say "- 保留：$BIN_DIR/stele 与 ~/.stele（记忆在里面，需要彻底清理时手动删）"
  exit 0
fi

if [ ! -x "$HERE/stele" ]; then
  say "- 仓库根没有编译好的 stele，先构建"
  if [ "$DRY" -eq 1 ]; then
    say "  [dry-run] go build -o $HERE/stele ./cmd/stele"
  else
    ( cd "$HERE" && GOCACHE="${GOCACHE:-${TMPDIR:-/tmp}/stele-gocache}" go build -o "$HERE/stele" ./cmd/stele ) \
      || { echo "构建失败；请先执行 go build -o stele ./cmd/stele" >&2; exit 1; }
  fi
fi

say "- 安装二进制到 $BIN_DIR/stele"
run mkdir -p "$BIN_DIR"
run install -m 0755 "$HERE/stele" "$BIN_DIR/stele"

say "- 安装 skill 到 $SKILL_DIR 并接进各 harness（存在才接）"
if [ "$DRY" -eq 1 ]; then
  # dry-run 不要求二进制就位：全新 checkout 上也要能跑。
  # 有二进制就直接让它报计划（--dry-run 只读不写；不能套 run——run 在 dry-run 下只回显）。
  if RB=$(rules_target); then
    "$RB" skill install --dry-run || say "  （skill 计划生成失败，跳过）"
  else
    say "  [dry-run] stele skill install"
  fi
else
  RB=$(rules_target) || { echo "找不到 stele 二进制" >&2; exit 1; }
  "$RB" skill install
fi

say "- 往共享主档插规则段（${RULES}）"
if [ "$DRY" -eq 1 ]; then
  # dry-run 只打印计划，不要求二进制已就位：全新 checkout 上也要能跑。
  say "  [dry-run] stele rules install --agents-file $RULES"
else
  RB=$(rules_target) || { echo "找不到 stele 二进制" >&2; exit 1; }
  "$RB" rules install --agents-file "$RULES"
fi

say ""
say "完成。验证："
say "  stele ls; stele doctor"
say "  stele rules status              # 规则段位置与状态"
say "  omp render-system | grep -A2 '<repo-rules>'   # omp 侧注入确认"
say "规则段体积小（约 0.8KB），远小于 dsh 的 65536 字节预算，位置在文件前部。"
if [ "$DRY" -eq 0 ]; then
  say ""
  "$BIN_DIR/stele" rules status --agents-file "$RULES" | sed 's/^/  /'
fi
