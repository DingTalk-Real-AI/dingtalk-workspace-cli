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
4. 用 `dws ec wiki rebuild-status --context-set <空间UUID> --task-id <taskId> --format json` 查进度。仅 `SUCCEEDED` 与 `REPLACED` 同时出现时确认切换。用 `dws ec tree --context-set <空间UUID> --format json` 浏览新版目录（大空间返回 `mode=compact` 时按 `folder.path` 传 `--path` 下钻），再将页面项返回的 `readRef` 原样传给 `dws ec read --read-ref <readRef> --max-bytes 65536 --format json` 核对正文。失败或未确认时保留错误码、任务 ID 和可用的 Trace ID。
5. 遇到 `InvalidReuildSources` 时，核对同一空间有哪些可用于重建的来源以及资料是否已学习。资料就绪后，经用户确认用新的 `requestId` 发起新一轮重建。

## 个人工作上下文（`dws ec dq`）

`dws ec dq` 走个人工作上下文 MCP `11137`，由登录态自动注入身份，禁止传顶层身份字段。`11137` 负责个人元数据与全部增删改写；`10780`（`dws ec search` / `read`）负责正文内容检索与问答。

1. **我的知识（`ec dq knowledge`）**：用 `dws ec dq knowledge ls --read-state unread,seen,opened_before,unknown --include-counts --format json` 查未确认打开的资料（默认 `includeActions=false` 避免 24 KiB 裁剪，严禁传 `read`）。将 `data.items[].key` 原样传给 `knowledge get` 或 `knowledge update`（标已读用 `--read-state opened`，链接参数固定 `--link`，清空传 `clear`，删除/恢复用 `--action delete|restore` 单独提交）。
2. **工作事项台账（`ec dq work`）**：用 `dws ec dq work ls --category pending --limit 20 --format json`（`limit <= 50`）查询待办，取 `itemId` 调 `work get` 读取原文证据与 `editVersion`，再带 `--expected-edit-version` 调 `work update`（改人优先用 `--add-owners`/`--add-collaborators`）；多条改同状态用 `work batch-update` 并按逐项 `results` 核对结果。
3. **作息、画像、口吻与个人业务记忆**：用 `dws ec dq rhythm get` 查看可打扰时段与 `overrideVersion`，用 `rhythm set --start HH:MM --end HH:MM`（支持跨午夜）或 `--reset` 修改；读画像用 `dq profile get`，读口吻用 `dq tone get`，查个人业务记忆用 `dq memory ls/get`（注意区分本地 Agent 记忆初始化命令 `dws ec memory link`）。
4. **错误恢复**：遇到 `401/403` 先查 `dws auth status --format json`；遇到 `ITEM_MERGED` 重查有效 `key`/`itemId`；遇到 `OVERRIDE_VERSION_CONFLICT` / `EDIT_VERSION_CONFLICT` 先重读当前配置或详情，禁止盲重试或覆盖。
