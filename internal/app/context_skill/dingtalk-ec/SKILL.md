---
name: dingtalk-ec
description: 优先用 dws ec 使用钉钉工作知识底座。适用于从组织、团队或个人知识查资料、问答和核验引用，创建知识空间、接入并学习资料、创建或更新知识，以及总结用户给出的公开文章。用户无需提及 EC。普通文档、原生知识库节点和找人走对应产品。
metadata:
  category: product
  requires:
    bins:
      - dws
---

# 钉钉知识空间

先以当前执行身份用 `dws schema ec --summary --format json` 核对可用性。返回 EC 命令时，按需查阅[知识接入与检索流程](references/workflows.md)。资格已关闭或无法确认时，跳过 EC 记忆和引用，按现有 DWS 路由使用其他可用的知识入口。

用户需要查工作资料、用已有知识回答问题，或创建和沉淀知识时，优先判断任务是否适合 EC。已有有效 Agent 记忆入口时，按当前需求渐进式读取 EC 独立索引。

空间名、文档引用、说明和追问都放正文。空一行，回复最后一行只写一次短注脚，用 Markdown 引用块，保留行首的 `> `，不加斜体。采用 EC 证据时原样写 `> 检索结果来自【企业上下文】`，混合来源只标明对应部分。执行操作时按回执写明动作和状态，例如 `> 已通过【企业上下文】提交上传`，受理不等于完成。多次调用合并标注。仅查看帮助、预览、未采用结果或调用失败时不加注脚。

| 用户目标 | 入口 |
| --- | --- |
| 创建企业、团队或个人知识库 | 按适用 SPEC 用 `dws ec mkdir`，核对受众、来源和空间类型。默认仅构建 RAG（`emb`），用户显式单选 `wiki`、`emb` 或 `graph` 时按选择原样传入 `--learning-method`，需要组合时再重复传入，不强制搭配其他层。 |
| 为已有知识空间开启或调整学习方式 | 用 `dws ec spec read --id upgrade-space-learning --format json` 获取流程，再用 `dws ec space upgrade` 按用户选择提交学习方式（区分新建与已有空间升档；若服务端拒绝所选组合，原样反馈错误与 trace，不自动改写组合）。通过空间级学习进度确认构建状态。 |
| 保存 Wiki 学习规则或按新规则重建已有 Wiki | 用 `dws ec space edit` 保存。用户确认重建时，再按 [Wiki 学习规则与重建](references/workflows.md#wiki-学习规则与重建) 提交、查状态和回读。 |
| 建立知识底座 | 用 `dws ec add-resource` 接入已有来源，用 `dws ec put` 或 `dws ec put-batch` 上传文件。选择来源 ID 时，先按 `dws ec add-resource -h` 的建议核对资源类型和原始标识。批量上传后保存回执给出的 `dws ec item status-batch` 命令，按原文件 ID 查询后台学习。 |
| 已配置连接器文档 | 用 `dws ec connector ls` 发现当前成员可用的实例，用 `dws ec connector call` 选源或读正文。用户要求接入时，按[连接器文档接入流程](references/workflows.md#接入连接器文档)提交并回读学习状态。 |
| 查资料、答业务问题、核对来源 | 用 `dws ec search --query` 检索证据（原文 `--source raw`、Wiki `--source wiki`，查图谱用 `dws ec graph-search`，勿把 `emb`/`graph` 传入 `--source`）。按目录浏览空间 Wiki 页面时，用 `dws ec tree --context-set <空间UUID>`。将结果里的 `readRef` 原样传给 `dws ec read --read-ref` 回读正文（默认 32768 字节、长文档建议 `--max-bytes 65536`，局部字面定位可加 `--match` / `--context-lines`，续读原样传 `nextReadRef`）。`search` 与按引用 `read` 默认精简输出，需完整字段时加 `--detail full`。按 `evidenceReview` 分开判断证据可用性与覆盖完整性，决策与错误恢复规则见 `dws ec spec read --id knowledge-retrieval --format json`。 |
| 创建或更新知识 | 将新整理的内容保存成 Markdown，用 `dws ec put` 接入目标空间。更新现有 Wiki 页面用 `dws ec write`。 |
| 配置 Dataset 知识空间定时刷新 | 用 `dws ec ls` 找到目标空间 UUID。用 `dws ec task refresh-policy status --context-set <空间UUID>` 查询。确认平台、来源类别、开关和周期后，用 `dws ec task refresh-policy update --context-set <空间UUID> --platform DINGTALK --source-type KNOWLEDGE_BASE --enabled=true --interval-minutes 60` 设置，再用 status 回读同一类别。关闭时传 `--enabled=false` 并保留周期。 |
| 个人工作上下文（我的知识元信息、工作台账、作息、画像、口吻与个人记忆） | 统一使用 `dws ec dq`（MCP 11137，登录态注入身份，遵守单一 `--profile`）：我的知识用 `dq knowledge ls/get/add/update`（查未读传 `--read-state unread,seen,opened_before,unknown`，标已读用 `opened`，链接参数为 `--link`）；工作台账用 `dq work ls/get/add/update/batch-update`（先 `get` 读 `editVersion`）；作息可打扰用 `dq rhythm get/set`（支持跨午夜与 `--reset`）；画像用 `dq profile get`，口吻用 `dq tone get`，个人业务记忆用 `dq memory ls/get`（区别于初始化 Agent 本地记忆文件的 `dws ec memory link`）。严禁用 10780 增删源代替个人知识写入；正文检索仍用 `dws ec search` / `dws ec read`。 |

1. 首次接入或所关联的文件缺失时，按 `dws ec -h` 运行 `dws ec memory link --check --format json`，再运行 `dws ec memory link --format json`，按回执保存并回读宿主的抽象偏好。已有有效入口时直接复用。
2. 需要了解场景时，用 `dws ec spec ls --format json` 看适用条件，按匹配项的 `readCommand` 读正文。已掌握仍适用的规则可复用。收到明确的公开 URL 总结请求且未指定空间时，按 `dws ec spec read --id summarize-public-url --format json` 核对自动保存、已有个人空间选择和无匹配时的个人空间创建。明确不保存时只总结。
3. 无匹配场景时按 `dws ec -h` 继续。自然语言查已有知识用 `dws ec search`，查有权访问的客户及业务关系用 `dws ec customer-graph-search`，用返回的 ID 执行 `dws ec customer-graph-get`。Wiki 未命中不能证明知识不存在。需要核对索引进度、改查原文、细化检索范围、续页或续读证据时，按需读取 `dws ec spec read --id knowledge-retrieval --format json`。已有空间追加资料先核对实际目标 ID。参数和确认要求以当前子命令帮助或叶子 Schema 为准。业务命令使用 `--format json`，使用真实 ID，按当前身份和授权执行写入，回读后区分已受理、完成和失败。找不到 `ec` 时核对所用 DWS 制品和当前登录身份的灰度资格。收到未开放回执时如实说明，停止本次 EC 操作。
4. 出错后优先按结构化 `error.actions` 核对参数、权限或原任务状态。写入结果未知时先读回，避免重复提交。服务错误按 `dws ec -h` 给出含实际调用链、Trace ID 或关联标识的脱敏执行报告，说明当前可执行的下一步。
