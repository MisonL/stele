#!/bin/sh
# versioning.sh — 版本管理体系的端到端测试。
#
# 在临时克隆里真跑 scripts/bump.sh 的完整流程与全部拒绝路径。
# 发布是单向门，这套流程必须被测试钉住，而不是靠人记住。
set -eu
# 调用环境里若带着这些变量，临时目录里的 git 命令会指向别处（真实仓库或别的索引）。
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR

HERE=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
WORK=$(mktemp -d "${TMPDIR:-/tmp}/stele-versioning.XXXXXX")
trap 'rm -rf "$WORK"' EXIT

# 构造与源仓库历史无关的干净基线：CI 的浅检出（actions/checkout 默认
# fetch-depth: 1）没有 tag 也没有历史，而审计要求「最早 tag 之后的每个
# 已落日期段都有 tag」。端到端测试要测的是 bump 的行为，不是真实历史，
# 所以直接在临时目录里造一个合法仓库：
#   - 工作树原样拷过来（排除 .git）
#   - git init 后提交为基线
#   - 给 CHANGELOG 里每个已落日期的段打 tag；**当前版本故意不打**，
#     这样第 1 步的 --tag-current 路径每次都会真跑一遍。
mkdir -p "$WORK/repo"
# 排除 '/.git'（不带斜杠）：worktree 里的 .git 是**文件**而不是目录，
# 只写 '/.git/' 排除不到它，拷出来会带着主仓库的引用，git init 后
# 就会出现「branch master already exists」。
rsync -a --exclude '/.git' "$HERE/" "$WORK/repo/"
cd "$WORK/repo"
# 复制出来的仓库不能带着 .git：worktree 里的 .git 是**文件**（指向真实仓库的
# gitdir），一旦被拷进来，副本里的 git 命令就会作用到真实仓库上——改身份、改配置
# 都可能落到用户自己的仓库里。rsync 排除正确时，这里本来就不该存在 .git。
if [ -e "$WORK/repo/.git" ] || [ -L "$WORK/repo/.git" ]; then
  printf 'versioning: 复制出来的仓库带着 .git（%s）；rsync 应排除 .git\n' "$WORK/repo/.git" >&2
  exit 1
fi
git init -q
# 保险：init 之后 .git 必须是这个副本自己的目录，不能指向别处。
[ -d "$WORK/repo/.git" ] && [ ! -L "$WORK/repo/.git" ] || {
  printf 'versioning: 初始化后 .git 不是独立目录（%s）\n' "$WORK/repo/.git" >&2
  exit 1
}
# 身份用环境变量给，不写 git config：git config 写的是「当前仓库」的配置，
# 万一当前仓库仍指向真实仓库（见上面的检查），就会把用户在这个仓库里的
# 身份改掉——真实事故：v0.5.0 的发布提交作者被写成了 versioning-test。
export GIT_AUTHOR_NAME="versioning-test"
export GIT_AUTHOR_EMAIL="versioning-test@example.invalid"
export GIT_COMMITTER_NAME="$GIT_AUTHOR_NAME"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
git checkout -q -b master
git add -A
git commit -qm "baseline: 测试基线"
cur_for_tags=$(sed -n 's/^var Version = "\([^"]*\)".*/\1/p' internal/version/version.go)
for v in $(grep '^## \[[0-9][0-9.]*\] - ' CHANGELOG.md | sed 's/^## \[\([^]]*\)\] - .*/\1/'); do
  [ "$v" = "$cur_for_tags" ] && continue
  git tag -a "v$v" -m "v$v"
done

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

# 分支守卫：切版与打 tag 都只能从 master/main 做。--tag 不是绕过理由——
# 它只是顺手打个 tag；守卫要是被它跳过，功能分支上就能真的切出版本。
# 先在 master 上准备一条待发布内容（逃生口那条要能真的切出一次）。
add_unreleased_note "测试条目：分支守卫"
git checkout -q -b feature/guard-test
out=$(./scripts/bump.sh PATCH --tag 2>&1); rc=$?
[ $rc -ne 0 ] || die "功能分支上切版 + 打 tag 应被拒绝"
assert_contains "$out" "当前在分支" "错误信息要说清原因"
ok "拒绝：功能分支上切版 + 打 tag"

# 显式逃生口（GIT_ALLOW_ANY_BRANCH=1）得真的能用，否则上面那句提示是骗人的。
out=$(GIT_ALLOW_ANY_BRANCH=1 ./scripts/bump.sh PATCH 2>&1); rc=$?
git checkout -q -- internal/version/version.go CHANGELOG.md
git checkout -q master
git branch -q -D feature/guard-test
[ $rc -eq 0 ] || die "GIT_ALLOW_ANY_BRANCH=1 时应放行: $out"
ok "放行：GIT_ALLOW_ANY_BRANCH=1"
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

