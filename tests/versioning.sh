#!/bin/sh
# versioning.sh — 版本管理体系的端到端测试。
#
# 在临时克隆里真跑 scripts/bump.sh 的完整流程与全部拒绝路径。
# 发布是单向门，这套流程必须被测试钉住，而不是靠人记住。
set -eu

HERE=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/stele-versioning.XXXXXX")
trap 'rm -rf "$WORK"' EXIT

git clone -q "$HERE" "$WORK/repo"
# bump 的纪律是发布从 master 切。克隆默认跟源仓库的当前分支，但检出环境
# （CI 的 PR merge ref、他人的 fork）不一定有 master 这个名字——
# checkout -B 把当前 HEAD 落成本地 master：分支纪律本身另由 bump 的拒绝路径覆盖，
# 这里只需要一个名字叫 master 的分支来跑完整流程。
git -C "$WORK/repo" checkout -q -B master
# 同步当前工作树（排除 .git）：测试测的永远是眼前的代码，包括未提交的改动；
# gitignore 的构建产物同步过去也不算脏（git status --porcelain 不看它们）。
rsync -a --exclude '/.git/' "$HERE/" "$WORK/repo/"
cd "$WORK/repo"
# 本地未提交的改动在克隆里做一次性快照提交：bump 要求干净树，
# 而这套测试的价值正是在提交前发现发布流程的问题。
git add -A
# 克隆与工作树完全一致时没有东西可提交——这正是本地已提交、树上干净的情况。
git commit -qm "snapshot: 测试当前工作树" 2>/dev/null || true
git config user.name "versioning-test"
git config user.email "versioning-test@example.invalid"

die() { printf 'versioning: %s\n' "$*" >&2; exit 1; }

# add_unreleased_note <文本>：往 Unreleased 段里记一条并提交。
# bump 拒绝空 Unreleased——每次切版前都得有内容，这是纪律的一部分。
add_unreleased_note() {
  note=$1
  awk -v note="$note" '{print}
/^## \[Unreleased\]$/ && !inserted {
  print ""
  print "- " note
  inserted = 1
}' CHANGELOG.md > CHANGELOG.md.next && mv CHANGELOG.md.next CHANGELOG.md
  git add CHANGELOG.md
  git commit -qm "docs: 待发布内容"
}
ok() { printf '  %s\n' "$*"; }
assert_contains() { printf '%s' "$1" | grep -qF "$2" || die "断言失败：输出不含「$2」（$3）"; }
assert_no() { printf '%s' "$1" | grep -qF "$2" && die "断言失败：输出不该含「$2」（$3）" || true; }

current=$(sed -n 's/^var Version = "\([^"]*\)".*/\1/p' internal/version/version.go)

# ---- 1. 发布克隆里已处于待发布状态的版本 ----
# 克隆带着源仓库的 tag：源仓库已发布当前版本时跳过这步（状态合法）。
if git rev-parse -q --verify "refs/tags/v$current" >/dev/null 2>&1; then
  ok "（当前版本 $current 已发布，跳过 tag-current）"
else
  out=$(./scripts/bump.sh --tag-current 2>&1) || die "tag-current 失败: $out"
  ./scripts/changelog-audit.sh --quiet || die "发布待发布版本后审计应通过"
  ok "--tag-current：待发布版本落成 tag"
fi

add_unreleased_note "测试条目：完整发布路径"

# ---- 2. 切版 + 打 tag（完整发布路径）----
out=$(./scripts/bump.sh PATCH --tag 2>&1) || die "完整路径失败: $out"
new1=$(sed -n 's/^var Version = "\([^"]*\)".*/\1/p' internal/version/version.go)
assert_contains "$new1" "$(printf '%s' "$current" | awk -F. '{print $1"."$2"."$3+1}')" "PATCH 应 +0.0.1"
grep -q "^## \[$new1\] - " CHANGELOG.md || die "CHANGELOG 没有落成 [$new1] 段"
grep -q "^## \[Unreleased\]" CHANGELOG.md || die "切版后没有保留空的 [Unreleased] 段"
git rev-parse -q --verify "refs/tags/v$new1" >/dev/null || die "annotated tag v$new1 没打上"
./scripts/changelog-audit.sh --quiet || die "切版+tag 后审计应通过"
make release-check VERSION_TAG="v$new1" >/dev/null || die "release-check 应通过"
ok "PATCH --tag：版本号 / CHANGELOG / tag 三方一致（$current -> ${new1}）"

