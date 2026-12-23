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

| 用户目标 | 入口 |
| --- | --- |
| 创建企业、团队或个人知识库 | 按适用 SPEC 用 `dws ec mkdir`，核对受众、来源和空间类型。默认仅构建 RAG（`emb`），需要 Wiki 时同时传入 `--learning-method emb --learning-method wiki`。 |
| 为已有知识空间开启 Wiki 或图谱 | 用 `dws ec spec read --id upgrade-space-learning --format json` 获取流程，再用 `dws ec space upgrade` 提交完整目标策略。通过空间级学习进度确认构建状态。 |
| 保存 Wiki 学习规则或按新规则重建已有 Wiki | 用 `dws ec space edit` 保存。用户确认重建时，再按 [Wiki 学习规则与重建](references/workflows.md#wiki-学习规则与重建) 提交、查状态和回读。 |
| 建立知识底座 | 用 `dws ec add-resource` 接入已有来源，用 `dws ec put` 或 `dws ec put-batch` 上传文件。选择来源 ID 时，先按 `dws ec add-resource -h` 的建议核对资源类型和原始标识。批量上传后保存回执给出的 `dws ec item status-batch` 命令，按原文件 ID 查询后台学习。 |
| 已配置连接器文档 | 用 `dws ec connector ls` 发现当前成员可用的实例，用 `dws ec connector call` 选源或读正文。用户要求接入时，按[连接器文档接入流程](references/workflows.md#接入连接器文档)提交并回读学习状态。 |
| 查资料、答业务问题、核对来源 | 用 `dws ec search --query` 检索证据。已知标题、文件名或 Wiki 路径时，用 `dws ec find --context-set` 定位。按需将结果里的 `readRef` 原样传给 `dws ec read --read-ref` 回读正文。 |
| 创建或更新知识 | 将新整理的内容保存成 Markdown，用 `dws ec put` 接入目标空间。更新现有 Wiki 页面用 `dws ec write`。 |
| 配置 Dataset 知识空间定时刷新 | 用 `dws ec ls` 找到目标空间 UUID。用 `dws ec task refresh-policy status --context-set <空间UUID>` 查询。确认平台、来源类别、开关和周期后，用 `dws ec task refresh-policy update --context-set <空间UUID> --platform DINGTALK --source-type KNOWLEDGE_BASE --enabled=true --interval-minutes 60` 设置，再用 status 回读同一类别。关闭时传 `--enabled=false` 并保留周期。 |

1. 首次接入或所关联的文件缺失时，按 `dws ec -h` 运行 `dws ec memory link --check --format json`，再运行 `dws ec memory link --format json`，按回执保存并回读宿主的抽象偏好。已有有效入口时直接复用。
2. 需要了解场景时，用 `dws ec spec ls --format json` 看适用条件，按匹配项的 `readCommand` 读正文。已掌握仍适用的规则可复用。收到明确的公开 URL 总结请求且未指定空间时，按 `dws ec spec read --id summarize-public-url --format json` 核对自动保存、已有个人空间选择和无匹配时的个人空间创建。明确不保存时只总结。
3. 无匹配场景时按 `dws ec -h` 继续。自然语言查已有知识用 `dws ec search`，查有权访问的客户及业务关系用 `dws ec customer-graph-search`，用返回的 ID 执行 `dws ec customer-graph-get`。需要细化检索范围、续页或续读证据时，按需读取 `dws ec spec read --id knowledge-retrieval --format json`。已有空间追加资料先核对实际目标 ID。参数和确认要求以当前子命令帮助或叶子 Schema 为准。业务命令使用 `--format json`，使用真实 ID，按当前身份和授权执行写入，回读后区分已受理、完成和失败。找不到 `ec` 时核对所用 DWS 制品和当前登录身份的灰度资格。收到未开放回执时如实说明，停止本次 EC 操作。
4. 出错后优先按结构化 `error.actions` 核对参数、权限或原任务状态。写入结果未知时先读回，避免重复提交。服务错误按 `dws ec -h` 给出含实际调用链、Trace ID 或关联标识的脱敏执行报告，说明当前可执行的下一步。
