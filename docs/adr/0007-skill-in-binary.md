# 0007 skill 由二进制内嵌、幂等可逆

## 问题

skill 文件（`SKILL.md`）原先只存在于仓库的 `skills/stele/` 目录里，由 `install.sh`
拷到 `~/.agents/skills/stele/`，再软链进各 harness 的 skills 目录。三个后果：

1. **只下载二进制的用户装不上 skill**。README 的免编译路径（GitHub Release 直链）
   只给二进制，skill 得自己去 raw 仓库抓文件——公开用户的第一条真实障碍。
2. **升级会掉队**。skill 是「教 Agent 怎么用 stele」的内容，stele 加了新动词就得
   同步更新 skill；而它不在版本体系里，只能靠人记得重新跑 `install.sh`。
   本机实测就出现过这种情况：装着的 skill 比仓库里的旧了一行说明。
3. **安装链有仓库依赖**。规则段已经进了二进制（ADR 0004），skill 还留在仓库里，
   两套逻辑两套生命周期。

## 决定

把 `SKILL.md` 作为构建资产嵌进二进制（`go:embed`），由
`stele skill install|uninstall|status` 执行；`install.sh` 只调用二进制。

五条不变量：
1. **幂等**：内容一致就不动文件，重复安装不产生第二份。
2. **归属看得见**：`SKILL.md` 旁边放一个 `.stele-managed` 标记，里面记着我们写入
   内容的哈希。归属判定看标记，不看「内容是否等于当前版本」——后者在三种情况下
   都会错：二进制升级后（旧版明明是我们装的，却被判成别人的）、用户改过（保护
   失效）、Windows 复制目录（内容与规范目录脱钩）。
3. **可逆**：卸载只删自己写下的东西（标记在且哈希对得上）；用户改过的、没有标记的
   一律保留并说明。规范目录里还有别的文件时只删 `SKILL.md`，目录保留。
4. **不越界**：用户自己建的同名目录、指向别处的同名软链，都不接管、不删除。
5. **不假装**：Windows 上没有软链权限时退化为复制一份，并在输出里说明，不假装装好了。

覆盖旧内容（无论旧版还是用户改过）之前先留 `SKILL.md.bak-stele`，只留第一次。

## 原因

- 安装链只依赖 stele 自己：二进制、skill、规则段三样都随二进制走。
- 升级路径变成一条命令：`stele skill install` 幂等，顺手把旧 skill 更新到当前版本。
- 落点解析与状态判断进了有测试的代码（`internal/skill` 的单元测试 +
  `internal/cli` 的 CLI 测试 + 验收脚本的隔离安装断言）。

## 后果

- skill 内容的唯一来源变成二进制里的 `internal/skill/SKILL.md`；仓库里不再保留
  `skills/stele/` 副本，避免两份内容漂移。
- 卸载的行为比 install 保守：没有标记或哈希对不上的 `SKILL.md` 不会被删
  （宁可留一个旧文件，也不删掉用户写的东西），并在输出里说明为什么留。
- Windows 上可能得到的是复制目录而不是软链；harness 两种都能识别，但目录里会多
  一个 `.stele-managed` 标记文件。
- `stele skill status` 只读报告，可用来判断某台机器上的 skill 是不是当前版本。
