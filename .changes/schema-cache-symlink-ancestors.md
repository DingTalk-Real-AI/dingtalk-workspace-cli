---
category: Fixed
---

- **Schema 缓存** (#1779) — 修复 macOS 和 Linux 上用户缓存路径包含软链接时，`dws schema` 和叶子命令 `--help` 每次都重新生成 Schema 的问题。使用 `--debug` 可查看缓存目录打开失败的原因。
