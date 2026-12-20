#!/bin/sh
# bump.sh — 切一个新版本。
#
#   scripts/bump.sh PATCH          # 0.4.0 -> 0.4.1
#   scripts/bump.sh MINOR          # 0.4.0 -> 0.5.0
#   scripts/bump.sh MAJOR          # 0.4.0 -> 1.0.0
#   scripts/bump.sh --set 0.5.0    # 显式指定（只能三段式数字；暂不支持预发布/构建元数据）
#   scripts/bump.sh PATCH --tag    # 同时提交并打 annotated tag
#   scripts/bump.sh --tag-current  # 不切版本，只把已切版待发布的当前版本打成 tag
#
# 做四件事，全部可校验：
#   1. internal/version/version.go 的 var Version 升到新值（版本号唯一来源）
#   2. CHANGELOG.md 的 [Unreleased] 落成 [X.Y.Z] - 日期，并留一个新的空 Unreleased
#   3. make release-check 校验三方一致（版本号 / CHANGELOG / tag）
#   4. --tag 时提交并打 annotated tag（发布是单向门，所以单独加开关）
#
# 拒绝执行的情况：工作区脏、不在 master/main、版本号不合法、目标版本
# 不大于当前版本、CHANGELOG 已有该版本段、Unreleased 缺失或为空、
# 上一版已切版但还没打 tag。
set -eu

HERE=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$HERE"

die() { printf 'bump: %s\n' "$*" >&2; exit 1; }
say() { printf '%s\n' "$*"; }

BUMP_KIND=""
SET_VERSION=""
MAKE_TAG=0
TAG_CURRENT=0
while [ $# -gt 0 ]; do
  case "$1" in
    PATCH|MINOR|MAJOR)
      [ -z "$BUMP_KIND" ] || die "版本级别只给一个（收到 $1 和 ${BUMP_KIND}）"
      BUMP_KIND=$1 ;;
    --set)
      [ $# -ge 2 ] || die "--set 需要一个版本号"
      [ -z "$SET_VERSION" ] || die "--set 只给一次"
      SET_VERSION=$2; shift ;;
    --tag) MAKE_TAG=1 ;;
    --tag-current) TAG_CURRENT=1 ;;
    -h|--help) sed -n '2,19p' "$0"; exit 0 ;;
    *) printf 'bump.sh: 未知参数 %s\n用法: scripts/bump.sh PATCH|MINOR|MAJOR [--tag] | --set X.Y.Z | --tag-current\n' "$1" >&2; exit 2 ;;
  esac
  shift
done

VERSION_FILE=internal/version/version.go
CHANGELOG=CHANGELOG.md

current=$(sed -n 's/^var Version = "\([^"]*\)".*/\1/p' "$VERSION_FILE")
[ -n "$current" ] || die "无法从 $VERSION_FILE 提取当前版本号"

# ---- 前置检查 ----

# 分支守卫：切版与打 tag 都只能从 master/main 做。
# --tag 不是绕过理由（它只是顺手打个 tag）；确有必要时用 GIT_ALLOW_ANY_BRANCH=1
# 显式放行——显式逃生口得真的能用，否则这条提示就是骗人的。
if [ "${GIT_ALLOW_ANY_BRANCH:-}" != "1" ]; then
  branch=$(git rev-parse --abbrev-ref HEAD)
  case "$branch" in
    master|main) : ;;
    *) die "当前在分支 ${branch}；发布从 master/main 切（确有特殊需要设 GIT_ALLOW_ANY_BRANCH=1）" ;;
  esac
fi

if [ -n "$(git status --porcelain)" ]; then
  die "工作区不干净（git status --porcelain 非空）；切版要在干净树上做"
fi

semver_check() {
  printf '%s' "$1" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' \
    || die "版本号 $1 不是三段式 SemVer 数字（预发布/构建元数据暂不支持，见 ADR 0006）"
}

