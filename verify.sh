#!/bin/sh
# stele 一键验收。全部在临时目录里跑，不碰 ~/.stele 与任何 harness 配置。
#   ./verify.sh          # 正常跑
#   ./verify.sh --quick  # 跳过 -race（省时间）
set -eu

# git 的重定向变量会改写到别处（GIT_DIR/GIT_WORK_TREE/...）：本脚本里会 git init 与
# remote add，不清掉就可能作用到调用者的真实仓库上（acceptance.sh / versioning.sh 同样处理）。
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR

HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
QUICK=0
case "${1:-}" in
  --quick) QUICK=1 ;;
  "") : ;;
  *)
    printf 'verify.sh: 未知参数 %s\n用法: ./verify.sh [--quick]\n' "$1" >&2
    exit 2
    ;;
esac

# Go 的缓存目录可能已有值却不可写（外置盘、只读挂载、他人创建的缓存），
# 这时直接构建会报 "operation not permitted"。探测不可写就换临时目录。
cache=${GOCACHE:-$(go env GOCACHE 2>/dev/null || true)}
if [ -z "$cache" ] || ! ( mkdir -p "$cache" 2>/dev/null && [ -w "$cache" ] ); then
  cache=${TMPDIR:-/tmp}/stele-gocache
  mkdir -p "$cache" 2>/dev/null || true
fi
GOCACHE=$cache
export GOCACHE GOTMPDIR=${TMPDIR:-/tmp}

# 先确认 HERE 真的是仓库根：脚本被复制到别处时 dirname 推导会指向 /，
# 后面 cp -R "$HERE" 就会去复制整个文件系统根。
[ -f "$HERE/internal/rules/AGENTS.md.block" ] && [ -f "$HERE/install.sh" ] || {
  printf '找不到仓库根（HERE=%s）；请从仓库内运行本脚本\n' "$HERE" >&2
  exit 1
}

# python3 是验收脚本的硬依赖（冷启动计时与 JSON 取字段）：macOS 自带，
# Linux 发行版一般自带，CI runner 也有。缺它就早说清楚，别让脚本在
# 中途报一句看不懂的错。
command -v python3 > /dev/null 2>&1 || {
  printf 'verify.sh 需要 python3（冷启动计时与 JSON 取字段用）\n' >&2
  exit 2
}

WORK=$(mktemp -d "${TMPDIR:-/tmp}/stele-verify.XXXXXX")
trap 'rm -rf "$WORK"' EXIT

step=0
say() { step=$((step + 1)); printf '\n== %d/9 %s ==\n' "$step" "$1"; }
die() { printf '  失败：%s\n' "$1" >&2; exit 1; }

say "构建"
( cd "$HERE" && go build -o "$WORK/stele" ./cmd/stele ) || die "go build 失败"
"$WORK/stele" version > /dev/null || die "二进制无法执行"
printf '  %s\n' "$("$WORK/stele" version)"

say "静态检查"
( cd "$HERE" && go vet ./... ) || die "go vet 报错"

say "单元测试"
if [ "$QUICK" -eq 1 ]; then
  ( cd "$HERE" && go test ./... ) || die "单元测试失败"
else
  ( cd "$HERE" && go test -race ./... ) || die "单元测试（-race）失败"
fi

say "冷启动"
start=$(python3 -c 'import time;print(int(time.time()*1000))')
i=0
while [ $i -lt 20 ]; do "$WORK/stele" version > /dev/null; i=$((i + 1)); done
end=$(python3 -c 'import time;print(int(time.time()*1000))')
per=$(( (end - start) / 20 ))
printf '  20 次平均 %s ms\n' "$per"
# 门禁 50ms：设计目标是 20ms（README 的实测值），但 CI runner 更慢，
# 按 20ms 卡会误报——目标与门禁的差写在 README 与 DESIGN 里。
[ "$per" -le 50 ] || die "冷启动太慢（${per}ms > 50ms；设计目标 20ms）"

# 用临时 STELE_HOME + 临时 git 仓库，完全隔离。
export STELE_HOME="$WORK/home"
REPO="$WORK/repo"
mkdir -p "$REPO"
( cd "$REPO" && git init -q . && git remote add origin git@github.com:example/demo-repo.git )

say "读写往返"
STELE="$WORK/stele"
cd "$REPO"
"$STELE" add --title "发版审批人" --when "涉及生产发布时触发" "本项目发版前必须由小周审批。" > /dev/null || die "add 失败"
"$STELE" ls | grep -q "发版审批人" || die "列表里没有新条目"
file=$("$STELE" ls --json | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["id"])')
etag=$("$STELE" cat "$file" --json | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["etag"])')
"$STELE" cat "$file" | grep -q "小周" || die "cat 读不到正文"
"$STELE" find 审批人 | grep -q "$file" || die "find 没有命中"
printf '  列表 / cat / find 通过（id=%s etag=%s）\n' "$file" "$etag"

say "编辑与 etag 冲突拒绝"
if "$STELE" edit "$file" "新的正文" > /dev/null 2>&1; then
  die "无 etag 的编辑被允许了"
fi
if "$STELE" edit "$file" --etag deadbeefdead "新的正文" > /dev/null 2>&1; then
  die "错误 etag 的编辑被允许了"
