# 0006 版本号与 CHANGELOG 体系

## 问题

版本号散在代码、CHANGELOG、tag 三处，靠人记住约定必然漂移：切版时忘改某处、
CHANGELOG 段没有 tag、tag 没有段、空 Unreleased 也发了版。这些不一致要到
用户装完才发现。

## 决定

**版本号唯一来源**：`internal/version/version.go` 的 `var Version`。
构建用 `-ldflags -X` 注入；`stele version --verbose` 输出完整身份
（commit / 构建时间 / 树状态），未注入时回退 VCS 构建信息。

**CHANGELOG 是发布事实的唯一记录**：Keep a Changelog 分类，永远保留
`[Unreleased]` 段；`[X.Y.Z] - YYYY-MM-DD` 的段才是已发布内容。
GitHub Release 正文用 `scripts/release-notes.sh` 从对应段提取——
Release 就是 CHANGELOG 的段，不另写一套。

**切版走 `scripts/bump.sh`，一条命令做完且全程可校验**：

```
make bump BUMP=PATCH [TAG=1]   # 或 scripts/bump.sh PATCH [--tag]
scripts/bump.sh --tag-current    # 只把「已切版待发布」的当前版本打成 tag
```

拒绝的情况（每条都被 tests/versioning.sh 钉住）：工作区脏、不在 master/main、
版本号非三段式、不大于当前版本、CHANGELOG 已有该段、Unreleased 缺失或为空、
上一版已切版但还没打 tag。

**tag**：`vMAJOR.MINOR.PATCH` annotated tag，永不移动或复用；
`git push --follow-tags` 让 CI 的 release 工作流出产物。

**预发布（`-rc.1` 这类）暂不支持**：`bump.sh` 与 `release-notes.sh` 只接受三段式数字；
`changelog-audit.sh` 不校验版本格式（只做字符串比对，预发布段会被段名正则忽略，既不参与
待发布判断也不参与 tag 配对）；`release` 工作流有一个独立的版本校验步骤（
`scripts/check-release-version.sh`），在编译前就明确拒绝非三段式 tag——放在最前面是为了
更早、且把原因指向本 ADR，而不是在后面的步骤以另一种错失败。要支持预发布，得把这三处
与 SemVer 预发布序一起改，并给 CHANGELOG/Release 的段名规则与 `check-release-version.sh`
补测试。

**一致性审计**：`scripts/changelog-audit.sh` 校验三方（版本号 / CHANGELOG / tag），
`make release-check` 内嵌调用。版本生命周期四种合法状态：开发中、待发布
（已切版未打 tag）、已发布、漏记（退出 1）。tag 纪律起点之前的历史段只警告。

## 原因

- 三个事实源（代码、CHANGELOG、tag）不可能合成一个，但可以用机器校验绑定。
- 「切版」是个多文件原子操作，人手工做必然漏步骤；脚本 + 测试把它变成可执行约定。
- 空 Unreleased 切版会产出没有内容的发布说明——「为什么发这个版」答不上来，
  所以在切版入口就拒绝。
- 禁止堆叠未发布版本：否则 CHANGELOG 留下「有日期无 tag」的悬空段，审计只能事后拦。

## 后果

- 切版必须在干净树、master 分支上做；开发中的版本号永远领先于最近一个 tag。
- CI 里 `make versioning` 在临时克隆真跑 bump 的完整与拒绝路径（本地与 CI 同源）。
- 版本号变更、tag、Release 说明三处永远对得上；改约定先改脚本与测试。
