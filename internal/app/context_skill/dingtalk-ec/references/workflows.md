# 企业知识接入与检索

用户希望根据团队已有资料回答问题时，先运行 `dws schema ec --summary` 选择检索指令，再通过该指令的 Help 核对参数。引用查到的资料作答。只查知识库名称、节点、成员时使用 Wiki。

按目标构建团队知识空间时，先运行 `dws ec spec ls --format json` 选择场景。团队知识空间构建流程见 `dws ec spec read --id create-team-space --format json`，依照其中的输入、确认和验收步骤操作。首次关联 Agent 本地记忆时，先运行 `dws ec memory link --check --format json`，再按回执完成关联。上传资料前，用对应子命令的 Help 核对参数和目标空间。

## 接入连接器文档

1. 用 `dws ec connector ls --format json` 获取当前成员可用的连接器实例和实际开放的工具。工具为空时核对实例是否启用、当前身份是否已授权。要求授权时请用户完成授权，再重新发现。
2. 用 `dws ec connector call` 按目录返回的 `inputSchema` 调用工具。若提供 `list_options`，逐层取得候选引用，再用 `list_resources` 找到所选文档。保留其 `resourceLocator`、`displayName`、同次查询的 `selectedPath` 和列表工具的版本。用户需要预览时调用 `read_resource`。
3. 用 `dws ec ls` 核对目标空间。按 `dws ec add-resource -h` 中的 `EC_CONNECTOR / OPEN_PLATFORM` 示例生成独立清单。一篇文档一项，`selection.name` 取该文档的非空 `displayName`，`pickerRefs` 为 `selectedPath` 序列化一次后的字符串。使用 `dws ec add-resource --context-set <空间ID> --sources-file ./connector-sources.json` 提交。
4. 按 `requestIndex` 对照逐项回执，用 `dws ec item status --context-set <空间ID> --source-id <sourceScopeId>` 查看学习进度。提交结果未知时先用 `dws ec source ls --context-set <空间ID>` 确认是否已添加。

## Wiki 学习规则与重建

1. 用 `dws ec ls` 和 `dws ec stat --context-set <空间UUID> --format json` 核对目标空间、当前规则和配置权限。支持开启 Wiki 的个人、团队和企业 Dataset 空间。确认规则仅应用于后续构建，还是同时重建已有 Wiki。
2. 用 `dws ec space edit --context-set <空间UUID> --wiki-learning-instructions '<规则JSON>' --yes --format json` 保存，再用 `ec stat` 回读。规则对象整体替换，保留仍适用的字段。选择仅影响后续构建时，回读后结束。
3. 要重建已有 Wiki 时，先用 `dws ec wiki rebuild --context-set <空间UUID> --dry-run --format json` 取得并保存 `data.arguments.requestId`。提交时传同一空间和 `--request-id <requestId> --format json`，按提示由用户确认。提交结果不明且没有 `taskId` 时，经用户确认后用原空间和键获取原提交结果。已有任务 ID 时直接查询。
4. 用 `dws ec wiki rebuild-status --context-set <空间UUID> --task-id <taskId> --format json` 查进度。仅 `SUCCEEDED` 与 `REPLACED` 同时出现时确认切换。用 `dws ec tree` 浏览新版目录，再以同一空间和返回的页面 ID 调用 `dws ec read` 核对正文。失败或未确认时保留错误码、任务 ID 和可用的 Trace ID。
5. 遇到 `InvalidReuildSources` 时，核对同一空间有哪些可用于重建的来源以及资料是否已学习。资料就绪后，经用户确认用新的 `requestId` 发起新一轮重建。
