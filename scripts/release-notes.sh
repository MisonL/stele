#!/bin/sh
# release-notes.sh — 从 CHANGELOG 提取指定版本的发布说明。
#
#   scripts/release-notes.sh 0.4.0            # 打印 [0.4.0] 段的正文
#   scripts/release-notes.sh v0.4.0           # 带 v 前缀也认
#   scripts/release-notes.sh 0.4.0 --file F   # 写到 F，并在 stdout 打印 F（供 CI 的 body_path）
#
# 发布说明要能让人直接决定升不升：这版有什么、修了什么、破坏性变更、怎么升。
# GitHub Release 的正文从这里取，保证「Release = CHANGELOG 对应段」，不另写一套。
set -eu

usage() {
  sed -n '2,9p' "$0" >&2
  exit 2
}

[ $# -ge 1 ] || usage

HERE=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
VERSION=${1#v}
shift || true

OUT=""
if [ "${1:-}" = "--file" ]; then
  [ $# -ge 2 ] || usage
  OUT=$2
  shift 2
fi
[ $# -eq 0 ] || usage

# 版本号必须是三段式数字（X.Y.Z）。它会被当成 awk 的正则传进去（'^## \[0\.5\.2\]'），
# 不校验的话 '.*' 会匹配到任意一段——「这版的发布说明」会变成另一个版本的。
# 用正则而不是 IFS=. 切分：shell 会把 0.5.2. 的尾空段丢掉，于是尾点也能过。
# grep -E 默认逐行匹配：带换行的参数只要首行合法就会放行（'0.5.2\nX'），
# 所以先拒掉任何非数字/点字符（换行也在此列），再校验单行三段式。
if [ "$(printf '%s\n' "$VERSION" | wc -l | tr -d ' ')" != 1 ] || \
   printf '%s' "$VERSION" | grep -q '[^0-9.]' || \
   ! printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
  printf 'release-notes: 版本号必须是三段式数字（如 0.5.2），收到 %s\n' "$VERSION" >&2
  exit 2
fi

CHANGELOG="$HERE/CHANGELOG.md"
[ -f "$CHANGELOG" ] || { echo "release-notes: 找不到 CHANGELOG.md" >&2; exit 1; }

# 临时文件用 mktemp：固定名 + $$ 的路径可被同机其他用户预置软链，
# awk 的重定向会跟着软链写进任意文件。
tmp=$(mktemp "${TMPDIR:-/tmp}/stele-release-notes.XXXXXX") || {
  echo "release-notes: 建临时文件失败" >&2
  exit 1
}
trap 'rm -f "$tmp"' EXIT

# 提取 ## [VER] 段：从该行之后到下一个 ## [ 开头的行（或 EOF）。
# 用 awk 保持零依赖；没有该段就报错退出——宁可失败也不要发空说明。
if ! awk -v ver="$VERSION" '
  /^## \[/ {
    if (printing) { exit }
    if ($0 ~ "^## \\[" ver "\\]") { printing = 1; next }
  }
  printing { print }
' "$CHANGELOG" > "$tmp"; then
  echo "release-notes: 提取 [$VERSION] 段失败" >&2
  exit 1
fi

if [ ! -s "$tmp" ]; then
  echo "release-notes: CHANGELOG 里没有 [$VERSION] 段" >&2
  exit 1
fi

if [ -n "$OUT" ]; then
  cp "$tmp" "$OUT" || { echo "release-notes: 写 $OUT 失败" >&2; exit 1; }
  printf '%s\n' "$OUT"
else
  # 段正文按原样输出；GitHub Release 会追加自动生成的 PR 列表。
  cat "$tmp"
fi
