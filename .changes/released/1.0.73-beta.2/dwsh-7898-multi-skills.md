---
category: Changed
---

- **内置 Agent Skills** 统一按产品安装、升级和发布。全量安装或升级会先备份旧版 `dws/`，再清理原目录。`dws skill setup` 中的 `--mode multi` 可省略，旧的 `mono` 配置会返回退役提示。
- **升级回滚** `dws upgrade --rollback` 只换回二进制。Skill 保持 multi 布局，上一版本同样支持。旧 `dws/` 的备份位于 `~/.dws/skill-backups/`。
