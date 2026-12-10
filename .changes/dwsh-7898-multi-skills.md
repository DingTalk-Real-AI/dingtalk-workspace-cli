---
category: Changed
---

- **内置 Agent Skills** 统一按产品安装、升级和发布。全量安装或升级会先备份旧版 `dws/`，再清理原目录。`dws skill setup` 中的 `--mode multi` 可省略，旧的 `mono` 配置会返回退役提示。