semver_gt() {
  # a > b 则返回 0；逐段比较
  a=${1%.*}; a_patch=${1##*.}
  a_minor=${a#*.}; a_major=${a%%.*}; a_minor=${a_minor%%.*}
  b=${2%.*}; b_patch=${2##*.}
  b_minor=${b#*.}; b_major=${b%%.*}; b_minor=${b_minor%%.*}
  [ "$a_major" -gt "$b_major" ] && return 0
  [ "$a_major" -eq "$b_major" ] && [ "$a_minor" -gt "$b_minor" ] && return 0
  [ "$a_major" -eq "$b_major" ] && [ "$a_minor" -eq "$b_minor" ] && [ "$a_patch" -gt "$b_patch" ] && return 0
  return 1
}

[ -z "$BUMP_KIND" ] || [ -z "$SET_VERSION" ] || die "PATCH/MINOR/MAJOR 与 --set 只能给一个"
if [ "$TAG_CURRENT" -eq 1 ]; then
  [ -z "$BUMP_KIND" ] && [ -z "$SET_VERSION" ] || die "--tag-current 不切版本，别和 PATCH/MINOR/MAJOR/--set 同给"
  grep -q "^## \[$current\] - " "$CHANGELOG" || die "当前版本 $current 在 CHANGELOG 里还没有带日期的段；先跑一次正常切版"
  if git rev-parse -q --verify "refs/tags/v$current" >/dev/null 2>&1; then
    die "tag v$current 已存在"
  fi
  make release-check VERSION_TAG="v$current" || die "release-check 未通过"
  git tag -a "v$current" -m "v$current"
  say "已打 tag v${current}（发布当前待发布版本）"
  say "下一步：git push origin $(git rev-parse --abbrev-ref HEAD) --follow-tags，CI 的 release 工作流会出产物"
  exit 0
fi

if [ -n "$SET_VERSION" ]; then
  target=$SET_VERSION
elif [ -n "$BUMP_KIND" ]; then
  major=${current%%.*}
  rest=${current#*.}
  minor=${rest%%.*}
  patch=${rest##*.}
  case "$BUMP_KIND" in
    PATCH) patch=$((patch + 1)) ;;
    MINOR) minor=$((minor + 1)); patch=0 ;;
    MAJOR) major=$((major + 1)); minor=0; patch=0 ;;
  esac
  target="$major.$minor.$patch"
else
  die "用法：scripts/bump.sh PATCH|MINOR|MAJOR [--tag]，或 --set X.Y.Z"
fi

# 上一版已切版但还没 tag 时拒绝再切：禁止堆叠未发布版本。
# 否则 CHANGELOG 里会留下「有日期无 tag」的悬空段（审计会拦，但那时已经晚了）。
if grep -q "^## \[$current\] - " "$CHANGELOG" &&
   ! git rev-parse -q --verify "refs/tags/v$current" >/dev/null 2>&1; then
  die "版本 $current 已切版但还没打 tag；先 scripts/bump.sh --tag-current 发布它，再切 $target"
fi

semver_check "$target"
grep -q "^## \[$target\]" "$CHANGELOG" && die "CHANGELOG 里已有 [$target] 段，不能重发"
# 重发检测放在「不大于」之前：重复发历史版本是更强的错误信号，
# 应该报「不能重发」而不是让人先去纠结版本号大小。
semver_gt "$target" "$current" || die "目标版本 $target 不大于当前版本 $current"
grep -q "^## \[Unreleased\]" "$CHANGELOG" || die "CHANGELOG 里没有 [Unreleased] 段；先把要发的内容写进去"
unreleased=$(awk '/^## \[Unreleased\]/{f=1;next} /^## \[/{exit} f' "$CHANGELOG")
[ -n "$(printf '%s' "$unreleased" | tr -d '[:space:]')" ] ||
  die "[Unreleased] 是空的：没有内容可发布；先在 CHANGELOG 记录这版改了什么，再切版"
if git rev-parse -q --verify "refs/tags/v$target" >/dev/null 2>&1; then
  die "tag v$target 已存在；tag 不能移动或复用"
fi

# ---- 执行 ----

# python3 用来改版本号与搬 CHANGELOG 段（纯 sed 做不了跨行搬段）。
command -v python3 > /dev/null 2>&1 || {
  printf 'bump.sh 需要 python3（改版本号与搬 CHANGELOG 段用）\n' >&2
  exit 2
}

date_now=$(date -u +%Y-%m-%d)

python3 - "$VERSION_FILE" "$CHANGELOG" "$current" "$target" "$date_now" <<'PY'
import sys, pathlib

version_file, changelog, current, target, date = sys.argv[1:6]

vf = pathlib.Path(version_file)
text = vf.read_text(encoding="utf-8")
old_line = f'var Version = "{current}"'
if text.count(old_line) != 1:
    sys.exit(f"version 文件里没有唯一的一行 {old_line!r}")
vf.write_text(text.replace(old_line, f'var Version = "{target}"', 1), encoding="utf-8")

cl = pathlib.Path(changelog)
cl_text = cl.read_text(encoding="utf-8")
marker = "## [Unreleased]"
i = cl_text.find(marker)
if i < 0:
    sys.exit("CHANGELOG 里没有 [Unreleased] 段")
new_text = cl_text[:i] + marker + f"\n\n## [{target}] - {date}" + cl_text[i + len(marker):]
cl.write_text(new_text, encoding="utf-8")
PY

say "版本号 $current -> $target"
say "CHANGELOG：[Unreleased] 落成 [$target] - $date_now"

# ---- 校验 ----

if ! make release-check VERSION_TAG="v$target"; then
  die "release-check 未通过；本次改动只动了 $VERSION_FILE 和 ${CHANGELOG}，可用 git checkout -- 还原后排查"
fi
say "release-check 通过"

# ---- 提交与 tag ----

if [ "$MAKE_TAG" -eq 1 ]; then
  git add "$VERSION_FILE" "$CHANGELOG"
  git commit -m "chore(release): v$target" || die "git commit 失败（检查 user.name/user.email 配置）"
  git tag -a "v$target" -m "v$target"
  say "已提交并打 tag v$target"
  say "下一步：git push origin $(git rev-parse --abbrev-ref HEAD) --follow-tags，CI 的 release 工作流会出产物"
else
  say "下一步：核对 diff 后 git commit，或加 --tag 让本脚本提交并打 tag"
fi
