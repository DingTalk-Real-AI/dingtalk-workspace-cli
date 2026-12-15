---
category: Changed
---

- **macOS Keychain 性能优化** — 在默认钥匙串模式下，`profile list`、`auth status` 和在线命令可在进程内复用最长 30 秒的数据加密密钥（DEK），并合并并发读取，减少 `/usr/bin/security` 调用。登录修复、刷新预检、凭据写入、校验和迁移前会重新核验当前密钥。
