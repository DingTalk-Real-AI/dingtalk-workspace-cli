---
category: Changed
---

- `dws dingtalk-tag` 及其内置 `dingtalk-tag` multi Skill 接入 DWS 2.0 产品级灰度清单（`internal/app/gray-products.json` 与 `internal/app/context_skill/dingtalk-tag/`），未命中灰度资格的账号默认隐藏命令、Schema 与 Skill，命中后按账号资格自动开放与同步，并支持默认 Profile 及显式 `--profile` 在冷启动或缓存过期时自动回查刷新对应账号的灰度资格（`--help`/`--mock`/`--dry-run` 保持离线）。
