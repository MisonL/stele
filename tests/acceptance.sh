#!/bin/sh
# 隔离验收：在临时 HOME 里完整跑一遍安装，验证五个 harness 的投递面。
# 全程不碰真实家目录；结束时对比真实 AGENTS.md 的哈希确认零改动。
set -eu

# 隔离：install.sh 与 stele 的落点开关优先级高于 HOME（AGENTS_HOME 等本来就是
# 给用户改落点用的）。调用者环境里只要残留一个 AGENTS_HOME，本脚本就会把规则段
# 写进真实家目录——而且中途 die 时不会走卸载，残留留在那儿。全部显式清掉。
unset AGENTS_HOME STELE_BIN_DIR CLAUDE_SKILLS CODEX_SKILLS \
      STELE_SKILL_DIR STELE_CLAUDE_SKILLS STELE_CODEX_SKILLS STELE_AGENTS_FILE
# 同理：本脚本要在临时副本里跑 git（init / remote add / status），调用环境残留
# GIT_DIR 之类会让这些命令作用到用户的真实仓库上（与 tests/versioning.sh 同一手法）。
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR STELE_HOME

HERE=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
# 先确认 HERE 真的是仓库根：脚本被复制到别处时 dirname 推导会指向 /，
# 后面 cp -R "$HERE" 就会去复制整个文件系统根。
[ -f "$HERE/internal/rules/AGENTS.md.block" ] && [ -f "$HERE/internal/skill/SKILL.md" ] \
  && [ -f "$HERE/install.sh" ] || {
  printf '找不到仓库根（HERE=%s）；请从仓库内运行本脚本\n' "$HERE" >&2
  exit 1
}

# Go 的缓存目录可能已有值却不可写（外置盘、只读挂载），探测不可写就换临时目录。
# verify.sh 有同样的探测，验收脚本此前没有——GOCACHE 指到只读目录时第 1 步就挂。
cache=${GOCACHE:-$(go env GOCACHE 2>/dev/null || true)}
if [ -z "$cache" ] || ! ( mkdir -p "$cache" 2>/dev/null && [ -w "$cache" ] ); then
  cache=${TMPDIR:-/tmp}/stele-gocache
  mkdir -p "$cache" 2>/dev/null || true
fi
GOCACHE=$cache
export GOCACHE GOTMPDIR=${TMPDIR:-/tmp}

# python3 是硬依赖（洗基线与对照哈希用）：缺了就早说清楚。
command -v python3 > /dev/null 2>&1 || {
  printf 'acceptance.sh 需要 python3（基线清洗与对照用）\n' >&2
  exit 2
}

REAL_AGENTS="$HOME/.agents/AGENTS.md"

# macOS 是 shasum -a 256，Linux 是 sha256sum；两者都取全 64 位比较。
sha256() {
  if command -v sha256sum > /dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}
REAL_HASH=""
if [ -f "$REAL_AGENTS" ]; then
  REAL_HASH=$(sha256 "$REAL_AGENTS")
fi

WORK=$(mktemp -d "${TMPDIR:-/tmp}/stele-accept.XXXXXX")
trap 'rm -rf "$WORK"' EXIT

FAKE="$WORK/home"
mkdir -p "$FAKE/.agents/skills" "$FAKE/.claude/skills" "$FAKE/.codex/skills" "$FAKE/.local/bin"
if [ -f "$REAL_AGENTS" ]; then
  cp "$REAL_AGENTS" "$FAKE/.agents/AGENTS.md"
else
  printf '# 全局约定\n\n## 第一节\n内容\n' > "$FAKE/.agents/AGENTS.md"
