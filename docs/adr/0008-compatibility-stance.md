# 0008 兼容性定位：读旧格式，不承诺布局与 ID 兼容

## 问题

v0.1 的目标里写着「与 Claude Code 原生记忆格式、SMem 存储布局兼容，旧记忆可以直接搬过来」：
家目录 `${MEM_HOME:-~/.mem}`、每个作用域一个 `MEMORY.md` 索引、`repo-id` 为
`<目录名 slug>-<8 位 hash>`、frontmatter 用 `name`/`description`/`type`。

v0.2 重构（ADR 0001）去掉了索引，改成一条记忆一个 `.md` + `title`/`when`；项目从 `mem`
改名 `stele`，家目录变 `~/.stele`，`repo-id` 改为 `<主根名 slug>-<10 位 hash>`。
这条兼容性承诺事实上已经无法逐字节兑现（目录、索引、ID 都变了），但当时没有单独记录
这次转向，只在 `DESIGN.md` 的非目标里写了一句。

## 决定

- **读兼容**：frontmatter 解析继续接受旧键作为别名——`name` 等价 `title`，
  `description`/`desc` 等价 `when`（`internal/store/frontmatter.go`）；写回时保留用户
  实际写的键名，未知键（如 `type`）原样保留。旧文件直接拷进作用域目录即可被
  `ls`/`find`/`cat` 读到。
- **不承诺布局与 ID 兼容**：不提供 `~/.mem` → `~/.stele` 的自动迁移，也不保证
  `projects/<repo-id>` 与旧目录同名（hash 位数与输入都变了）。要迁移旧记忆，把 `.md`
  拷进对应作用域的目录即可；project 记忆需要按当前仓库的 `repo-id` 目录放。
- v0.1 的 `MEMORY.md` 索引文件不再生成也不读取；拷进来的话按保留名处理（不参与
  `ls`/`sync`，`doctor` 报 `reserved`），不会被当成记忆。

## 原因

- 索引与布局兼容是 v0.1 的约束，v0.2 的目标是「文件即真相、无索引」（ADR 0001）；
  两者不可兼得，保留索引会让「手工丢 `.md` 就出现」失效。
- 旧文件的阅读成本很低（两个键别名即可），没必要为「键名一致」做写迁移；保留用户写的
  键名可以避免无意义 diff，也不丢信息。
- 不自动迁移避免替用户搬数据：拷贝 `.md` 可逆、可核对，脚本搬家容易在仓库 ID 上出错。

## 后果

- 从 SMem / Claude 原生记忆迁入：拷贝 `.md` 到目标作用域目录；`name`/`description`
  继续生效，`type` 留在 frontmatter 里不参与检索。
- `repo-id` 与旧工具不一致；project 记忆的目录路径与旧布局不同。
- 如果以后需要自动迁移，应作为独立子命令提供（如 `stele import --from smem`）并保持可逆；
  当前不做，也不在门禁里承诺。
