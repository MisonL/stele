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

# 落点开关必须是绝对路径：相对路径会按调用者当前目录解释，规则段就可能被写进
# 正在克隆的仓库里。（Windows 下 sh 也可能是 C:/... 形式，一并放过。）
is_abs() { case "$1" in /*|[A-Za-z]:[/\\]*) return 0 ;; *) return 1 ;; esac; }
check_abs() {
  is_abs "$2" || {
    printf 'install.sh: %s 必须是绝对路径（当前是 %s）\n' "$1" "$2" >&2
    exit 2
  }
}
check_abs AGENTS_HOME "$AGENTS_HOME"
check_abs STELE_BIN_DIR "$BIN_DIR"
check_abs CLAUDE_SKILLS "$CLAUDE_SKILLS"
check_abs CODEX_SKILLS "$CODEX_SKILLS"

say() { printf '%s\n' "$*"; }
run() {
  if [ "$DRY" -eq 1 ]; then say "  [dry-run] $*"; else "$@"; fi
}

# rules_target 选出用来执行规则段操作的二进制。
# 首选仓库里刚构建的那个：装好后它会被复制到 $BIN_DIR，所以两者本该是同一个；
# 但 dry-run 不会执行安装步骤，那时 $BIN_DIR 里可能是别的（甚至更老的）版本。
# 都没有就明确失败——绝不能用 python3 或临时正则代替，那正是要消灭的东西。
rules_target() {
  if [ -x "$HERE/stele" ]; then
    echo "$HERE/stele"
    return 0
  fi
  if [ -x "$BIN_DIR/stele" ]; then
    echo "$BIN_DIR/stele"
    return 0
  fi
  return 1
}

# 卸载时挑一个**真的支持某个子命令**的二进制：仓库里可能留着旧构建，机器上装的
# 也可能太老。按候选逐个探测（status 都只读；不认识该子命令的老版本会 exit 2）。
# harness_residue <落点目录>：该 harness 落点是否还有 stele 装的残留。
# 我们放的要么是指向规范目录（…/skills/stele）的软链，要么是复制目录（里面有 SKILL.md）；
# 指向别处的软链是用户自己的，不算残留（提示他删自己的链接是误导），也不算「已卸干净」的
# 反例——它本来就不是我们装的。
harness_residue() {
  _hr_path="$1/stele"
  if [ -L "$_hr_path" ]; then
    _hr_target=$(readlink "$_hr_path" 2>/dev/null || true)
    case "$_hr_target" in
      */skills/stele) return 0 ;;
    esac
    return 1
  fi
  [ -f "$_hr_path/SKILL.md" ]
}

# probe_target <子命令> <候选...>：按给定顺序挑一个真支持该子命令的二进制。
# 退出码 2 才是「不认识这个子命令」；0/1 都算支持（1 可能是 HOME 未设置之类的
# 运行错误，那要让真正的卸载命令报出真原因，而不是误报「找不到」）。
# POSIX sh 没有 local，_probe_* 会留在脚本作用域——这里只用一次。
probe_target() {
  _probe_sub=$1
  shift
  for _probe_cand in "$@"; do
    if [ -x "$_probe_cand" ]; then
      # 必须用 || 接住返回码：单独成行的命令在 set -e 下返回非 0 就直接终止
      # 子 shell，dash 里 case $? 与下一轮候选都跑不到（实测 Linux 上回退失效、
      # macOS bash 正常）。
      _probe_rc=0
      "$_probe_cand" "$_probe_sub" status >/dev/null 2>&1 || _probe_rc=$?
      case "$_probe_rc" in
        2) : ;;
        *) echo "$_probe_cand"; return 0 ;;
      esac
    fi
  done
  return 1
}

if [ "$UNINSTALL" -eq 1 ]; then
  if [ "$DRY" -eq 1 ]; then say "stele 卸载（dry-run）"; else say "stele 卸载"; fi
elif [ "$DRY" -eq 1 ]; then
  say "stele 安装（dry-run）"
else
  say "stele 安装"
fi

if [ "$UNINSTALL" -eq 1 ]; then
  say "- 移除规则段"
  # 老二进制没有 rules 子命令时不能硬跑：set -e 会让脚本在这里中止，
  # skill 卸载与收尾提示都不会执行。
  # 顺序沿用原来的 rules_target：先看装好的那个，仓库里的构建可能更旧。
  # 真没东西可卸（没有支持子命令的二进制，也确实没有残留）时仍算成功；
  # 但明明有规则段/已装的 skill 却卸载不了，必须非 0——不能提示手工清理完还报成功。
  UNINSTALL_LEFT=0
  if RB=$(probe_target rules "$BIN_DIR/stele" "$HERE/stele"); then
    run "$RB" rules uninstall --agents-file "$RULES"
  else
    if [ -f "$RULES" ] && grep -q 'stele:start' "$RULES" 2>/dev/null; then
      UNINSTALL_LEFT=1
    fi
    say "  找不到支持 rules 子命令的 stele 二进制；可从仓库重新构建后运行 stele rules uninstall"
  fi
  say "- 移除 skill 与各 harness 的接入口"
  if RB=$(probe_target skill "$HERE/stele" "$BIN_DIR/stele"); then
    run "$RB" skill uninstall
  else
    # 没有支持 skill 子命令的二进制（用户先删了程序，或装的是太老的版本）：
    # 只能提示手工清理。
    if [ -e "$SKILL_DIR/SKILL.md" ] || harness_residue "$CLAUDE_SKILLS" || harness_residue "$CODEX_SKILLS"; then
      UNINSTALL_LEFT=1
    fi
    say "  找不到支持 skill 子命令的 stele 二进制，请手动删除 $SKILL_DIR/SKILL.md"
    say "  以及 $CLAUDE_SKILLS/stele、$CODEX_SKILLS/stele 两处接入口（软链或复制目录）"
  fi
  say "- 保留：$BIN_DIR/stele 与 ~/.stele（记忆在里面，需要彻底清理时手动删）"
  if [ "$UNINSTALL_LEFT" -ne 0 ]; then
    say "未完全卸载：上面列出的内容需要手工清理（见上）；清理后可重跑 ./install.sh --uninstall 确认。"
    exit 1
  fi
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
    "$RB" skill install --dry-run || { echo "  skill 计划生成失败" >&2; exit 1; }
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