fi
# 基线必须是「没装过 stele 的主档」。真实机器上可能已经装过，
# 直接复制会把已有规则段当成安装前状态，卸载后的逐字节比对必然不一致。
python3 - "$FAKE/.agents/AGENTS.md" <<'PY'
import re, sys
path = sys.argv[1]
data = open(path, encoding='utf-8').read()
# 连同紧随其后的换行一起去掉，否则会留下一个空行，
# 安装再卸载后主档就与基线差一个字节。
data = re.sub(r'<!-- stele:start -->.*?<!-- stele:end -->\n?', '', data, flags=re.S)
# 剥掉规则段后可能留下两个连续空行（段前一个、段后一个），
# 而安装的规范形状是段前后各留一个空行。归一后再作基线，
# 否则安装再卸载会比基线多/少一个字节——那是基线不干净，不是产品的问题。
data = re.sub(r'\n{3,}', '\n\n', data)
open(path, 'w', encoding='utf-8').write(data)
PY
cp "$FAKE/.agents/AGENTS.md" "$FAKE/AGENTS.before.md"

step=0
# 步骤总数按脚本里以 say " 开头的行数算：加一步不用再手工改分母（之前写死 9，
# 加了一步后打出「10/9」）。
STEPS=$(grep -cE '^[[:space:]]*say "' "$0" || true)
say() { step=$((step + 1)); printf '\n== %d/%s %s ==\n' "$step" "$STEPS" "$1"; }
die() { printf '  失败：%s\n' "$1" >&2; exit 1; }

say "在仓库副本里构建"
BUILD="$WORK/repo"
cp -R "$HERE" "$BUILD"
( cd "$BUILD" && GOCACHE="${GOCACHE:-${TMPDIR:-/tmp}/stele-gocache}" go build -o stele ./cmd/stele )
"$BUILD/stele" version > /dev/null || die "二进制无法执行"
rm -rf "$BUILD/.git" 2>/dev/null || true

say "假 HOME 里执行 install.sh"
( cd "$BUILD" && HOME="$FAKE" ./install.sh > "$WORK/install.out" 2>&1 ) || die "install.sh 失败"
[ -x "$FAKE/.local/bin/stele" ] || die "二进制未安装"
# harness 规则入口不是安装产物：应提示缺失，且绝不自动创建。
grep -q 'Codex CLI 缺入口' "$WORK/install.out" || die "install.sh 应提示 Codex 缺入口"
grep -q 'ln -sfn' "$WORK/install.out" || die "install.sh 的提示应含可执行的 ln -sfn 命令"
grep -q 'Claude Code 缺 import' "$WORK/install.out" || die "install.sh 应提示 Claude 缺 import"
grep -q '三条入口都在' "$WORK/install.out" && die "全新 HOME 不该报「三条入口都在」"
[ ! -e "$FAKE/.codex/AGENTS.md" ] || die "install.sh 不该自动建 codex 入口"
[ ! -e "$FAKE/.dsh/AGENTS.md" ] || die "install.sh 不该自动建 dsh 入口"
[ ! -e "$FAKE/.claude/CLAUDE.md" ] || die "install.sh 不该自动建 claude CLAUDE.md"
[ -f "$FAKE/.agents/skills/stele/SKILL.md" ] || die "skill 未安装"
[ -L "$FAKE/.claude/skills/stele" ] || die "claude skill 软链未建立"
[ -L "$FAKE/.codex/skills/stele" ] || die "codex skill 软链未建立"
printf '  二进制 / skill / 两条软链 就绪\n'

say "规则段注入位置（dsh 只读前 65536 字节）"
python3 - "$FAKE/.agents/AGENTS.md" <<'PY'
import sys
data = open(sys.argv[1], "rb").read()
i = data.find(b"stele:start")
if i < 0:
    print("  规则段缺失"); sys.exit(1)
if i >= 65536:
    print(f"  规则段起始偏移 {i} 超过 dsh 预算 65536"); sys.exit(1)
print(f"  规则段起始偏移 {i}（< 65536），主档 {len(data)} 字节")
PY
grep -c 'stele:start' "$FAKE/.agents/AGENTS.md" | grep -qx 1 || die "规则段应恰好出现一次"

