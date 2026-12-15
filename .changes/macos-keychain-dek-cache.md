---
category: Changed
---

- **macOS Keychain 性能优化** — 在 macOS 系统钥匙串默认模式下新增进程内只读 DEK 缓存与并发 Singleflight 合并，将单条命令执行期间重复的 `/usr/bin/security` 子进程调用收敛为单次读取，显著降低 `profile list`、`auth status` 及在线命令的本地启动与凭据读取耗时。