fi
"$STELE" edit "$file" --etag "$etag" "改为走 CI 自动审批。" > /dev/null || die "正确 etag 的编辑失败"
"$STELE" cat "$file" | grep -q "CI 自动审批" || die "编辑没生效"
etag=$("$STELE" cat "$file" --json | python3 -c 'import json,sys;print(json.load(sys.stdin)[0]["etag"])')
printf '  无 etag 与错 etag 均被拒，正确 etag 通过\n'

say "密钥拦截与删除"
# 必须带 --no-when（否则先被用法错误拦下 exit 2，根本走不到内容扫描，
# 这一格在验收里等于空的），并断言错误里说的是「密钥」而不是用法问题。
secret_out=$("$STELE" add --title "测试凭证" --no-when "token: ghp_0123456789abcdefghijklmnopqrstuvwx" 2>&1) \
  && die "GitHub token 没有被拦截"
case "$secret_out" in
  *密钥*) : ;;
  *) die "密钥拦截的错误信息应说明是密钥问题：$secret_out" ;;
esac
rm_out=$("$STELE" rm "$file" 2>&1) && die "没有 etag 的删除被允许了"
case "$rm_out" in
  *etag*|*ETag*) : ;;
  *) die "缺 etag 的删除应说明缺 etag：$rm_out" ;;
esac
"$STELE" rm "$file" --etag "$etag" > /dev/null || die "正确 etag 的删除失败"
"$STELE" ls | grep -q "发版审批人" && die "删除后列表里还有条目"
printf '  密钥被拦、删除需要 etag\n'

say "规则段往返（Go 实现，安装脚本的唯一路径）"
printf '# 主档\n\n## 第一节\n内容\n' > "$WORK/AGENTS.md"
cp "$WORK/AGENTS.md" "$WORK/AGENTS.orig.md"
"$STELE" rules install --agents-file "$WORK/AGENTS.md" > /dev/null \
  || die "规则段安装失败"
grep -q 'stele:start' "$WORK/AGENTS.md" || die "规则段没插进去"
"$STELE" rules install --agents-file "$WORK/AGENTS.md" > /dev/null \
  || die "重复安装失败"
[ "$(grep -c 'stele:start' "$WORK/AGENTS.md")" = "1" ] || die "重复安装产生了两段规则"
"$STELE" rules uninstall --agents-file "$WORK/AGENTS.md" > /dev/null \
  || die "规则段卸载失败"
cmp -s "$WORK/AGENTS.md" "$WORK/AGENTS.orig.md" || die "卸载后没有逐字节还原"
"$STELE" rules status --agents-file "$WORK/AGENTS.md" --json | grep -q '"present":false' \
  || die "status 应报告规则段不存在"

# 主档第一个二级标题在 65536 字节之外：dsh 看不到规则段，必须给警告（exit 0，提示走 stderr）。
BIG="$WORK/AGENTS.big.md"
python3 -c 'import sys; open(sys.argv[1], "w").write("前言内容\n" * 20000 + "# 标题\n\n内容\n")' "$BIG"
warn=$("$STELE" rules install --agents-file "$BIG" 2>&1 >/dev/null) \
  || die "大前言主档的安装不该失败"
case "$warn" in
  *65536*) : ;;
  *) die "规则段落在 dsh 预算之外时应警告：$warn" ;;
esac
off=$("$STELE" rules status --agents-file "$BIG" --json \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["offset"])')
[ "$off" -ge 65536 ] || die "测试数据应让规则段落在预算之外（offset=${off}）"
printf '  插入 / 幂等 / 卸载逐字节还原 / 预算外警告 通过\n'

say "skill 往返（装 / 幂等 / 状态 / 卸载）"
SKILL_HOME="$WORK/skillhome"
mkdir -p "$SKILL_HOME/claude" "$SKILL_HOME/codex"
SKILL_DIR="$SKILL_HOME/agents/skills/stele"
STELE_SKILL_DIR="$SKILL_DIR" STELE_CLAUDE_SKILLS="$SKILL_HOME/claude" \
  STELE_CODEX_SKILLS="$SKILL_HOME/codex" "$STELE" skill install > /dev/null \
  || die "skill 安装失败"
[ -f "$SKILL_DIR/SKILL.md" ] || die "SKILL.md 没装上"
STELE_SKILL_DIR="$SKILL_DIR" STELE_CLAUDE_SKILLS="$SKILL_HOME/claude" \
  STELE_CODEX_SKILLS="$SKILL_HOME/codex" "$STELE" skill install > /dev/null \
  || die "skill 重复安装失败"
STELE_SKILL_DIR="$SKILL_DIR" STELE_CLAUDE_SKILLS="$SKILL_HOME/claude" \
  STELE_CODEX_SKILLS="$SKILL_HOME/codex" "$STELE" skill status --json \
  | grep -q '"current":true' || die "status 应报告内容与当前版本一致"
STELE_SKILL_DIR="$SKILL_DIR" STELE_CLAUDE_SKILLS="$SKILL_HOME/claude" \
  STELE_CODEX_SKILLS="$SKILL_HOME/codex" "$STELE" skill uninstall > /dev/null \
  || die "skill 卸载失败"
[ ! -e "$SKILL_DIR/SKILL.md" ] || die "卸载后 SKILL.md 还在"
[ ! -e "$SKILL_HOME/claude/stele" ] || die "卸载后 claude 软链还在"
[ ! -L "$SKILL_HOME/claude/stele" ] || die "卸载后 claude 软链还在（悬挂软链 -e 查不出来）"
printf '  装 / 幂等 / 状态 / 卸载 通过\n'

printf '\n全部通过\n'