say "各 harness 的规则入口解析"
printf '# 全局约定\n\n@~/.agents/AGENTS.md\n' > "$FAKE/.claude/CLAUDE.md"
grep -q '@~/.agents/AGENTS.md' "$FAKE/.claude/CLAUDE.md" || die "claude import 缺失"
ln -sfn "$FAKE/.agents/AGENTS.md" "$FAKE/.codex/AGENTS.md"
mkdir -p "$FAKE/.dsh"
ln -sfn "$FAKE/.agents/AGENTS.md" "$FAKE/.dsh/AGENTS.md"
[ "$(readlink "$FAKE/.codex/AGENTS.md")" = "$FAKE/.agents/AGENTS.md" ] || die "codex 软链解析失败"
[ "$(readlink "$FAKE/.dsh/AGENTS.md")" = "$FAKE/.agents/AGENTS.md" ] || die "dsh 软链解析失败"
grep -q 'stele:start' "$FAKE/.codex/AGENTS.md" || die "codex 侧应看见规则段"
grep -q 'stele:start' "$FAKE/.dsh/AGENTS.md" || die "dsh 侧应看见规则段"
printf '  claude=@import  codex=软链  dsh=软链（同一份主档）\n'

say "omp 真实系统提示自证"
if command -v omp > /dev/null 2>&1; then
  # macOS 没有 GNU timeout：有就限时 90 秒，没有就直接跑（这一步会无限等才是问题）。
  OMP_TIMEOUT=""
  if command -v timeout > /dev/null 2>&1; then OMP_TIMEOUT="timeout 90"; fi
  ( cd "$WORK" && HOME="$FAKE" $OMP_TIMEOUT omp render-system > "$WORK/render.txt" 2>/dev/null ) || die "omp render-system 失败"
  grep -q 'stele:start' "$WORK/render.txt" || die "omp 系统提示里没有规则段"
  grep -q '^- stele:' "$WORK/render.txt" || die "omp 技能清单里没有 stele"
  printf '  <repo-rules> 含规则段，<skills> 含 stele 条目\n'
else
  printf '  omp 不在 PATH，跳过（未覆盖）\n'
fi

say "假 HOME 里做一次真实读写"
export STELE_HOME="$FAKE/.stele"
( cd "$FAKE" && mkdir repo && cd repo && git init -q . && git remote add origin git@github.com:accept/test.git )
( cd "$FAKE/repo" && "$FAKE/.local/bin/stele" add --title "验收条目" --when "验收测试时" "内容" > /dev/null )
( cd "$FAKE/repo" && "$FAKE/.local/bin/stele" ls | grep -q "验收条目" ) || die "假 HOME 写入不可见"
printf '  add / ls 通过\n'

say "卸载还原与真实家目录零改动"
( cd "$BUILD" && HOME="$FAKE" ./install.sh --uninstall > /dev/null ) || die "uninstall 失败"
cmp -s "$FAKE/AGENTS.before.md" "$FAKE/.agents/AGENTS.md" || die "卸载后主档未逐字节还原"
[ ! -e "$FAKE/.agents/skills/stele/SKILL.md" ] || die "卸载后 skill 文件还在"
[ ! -L "$FAKE/.claude/skills/stele" ] || die "卸载后 claude skill 软链还在"
[ ! -L "$FAKE/.codex/skills/stele" ] || die "卸载后 codex skill 软链还在"
if [ -n "$REAL_HASH" ]; then
  NOW=$(sha256 "$REAL_AGENTS")
  [ "$NOW" = "$REAL_HASH" ] || die "真实 AGENTS.md 被改动了"
  printf '  卸载逐字节还原；真实 ~/.agents/AGENTS.md 哈希未变\n'
else
  printf '  卸载逐字节还原\n'
fi

say "卸载回退：装好的二进制太老时用仓库里的构建"
# 上一段已把规则段卸干净；重新装一遍，再往 $BIN_DIR 放一个「对 rules status 返回 2
# （不认识子命令）」的假老二进制。install.sh 应当跳过它、改用仓库里的构建，
# 而不是直接说「找不到」把规则段留在主档里。
( cd "$BUILD" && HOME="$FAKE" ./install.sh > /dev/null ) || die "重新安装失败"
mv "$FAKE/.local/bin/stele" "$FAKE/.local/bin/stele.real"
cat > "$FAKE/.local/bin/stele" <<'OLD'
#!/bin/sh
echo "old-binary: $*" >> "$HOME/probe.log"
exit 2
OLD
chmod +x "$FAKE/.local/bin/stele"
( cd "$BUILD" && HOME="$FAKE" ./install.sh --uninstall > /dev/null ) \
  || die "装好的二进制太老时的卸载失败"
