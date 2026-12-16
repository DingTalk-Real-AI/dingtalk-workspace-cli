---
category: Fixed
---

- `drive +info`、`doc read` 支持通过 `--node`、`--node-id` 或 `--url` 定位同一文档节点。缺少节点或别名值冲突时，在读取前返回 validation（退出码 3）。