# harness 规则入口不在 install.sh 的职责里（不碰别的 harness 的规则入口与配置文件），
# 但新机器上少了它们等于「装了却读不到规则」。这里只检测 + 给出可直接粘贴的命令。
#
# 检测看的是「真的读得到规则段」而不是「文件存在」：软链指错地方、复制了一份旧主档、
# CLAUDE.md 里只有一句被注释掉的 @import，都算缺——否则就是本段要消灭的那种「假就绪」。
say ""
say "- 各 harness 的规则入口（stele 不新建这些文件，只提示）"
missing=0
if ! grep -q 'stele:start' "$HOME/.codex/AGENTS.md" 2>/dev/null; then
  missing=1
  say "  Codex CLI 缺入口：mkdir -p '$HOME/.codex' && ln -sfn '$RULES' '$HOME/.codex/AGENTS.md'"
fi
if ! grep -q 'stele:start' "$HOME/.dsh/AGENTS.md" 2>/dev/null; then
  missing=1
  say "  dsh / dsh-tui 缺入口：mkdir -p '$HOME/.dsh' && ln -sfn '$RULES' '$HOME/.dsh/AGENTS.md'"
fi
# Claude 只认真正的 import 行（注释里的不算）；自定义 AGENTS_HOME 时也不拿默认路径顶替。
claude_ok=0
if [ -f "$HOME/.claude/CLAUDE.md" ]; then
  if grep -qxE "[[:space:]]*@$(printf '%s' "$RULES" | sed 's/[.[\*^$()+?{|]/\\&/g')[[:space:]]*" "$HOME/.claude/CLAUDE.md" 2>/dev/null; then
    claude_ok=1
  elif [ "$RULES" = "$HOME/.agents/AGENTS.md" ] \
    && grep -qxE "[[:space:]]*@~/.agents/AGENTS.md[[:space:]]*" "$HOME/.claude/CLAUDE.md" 2>/dev/null; then
    claude_ok=1
  fi
fi
if [ "$claude_ok" -eq 0 ]; then
  missing=1
  say "  Claude Code 缺 import：mkdir -p '$HOME/.claude'，并在 CLAUDE.md 里加一行 @$RULES"
fi
if [ "$missing" -eq 0 ]; then
  say "  三条入口都在（codex / dsh 软链 + claude import）"
else
  say "  以上只是提示，命令由你确认后执行；stele 不会自动改别的 harness 的规则入口与配置文件（skill 软链另算）。"
fi

say ""
say "完成。验证："
say "  stele ls; stele doctor"
say "  stele rules status              # 规则段位置与状态"
say "  omp render-system | grep -A2 '<repo-rules>'   # omp 侧注入确认"
# dsh/dsh-tui 只读主档前 65536 字节：规则段是否可见取决于插入位置，不能无条件
# 宣称「在前部」。用 rules status --json 的 offset 判断（dry-run 时没有真跑，
# 也就没有可判断的偏移）。
if [ "$DRY" -eq 0 ]; then
  say ""
  "$BIN_DIR/stele" rules status --agents-file "$RULES" | sed 's/^/  /'
  # 纯 POSIX 解析，不引入 python3：安装链刻意只依赖 Go 与已装好的二进制。
  OFFSET=$("$BIN_DIR/stele" rules status --agents-file "$RULES" --json 2>/dev/null \
    | sed -n 's/.*"offset":\(-*[0-9][0-9]*\).*/\1/p' | head -1)
  [ -n "$OFFSET" ] || OFFSET=-1
  if [ "$OFFSET" -ge 0 ] && [ "$OFFSET" -lt 65536 ]; then
    say "规则段在偏移 $OFFSET 字节，在 dsh 只读的前 65536 字节预算内。"
  elif [ "$OFFSET" -ge 65536 ]; then
    say "注意：规则段在偏移 $OFFSET 字节，超出 dsh/dsh-tui 只读的前 65536 字节预算——"
    say "      dsh 侧看不到它。把主档第一个二级标题前移，或换一份更短的主档。"
  fi
fi