grep -q "rules status" "$FAKE/probe.log" || die "install.sh 没探测装好的那个二进制"
cmp -s "$FAKE/AGENTS.before.md" "$FAKE/.agents/AGENTS.md" || die "回退后主档未逐字节还原"
[ ! -e "$FAKE/.agents/skills/stele/SKILL.md" ] || die "回退后 skill 文件还在"
if [ -n "$REAL_HASH" ]; then
  NOW=$(sha256 "$REAL_AGENTS")
  [ "$NOW" = "$REAL_HASH" ] || die "回退卸载改动了真实 AGENTS.md"
fi
printf '  旧二进制被跳过，仓库构建完成卸载并逐字节还原\n'

say "卸载失败要非 0：有残留却找不到支持子命令的二进制"
# 重新装一遍（规则段 + skill 都在），再拿一份没有编译好二进制的 install.sh 去卸载：
# 它只能提示手工清理，但明明有东西没卸掉，退出码不能是 0。
( cd "$BUILD" && HOME="$FAKE" ./install.sh > /dev/null ) || die "再次安装失败"
mkdir -p "$WORK/nobin" "$WORK/emptybin"
cp "$BUILD/install.sh" "$WORK/nobin/install.sh"
cp -R "$BUILD/internal" "$WORK/nobin/internal"
RC=0
( cd "$WORK/nobin" && HOME="$FAKE" STELE_BIN_DIR="$WORK/emptybin" ./install.sh --uninstall > "$WORK/uninst.out" 2>&1 ) || RC=$?
[ "$RC" -ne 0 ] || die "有残留时卸载失败应返回非 0（实际 0）"
grep -q 'stele:start' "$FAKE/.agents/AGENTS.md" || die "卸载失败时不该改动主档"
( cd "$BUILD" && HOME="$FAKE" STELE_BIN_DIR="$FAKE/.local/bin" ./install.sh --uninstall > /dev/null ) \
  || die "收尾卸载失败"
# 真没东西可卸（空 HOME、没有二进制）时仍是 exit 0。
EMPTY_HOME="$WORK/empty-home"
mkdir -p "$EMPTY_HOME"
( cd "$WORK/nobin" && HOME="$EMPTY_HOME" STELE_BIN_DIR="$WORK/emptybin" ./install.sh --uninstall > /dev/null 2>&1 ) \
  || die "没有任何残留时 --uninstall 应 exit 0"
printf '  找到残留时 exit %s，主档未被动，随后正常卸载成功；空 HOME 卸载 exit 0\n' "$RC"

say "dry-run 回退：装好的二进制太老时用仓库里的构建"
# dry-run 不执行安装步骤，$BIN_DIR 里可能还留着老的（不支持 rules/skill 的）版本。
# 这时 install.sh 应该用仓库里的构建，而不是拿老二进制去跑。
rm -f "$FAKE/probe.log"
( cd "$BUILD" && HOME="$FAKE" ./install.sh --dry-run > /dev/null ) \
  || die "dry-run 失败"
if [ -s "$FAKE/probe.log" ]; then
  # 注意：这里只能用假 HOME 里的固定路径——$BIN_DIR 是 install.sh 的变量，
  # 验收脚本里没有它，set -u 下引用会直接中止（macOS 的 bash 3.2 还会把退出码
  # 变成 0，真回归时这道门就不会红）。
  die "dry-run 用上了 $FAKE/.local/bin/stele 里的旧二进制（应当用仓库里的构建）"
fi
printf '  dry-run 用的是仓库里的构建\n'

printf '\n隔离验收全部通过（未触碰真实家目录）\n'
