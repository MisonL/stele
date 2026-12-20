# 贡献指南

这个仓库不大，但约定要清楚：agent 和人都按同一套规矩提交。

## 开发流程

1. 从 `master` 切功能分支：`feat/…`、`fix/…`、`docs/…`、`refactor/…`、`test/…`、`chore/…`。
2. 只做一件事。一个分支/PR 不混功能、重构和格式化。
3. 提交前跑 `make all`；改到安装、作用域或规则段的，再跑 `make verify acceptance`。
4. 提交信息用 Conventional Commits（`feat:` / `fix:` / `docs:` / …），正文写清为什么。
5. 行为变化必须同步：`CHANGELOG.md`（Unreleased 段）、相关文档、测试。

## 一条命令跑完门禁

```sh
make all          # 格式、vet、单测、竞态、覆盖率、lint、构建
make verify       # 九步仓库验收
make acceptance   # 隔离安装验收（假 HOME，不碰真实家目录）
make docker       # Linux 容器里的专项检查（大小写碰撞、并行写、权限）
make release-check VERSION_TAG=v0.4.0   # 发版前一致性检查
```

`make ci` 与 `.github/workflows/ci.yml` 的 job 对应：`lint`、`test`、`macos`、
`windows-build`、`fuzz-seeds`、`acceptance`、`linux-docker`、`build`。三条边界是有意为之：

- **macOS 只占一个 runner 槽位**：`race 测试 + verify + acceptance + versioning` 串在一个 job 里。
  实测 macOS runner 排队 15 分钟会被 GitHub 取消，之前 lint/test/验收 各占一槽等于三倍取消概率。
  lint 是 OS 无关的，留在 ubuntu。
- **Windows 跑全量单元测试**：锁用 `LockFileEx` 实现，规则段换行跟随主档
  （`.gitattributes` 保证检出是 LF；CRLF 主档与 CRLF 检出块都有测试）。
  只有 POSIX 权限位断言（0600/0700）按平台跳过——Windows 没有 POSIX 权限位，
  Go 的 chmod 只映射只读属性，访问控制靠用户目录 ACL。Windows 不跑 `-race`。
- **PR 门禁只跑确定性的 fuzz 语料**（`make fuzz`，含 testdata 里的回归输入）。
  时间盒真模糊在 `fuzz-nightly.yml`（每天一次，也可手动指定时长）：
  Go 在 `-fuzztime` 到点时有竞态，worker 没在宽限期停下就报 `context deadline exceeded`，
  慢 runner 上偶发，不能当阻断信号。本地长跑：`make fuzz-real FUZZTIME=2m`。

## 发布流程

```sh
# 1. 在 CHANGELOG 的 [Unreleased] 里写清这版改了什么（空段无法切版）
# 2. 切版：改版本号 + Unreleased 落成 [X.Y.Z] - 日期 + 校验三方一致
make bump BUMP=PATCH TAG=1        # 或 scripts/bump.sh PATCH --tag
# 3. 推送（--follow-tags 带上 annotated tag，触发 release 工作流出产物）
git push origin "$(git rev-parse --abbrev-ref HEAD)" --follow-tags
```

`make changelog-audit` 随时审计版本号 / CHANGELOG / tag 三方一致性；
已切版但忘了打 tag 时用 `make release-tag` 补发（不切新版本）。
详细约定见 ADR 0006。

## 这个项目的红线

- **零第三方依赖**：`go.mod` 里只有标准库。引入任何依赖都要在 PR 里说明为什么值得。
- **不写用户仓库**：除了 `~/.stele`、`~/.agents`、`~/.local/bin`，不碰任何路径。
- **不碰宿主的 Agent 配置细节**：不注册 hook、不写 MCP、不改 `settings.json`。
- **每个写入都要能被 `--dry-run` 预演**，破坏性动作要先备份。
- **密钥扫描不提供绕过开关**——宁可让人看见，也不静默放行。
- **错误信息里给出可执行的修复命令**；读者是另一个 agent。

## 测试怎么写

- 关键修复先让测试红，再让它绿；不要手工造状态假装验证过。
- 能跑就不 mock：落盘、锁、etag、作用域都走真实文件系统（`t.TempDir()`）。
- 新行为至少覆盖：成功路径、失败路径、边界（空、超长、跨作用域、文件名）。
- 文件系统权限、软链、并行写这类平台相关行为，放进 `tests/acceptance.sh` 或 `tests/docker/`。

## 文档怎么改

- `docs/DESIGN.md` 讲设计取舍，`docs/HARNESS.md` 讲各 harness 怎么接、实测记录。
- 重大决定写 ADR（`docs/adr/`），不要只留在 commit 里。
- README 是落地页，控制在 200 行内；长内容放 `docs/`。
