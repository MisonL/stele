#!/bin/sh
# changelog-audit.sh — 审计版本号 / CHANGELOG / git tag 三方一致性。
#
#   scripts/changelog-audit.sh          # 输出报告；不一致退出 1
#   scripts/changelog-audit.sh --quiet  # 只输出不一致项
#
# 版本生命周期的合法状态：
#   开发中   version.go = X，CHANGELOG 还在 [Unreleased] 记录      → 正常
#   待发布   version.go = X，CHANGELOG 有 [X] 段，tag 未打          → 正常（刚跑过 bump.sh）
#   已发布   tag vX 存在，CHANGELOG 有 [X] 段                      → 正常
#   漏记     tag 存在但没有段；或带日期的段既非待发布也无 tag       → 不一致，退出 1
#
# 边界：tag 纪律从第一个 tag 开始，更早的历史段缺 tag 只警告（不追补）。
set -eu

HERE=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$HERE"

QUIET=0
for arg in "$@"; do
  case "$arg" in
    --quiet) QUIET=1 ;;
    -h|--help)
      sed -n '2,13p' "$0"
      exit 0
      ;;
    *)
      printf 'changelog-audit: 未知参数 %s\n用法: scripts/changelog-audit.sh [--quiet]\n' "$arg" >&2
      exit 2
      ;;
  esac
done

say() { [ "$QUIET" -eq 1 ] || printf '%s\n' "$*"; }
bad=0
problem() { printf '不一致: %s\n' "$*" >&2; bad=1; }

# 逐段比较：semver_lt a b —— a < b 返回 0
semver_lt() {
  a=${1%%.*}; a_rest=${1#*.}; a_minor=${a_rest%%.*}; a_patch=${a_rest##*.}
  b=${2%%.*}; b_rest=${2#*.}; b_minor=${b_rest%%.*}; b_patch=${b_rest##*.}
  [ "$a" -lt "$b" ] && return 0
  [ "$a" -eq "$b" ] && [ "$a_minor" -lt "$b_minor" ] && return 0
  [ "$a" -eq "$b" ] && [ "$a_minor" -eq "$b_minor" ] && [ "$a_patch" -lt "$b_patch" ] && return 0
  return 1
}

VERSION_FILE=internal/version/version.go
CHANGELOG=CHANGELOG.md

current=$(sed -n 's/^var Version = "\([^"]*\)".*/\1/p' "$VERSION_FILE")
[ -n "$current" ] || { problem "无法从 $VERSION_FILE 提取当前版本号"; exit 1; }

grep -q "^## \[Unreleased\]" "$CHANGELOG" || problem "CHANGELOG 缺少 [Unreleased] 段"

# 结构也要对得上。真实事故（2026-12-19）：一次搬移条目的编辑把 "# Changelog" 标题
# 整行切掉、并在段尾留下一行孤立的 "Unreleased]" 残片——上面的检查只看 [Unreleased]
# 这个标题在不在，照常报「一致」。首行与首个段落这两条能把这类破坏拦住。
first_line=$(head -n 1 "$CHANGELOG")
[ "$first_line" = "# Changelog" ] || problem "CHANGELOG 第一行应是「# Changelog」（当前是「${first_line}」）"
first_heading=$(grep -m1 '^## \[' "$CHANGELOG" | sed 's/^\(## \[[^]]*\]\).*/\1/')
[ "$first_heading" = "## [Unreleased]" ] || problem "CHANGELOG 的第一个段落应是 ## [Unreleased]（当前是 ${first_heading}）"

# 带 v 前缀的三段式 tag（版本序）；earliest 是 tag 纪律起点
tags=$(git tag -l 'v[0-9]*.[0-9]*.[0-9]*' | sort -V || true)
# 用 POSIX 写法取第一行：$'\n' 是 bash 专有，dash（Ubuntu 的 /bin/sh）下不展开，
# 会把整个 tag 列表当成一个版本号，比较结果恒为「一致」——发版门禁就此漏掉
# 「已发布但没打 tag」。
earliest_tag_ver=$(printf '%s\n' "$tags" | head -n 1)
earliest_tag_ver=${earliest_tag_ver#v}
case "$earliest_tag_ver" in *.*) ;; *) earliest_tag_ver="" ;; esac

# 当前版本段：必须存在且带日期
if ! grep -q "^## \[$current\]" "$CHANGELOG"; then
  problem "CHANGELOG 里没有 [$current] 段"
elif ! grep -q "^## \[$current\] - " "$CHANGELOG"; then
  problem "[$current] 段没有落日期（应为 '## [$current] - YYYY-MM-DD'）"
fi

has_tag=0
for tag in $tags; do
  [ "$tag" = "v$current" ] && has_tag=1
  ver=${tag#v}
  grep -q "^## \[$ver\]" "$CHANGELOG" || problem "tag $tag 在 CHANGELOG 里没有对应段"
done
if [ "$has_tag" -eq 0 ]; then
  say "状态: $current 已切版未打 tag（待发布；scripts/bump.sh --tag 可提交并打 tag）"
fi

# 带日期的段逐个对 tag。先落成临时文件成对解析（版本 + 日期），
# 避免把日期误当版本号。
pairs=$(mktemp "${TMPDIR:-/tmp}/stele-audit.XXXXXX")
trap 'rm -f "$pairs"' EXIT
grep '^## \[[0-9][0-9.]*\] - ' "$CHANGELOG" | sed 's/^## \[\([^]]*\)\] - /\1 /' > "$pairs"

while read -r ver _date; do
  [ -n "$ver" ] || continue
  if git rev-parse -q --verify "refs/tags/v$ver" >/dev/null 2>&1; then
    continue
  fi
  [ "$ver" = "$current" ] && continue  # 待发布，上面已报状态
  if [ -n "$earliest_tag_ver" ] && semver_lt "$ver" "$earliest_tag_ver"; then
    say "警告: 历史段 [$ver] 没有 tag（早于 tag 纪律起点 v${earliest_tag_ver}，不追补）"
  else
    problem "CHANGELOG 的 [$ver] 段没有对应 tag"
  fi
done < "$pairs"

if [ "$bad" -ne 0 ]; then
  exit 1
fi
say "一致：版本 $current / CHANGELOG / tag 三方对得上（按上面报告的状态）"
