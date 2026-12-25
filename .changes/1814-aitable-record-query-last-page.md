---
category: Fixed
---

- **AITable record query last page** (#1814) — `dws aitable record query --all`（及别名 `record list --all`）在服务端末页返回了记录但省略 `hasMore` 与 `nextCursor`（或为 `null`）时，重新按正常末页处理并输出 `complete: true`、`stopReason: "complete"`，不再误报 `complete: false` 与 `missing_pagination` 警告。不含分页字段的空页、`hasMore: true` 但缺少游标等情况仍按原规则失败。
