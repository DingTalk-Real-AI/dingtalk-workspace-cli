# 为已有空间开启 Wiki 或图谱

1. 用 `dws ec ls` 获取目标 Dataset 空间 UUID，再用 `dws ec stat --context-set <空间UUID>` 核对 `learningMethods`、空间是否启用及 `SPACE_CONFIGURE` 权限。空间类型由服务端按 UUID 识别。
2. 确定要提交的目标学习方式（`wiki`、`emb`、`graph` 的非空不重复组合，`rag` 等同于 `emb`）。CLI 按用户选择原样透传，不做组合限制，也不自动补齐或降级其他层。非强制兼容性提示：上游升级接口与新建接口规则不同，服务端当前版本可能要求完整目标策略（如 `emb`、`wiki + emb` 或 `wiki + emb + graph`，且保留已有更高档能力）；若服务端拒绝所选组合，原样反馈错误和可用 trace，不擅自改写组合重试。
3. 先用 `--dry-run` 展示目标空间和出站策略。取得用户确认后，用对应的 `ec space upgrade` 提交。空间名称、描述或 Wiki 学习规则通过 `ec space edit` 单独修改。
4. 通过 `ec stat` 回读已保存的策略，通过 `ec item status --scope space` 查看学习进度。回执可能省略或沿用任务 ID。提交成功表示配置保存，按实际进度和产物判断构建是否完成。写入结果不明确时先读回配置和进度，再判断是否需要提交。
5. Wiki 可通过 `ec tree` 和 `ec read` 核验。图谱查询前用 `ec ls` 核对 `capabilities.graph`，再用已知实体或关系执行 `ec graph-search` 并核对证据。仍在构建或返回 `GRAPH_NOT_READY` 时报告当前状态。

```sh
dws ec space upgrade --context-set '<空间UUID>' --learning-method emb --learning-method wiki --dry-run --format json
dws ec space upgrade --context-set '<空间UUID>' --learning-method emb --learning-method wiki --learning-method graph --dry-run --format json
dws ec item status --context-set '<空间UUID>' --scope space --format json
```