# 版本号会被当成 awk 的正则：不校验的话 '.*' 会匹配到任意一段，
# 「这版的发布说明」会变成另一个版本的。
set +e
out=$(./scripts/release-notes.sh '.*' 2>&1); rc=$?
[ $rc -ne 0 ] || die "非法版本号应被拒绝（否则会被当成正则匹配到别的段）"
assert_contains "$out" "三段式" "错误信息要说清版本号格式"
out=$(./scripts/release-notes.sh 0.5 2>&1); rc=$?
[ $rc -ne 0 ] || die "两段式版本号应被拒绝"
# 四段式：只有逐段数字检查挡不住（前三段都是数字），必须靠「正好三段」那一条。
out=$(./scripts/release-notes.sh 0.5.2.1 2>&1); rc=$?
[ $rc -ne 0 ] || die "四段式版本号应被拒绝"
assert_contains "$out" "三段式" "四段式的报错应说清版本号格式（而不是找不到段）"
set -e
ok "release-notes：拒绝非三段式版本号"

# ---- 5. check-release-version.sh（release 工作流的版本守卫）----
./scripts/check-release-version.sh 0.5.5 >/dev/null 2>&1 || die "三段式版本号应通过"
set +e
out=$(./scripts/check-release-version.sh 0.6.0-rc.1 2>&1); rc=$?
[ $rc -eq 2 ] || die "预发布 tag 应 exit 2（实际 ${rc}）"
assert_contains "$out" "三段式" "预发布应说清版本号格式"
out=$(./scripts/check-release-version.sh 0.6.0+build 2>&1); rc=$?
[ $rc -eq 2 ] || die "构建元数据应 exit 2"
out=$(./scripts/check-release-version.sh 0.6 2>&1); rc=$?
[ $rc -eq 2 ] || die "两段式应 exit 2"
out=$(./scripts/check-release-version.sh 0.6.0.1 2>&1); rc=$?
[ $rc -eq 2 ] || die "四段式应 exit 2"
out=$(./scripts/check-release-version.sh '' 2>&1); rc=$?
[ $rc -eq 2 ] || die "空版本号应 exit 2"
set -e
ok "check-release-version：只放三段式数字，预发布/构建元数据明确拒绝"

# --file：写到指定文件并在 stdout 打印路径（CI 的 body_path 用法）。
notes_file=$(./scripts/release-notes.sh "v$new1" --file "$WORK/release-notes.md")
[ "$notes_file" = "$WORK/release-notes.md" ] || die "--file 应打印写入的路径"
[ -s "$WORK/release-notes.md" ] || die "--file 应写出内容"
assert_contains "$(cat "$WORK/release-notes.md")" "测试条目：完整发布路径" "--file 的内容应与 CHANGELOG 同源"
ok "release-notes：--file 写文件并打印路径"

# 临时文件必须建在 TMPDIR 里（mktemp 的行为）——固定名 /tmp/stele-release-notes.$$
# 不认 TMPDIR：TMPDIR 不可写时它照样能写 /tmp，这里就要它失败。
ro_tmp="$WORK/readonly-tmp"
mkdir -p "$ro_tmp"
if [ "$(id -u)" = "0" ]; then
  # root 不受目录权限限制，mktemp 照样成功——这条断言在 root 下测不了。
  printf '  跳过只读 TMPDIR 用例（root 不受目录权限限制）\n'
  rm -rf "$ro_tmp"
  ro_tmp=""
fi
if [ -n "$ro_tmp" ]; then
  chmod 500 "$ro_tmp"
fi
if [ -n "$ro_tmp" ]; then
  set +e
  out=$(TMPDIR="$ro_tmp" ./scripts/release-notes.sh 0.5.2 2>&1); rc=$?
  set -e
  chmod 700 "$ro_tmp" 2>/dev/null || true
  [ $rc -ne 0 ] || die "TMPDIR 不可写时 release-notes.sh 应失败（说明没用到 mktemp）"
  assert_contains "$out" "临时文件" "失败原因要说清是临时文件"
fi
# 另外保留一条静态检查：脚本里不该再出现可预测的固定名。
if grep -q 'stele-release-notes\.\$\$' scripts/release-notes.sh; then
  die "release-notes.sh 还在用可预测的临时文件名"
fi
ok "release-notes：临时文件用 mktemp（行为断言）"

printf '\n版本体系端到端全部通过\n'
