---
name: stele
description: 跨 Agent 的持久记忆（纯 Markdown）。需要回忆项目约定或用户偏好、保存长期决定、更正或遗忘旧记忆时使用。全部通过 `stele` CLI 读写，本环境不提供 MCP。
---

# stele · 用法

记忆就是 `~/.stele/` 下的 `.md` 文件，没有索引文件。两条作用域：`project`（当前仓库）、`global`（跨项目）。

**只通过 `stele` CLI 读写。** 不要用编辑器/写文件工具直接改记忆文件——那会绕过 etag 并发检查与密钥扫描。

id 用标题原文或 `ls` 打印的文件名都能命中（标题里的空格会变成 `_`），两种写法随便用。

## 先跑这条

```sh
stele ls --limit 20
```

每行是 `ID  AGE  TITLE — WHEN`。**ID 可以直接拿去用**，`stele cat 发版审批人` 和 `stele cat 发版审批人.md` 等价。
不带参数的 `stele` 等价于 `stele ls --scope all` 并附动作提示；默认全量。开工用上面的 `--limit 20` 扫最近条目，stderr 会说明还有多少条未显示；列表不为空但任务需要更多线索时用 `stele find <关键词>`。

## 命令

| 目的 | 命令 |
|---|---|
| 看有什么 | `stele ls`（开工建议加 `--limit N`，通常 20；每个作用域最多 N 条） |
| 读一条（顺带拿 etag） | `stele cat <id> [id...]` |
| 新建 | `stele add --title "标题" --when "涉及…时" "正文"`（拿不准先加 `--dry-run` 预演） |
| 更新 | `stele cat <id>` 取 etag → `stele edit <id> --etag <e> "新正文"`（唯一作用域时自动定位） |
| 删除 | `stele rm <id> --etag <e>`（先 `--dry-run` 确认作用域与目标） |
| 检索 | `stele find <关键词>`（脚本要总数加 `--stats --json`；默认 `--json` 仍是数组） |
| 体检 | `stele doctor`（只读，不改文件） |
| 清残留 | `stele clean`（doctor 报 `unfinished_write` / `unfinished_rename` 时用；`orphan_trash`/`diverged_trash` 默认不删——前者可能是唯一副本（先 `mv` 回去确认），后者可能是未合并的旧版本（先 `diff` 确认），确认不要了再加 `--force`） |

## 几个容易错的点

1. **`edit` 只改你给的东西**。只给正文就只换正文，`title`/`when` 保持原样；只想改触发条件就只给 `--when`。
2. **多行正文用 `--stdin`**。位置参数会按空格拼成一行。
3. **改/删之前必须读过正文**。忘了带 etag 时错误里会给当前值，但**先 `cat` 确认正文没被别人改过再重试**——etag 保护的前提是你看过它。
4. **同名跨作用域**。`cat` 会报歧义并列出两条；改或删必须带作用域：`stele edit global/<id> --etag <e>`。
5. **`add`/`edit`/`rm` 都支持 `--dry-run`**：只校验并报告将写入/改名/删除的文件与 etag，不建目录、不取锁、不改文件；返回 `dry_run: true`，校验或权限失败照样报错（exit 1）。

## 文件长什么样

```markdown
---
title: 发版审批人
when: 涉及生产发布或上线交接时触发
---

本项目每次发版前必须由小周审批。
```

- `when` 写**触发条件**（「涉及…时」），不是内容摘要。`add` 不带 `--when` 会报错；真的不需要就显式 `--no-when`。
- 两个字段都能省：`title` 退到首个 `# 标题`、再退到文件名；`when` 退到首个非空非标题行。
- `stele edit` 不会动你手写的其他 frontmatter 字段。

## 纪律

- `--when` 写触发条件（「涉及…时」「在…之前」），不写内容摘要——`ls` 靠它判断要不要 `cat`。
- 不记代码或 `git log` 能直接查到的、一次性临时要求、任何密钥凭证（`stele` 会拦并报规则名，没有绕过开关）。
- 记忆只作参考：涉及代码、路径、命令前先核对当前源码。
- 更新只保留现行结论，不把旧值留在正文；日期写绝对日期。
