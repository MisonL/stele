# 架构决策记录（ADR）

记录这个项目里那些「换个做法也能跑，但当时为什么这样选」的决定。
新的决定用 `NNNN-短标题.md` 命名，写清：问题、选项、取舍、后果。

| 编号 | 决定 | 状态 |
| --- | --- | --- |
| [0001](0001-pure-markdown-no-index.md) | 纯 Markdown，无索引文件 | 已采纳 |
| [0002](0002-no-hooks-no-mcp.md) | 不用 hook，不用 MCP | 已采纳 |
| [0003](0003-scope-in-id.md) | 作用域写进 id，歧义显式化 | 已采纳 |
| [0004](0004-rules-block-in-binary.md) | 规则段由二进制内嵌、幂等可逆 | 已采纳 |
| [0005](0005-exit-codes.md) | 退出码是契约 | 已采纳 |
| [0006](0006-versioning-and-changelog.md) | 版本号与 CHANGELOG 体系 | 已采纳 |
| [0007](0007-skill-in-binary.md) | skill 由二进制内嵌、幂等可逆 | 已采纳 |
| [0008](0008-compatibility-stance.md) | 兼容性定位：读旧格式，不承诺布局与 ID 兼容 | 已采纳 |
| [0009](0009-adoption-and-freshness.md) | 记忆采用与新鲜度：提示层优先，暂不引入宿主钩子 | 已采纳 |
| [0010](0010-adoption-rule-limit.md) | 规则段与 skill 的开工入口限流到 20 条 | 已采纳 |