# ---- 2. 待发布状态（切版未打 tag 是合法状态）----
add_unreleased_note "测试条目：待发布状态"

out=$(./scripts/bump.sh PATCH 2>&1) || die "待发布路径失败: $out"
new2=$(sed -n 's/^var Version = "\([^"]*\)".*/\1/p' internal/version/version.go)
out=$(./scripts/changelog-audit.sh 2>&1) || die "待发布状态审计应通过: $out"
assert_contains "$out" "已切版未打 tag" "审计应报待发布状态"
ok "PATCH（无 --tag）：进入待发布状态（$new1 -> ${new2}）"

# ---- 3. 拒绝路径（先把待发布状态提交，让每条拒绝都跑在真实前提上）----
git add -A
git commit -qm "pending: ${new2}（测试用待发布快照）"

set +e
# 堆叠拒绝要在「已切版未发布」前提下测（此刻正是这个状态）。
out=$(./scripts/bump.sh PATCH 2>&1); rc=$?
[ $rc -ne 0 ] || die "上一版未发布就切下一版应被拒绝"
assert_contains "$out" "已切版但还没打 tag" "错误信息要指向 --tag-current"
ok "拒绝：堆叠未发布版本（${new2} 未发布又切新版本）"

# 发布掉待发布版本，让版本算术类拒绝跑在「已发布」前提上。
out=$(./scripts/bump.sh --tag-current 2>&1) || die "二次 tag-current 失败: $out"

out=$(echo dirty >> README.md; ./scripts/bump.sh PATCH 2>&1); rc=$?
git checkout -q -- README.md
[ $rc -ne 0 ] || die "脏工作区应被拒绝"
assert_contains "$out" "工作区不干净" "错误信息要说清原因"
ok "拒绝：脏工作区"

# 用不在 CHANGELOG 里的更小版本（0.3.9）：与当前版本相同的值会同时命中
# 「不能重发」守卫，测不出「版本号不前进」这条。
out=$(./scripts/bump.sh --set 0.3.9 2>&1); rc=$?
[ $rc -ne 0 ] || die "版本号不前进应被拒绝"
assert_contains "$out" "不大于当前版本" "错误信息要说清原因"
ok "拒绝：版本号不前进"

out=$(./scripts/bump.sh --set abc 2>&1); rc=$?
[ $rc -ne 0 ] || die "非法版本号应被拒绝"
assert_contains "$out" "SemVer" "错误信息要说清原因"
ok "拒绝：非三段式版本号"

out=$(./scripts/bump.sh --set "$new1" 2>&1); rc=$?
[ $rc -ne 0 ] || die "CHANGELOG 已有的版本应被拒绝"
assert_contains "$out" "已有" "错误信息要说清原因"
ok "拒绝：重发已存在的版本段"

out=$(./scripts/bump.sh PATCH --set 9.9.9 2>&1); rc=$?
[ $rc -ne 0 ] || die "PATCH 与 --set 同给应被拒绝"
ok "拒绝：PATCH 与 --set 同给"
set -e

# ---- 4. release-notes.sh ----
notes=$(./scripts/release-notes.sh "v$new1") || die "发布说明提取失败"
assert_contains "$notes" "测试条目：完整发布路径" "发布说明应与 CHANGELOG 段同源"
set +e
out=$(./scripts/release-notes.sh 9.9.8 2>&1); rc=$?
set -e
[ $rc -ne 0 ] || die "不存在的版本应报错"
assert_contains "$out" "没有" "错误信息要说清原因"
ok "release-notes：与 CHANGELOG 同源，缺段时报错"

printf '\n版本体系端到端全部通过\n'
