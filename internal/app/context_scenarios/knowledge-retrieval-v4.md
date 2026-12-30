# 知识检索最佳实践

## 回复中的来源注脚

采用检索或回读证据时，空间名、文档引用、说明和追问都放正文。空一行，回复最后一行只写一次短注脚。使用 Markdown 引用块，保留行首的 `> `，不加斜体。

> 检索结果来自【企业上下文】

混合来源只标明对应部分，例如 `> 发布窗口信息来自【企业上下文】`。没有命中、未采纳证据或仅调用失败时不标来源。

## 按问题选用文字、图片和链接

先用文字回答用户最关心的问题，优先展示与结论直接相关的原文引用、图片和链接。把出处放在对应结论旁，方便核对。

| 用户想知道什么 | 检索和核对 | 建议怎样答 |
| --- | --- | --- |
| 规则怎么写、数据是多少 | 用主题、关键原句或版本定位，回读正文核对条件、单位和例外。 | 先用文字给结论。需要逐字引用时只摘录核实过的原句，并标出章节。多项数据可用表格对照。 |
| 入口在哪里、步骤怎么做、图表说明什么 | 用页面名、按钮文字、图题或坐标轴标签检索，回读图注和相邻段落。 | 先写操作路径或图表结论。在对应步骤下优先展示相关图片或图片链接，用一句图注说明看哪里。只有图注或识别文字时，注明依据，别推断图中布局、颜色或趋势。 |
| 原文在哪、去哪里办理 | 按文档名或入口名称定位，核对链接指向、适用版本和访问范围。 | 优先展示已核实的原文链接，用文档标题作链接文字。区分说明文档和办理入口。缺少网址时给出空间名、文档名和已知章节，方便用户查找。 |

`readRef`、`nextReadRef` 和目录路径只用于定位或续读。用户只要简短结论时，保留关键依据即可。

## 按目标选择命令

| 适用场景 | 命令 | 使用的输入 |
| --- | --- | --- |
| 发现可检索空间及原文、Wiki、图谱能力 | ec ls | 可选 `--space-type`（`PERSONAL`、`TEAM`、`ENTERPRISE`）、`--page-size`、`--cursor`；使用回执中的真实空间 ID |
| 围绕问题检索证据 | ec search | 非空字符串 `--query`。可选 `--context-set`、`--source`（`raw`、`wiki`）和 `--detail`（默认 `simple` 精简并聚合错误，`full` 保留完整明细） |
| 浏览空间 Wiki 目录并定位页面引用 | ec tree | `--context-set` 必填（36 位标准小写 UUID）。省略 `--path` 自动选 `full`/`compact`；传 `--path ""` 或 `--path wiki` 看根目录 `directory` 视图；传 `folder.path` 下钻；支持 `--limit`（1–100，默认 50）和 `--cursor` 续页（短游标 `cur1_`，有效期 5 分钟，仅限 `ec tree` 且保持查询条件一致；过期返回 `REF_EXPIRED` 时需从第一页重查） |
| 顺着命中引用核对正文、字面定位或续读 | ec read | 原样传 `--read-ref`（支持 `wiki://`、`raw://` 及续读短游标 `cur1_`，向下兼容旧 `rc1.`、`wc1.`；`cur1_` 有效期 5 分钟，仅限 `ec read` 续读且不可跨工具混用，过期返回 `REF_EXPIRED` 时需通过 `ec search` 或 `ec tree` 重新定位），默认 `--max-bytes 32768`、上限 `65536`（长文档建议 `65536`）；默认 `--detail simple`，完整字段传 `--detail full`；局部字面定位可加 `--match` 与 `--context-lines`（0–20）。旧 Wiki 页面 ID 仍可用 `--context-set` 和 `--page-id`（与 `--read-ref` 互斥） |
| 查实体、属性或关系 | ec graph-search | `--query` 和可选的 `--context-set`。使用已发布图谱 |
| 展开实体的一跳关系 | ec graph-expand | 原样传 `--entity-ref`。可用 `--direction in`、`out` 或 `both` |
| 查当前组织有权访问的客户和业务关系 | ec customer-graph-search | 提供 `--query`、`--type` 或 `--filters`，如 `--type customer` |
| 查客户图谱对象、证据或关系分类 | ec customer-graph-get | 原样传回执中的 cg1 或 cg2 ID，可用 `--relation contacts` 等分类 |

## 通用判断框架（按证明程度、证据质量与覆盖范围决策）

`dws ec search` 完全成功（`outcome=success`、`ok=true`、退出码 0）时读取 `data.evidence`、`data.sourceResults` 与 `data.errors`；部分覆盖且有可用结果时返回 `outcome=partial_failure`（退出码 7，`ok=false` 且无顶层 `error`），候选与来源诊断位于 `data.succeeded[0].result`（如 `data.succeeded[0].result.evidence`、`sourceResults`、`errors`、`evidenceReview`）。已有可用候选或至少一个来源完成时，优先使用可核实的证据，不要把有命中的 `partial_failure` 解释为检索失败，不要因部分覆盖反复重试，不要向用户额外转述 `partial` 内部状态。完全失败（`outcome=failure`）时才看顶层 `error` 的错误码和建议，不当作零命中。分开用 `evidenceReview.evidenceState` 判断**证据可用性**，用 `evidenceReview.coverageState`、`sourceResults`、`errors` 和回读范围判断**覆盖完整性**（`--detail full` 保留完整结构化来源诊断）。只说明影响结论的具体限制。

| 任务证明程度 | 何时可停止并作答 | 何时应继续补查 | 何时必须提示限制 |
| --- | --- | --- | --- |
| **定位与事实核对** | 已取得直接原文证据（`directText=true` 且逐字核对条款/数值/上下文）并足以回答当前问题；即使个别来源不可用或单文档未读完，也可据实作答并标注覆盖限制 | 仅有摘要（`candidates`）、图谱推断、Wiki 整理或跨段残片（`lineIntegrity` 非 `complete_line`）时，优先用最相关 `readRef` 回读原文（可配 `--match` 与 `--context-lines`），必要时按 `nextReadRef` 续读 | 当未读完的内容或不可用的来源影响结论时，说明已核实的范围和具体限制；缺少依据的字段明确说明无法确认 |
| **综合与对照** | 各对比项均已核对对应原文或可靠来源，冲突点已查清来源与版本差异；若仅部分维度有证，可在标注保留项后部分交付 | 逐项列出有依据与缺证部分，**仅针对缺口**定向补查（避免整库重搜）；发现多源冲突时核对各自来源与发布版本，不把不同版本混拼 | 明确区分已证实维度与缺证/冲突保留项，不把单一来源推断外推为整体结论 |
| **穷举、计数、唯一性或否定判断** | 仅当覆盖范围完整且取得范围完整性证据（如全目录或完整文档 `coverage=full`）时才能下完整结论 | 覆盖不足（来源不可用、`truncated`、`hasMore=true`）时，在原授权范围内有界补查剩余页或未覆盖可用来源；不得无界重试 | **不能从未命中推出不存在，也不能将语义 Top-K 检索成功当成穷尽证明**；覆盖不足时如实说明已确认范围与未知部分 |

- **何时澄清**：仅在范围模糊且直接影响结论时澄清，一次追问一个未确认的问题；已有明确线索或单次低成本只读检索即可消除歧义时，不反复追问。
- **同一回执在不同目标下的差异**：例如 `search` 命中一条 `raw` 候选但 Wiki 不可用时——对于“定位与事实核对”，优先直接回读该 `readRef` 并标注未覆盖缺口；对于“穷举/计数/否定判断”，不能因已有候选而忽略未覆盖来源，必须先核对 `sourceResults`/`errors` 并说明未知范围。

## 渐进式查询与本地字面定位

1. 圈定问题、范围和已知线索；范围或意图尚不明确时一次追问一个未确认的问题。没有指定空间时，`ec search` 可由服务端确定范围；需要列出或按类型筛选空间时用 `ec ls`（可带 `--space-type`、手动分页续页保持相同类型与页大小）。按目录结构查找 Wiki 页面时，用 `ec tree --context-set <空间UUID>`。
2. `ec search` 与按引用 `ec read` 默认使用 `--detail simple`（精简冗余元数据、按同类原因聚合 `errors`/`sourceResults`，减少上下文消耗）；仅在需要完整原始字段或逐条证据明细时显式传 `--detail full`。保留每条完整的 `snippet` 和对应的 `readRef`。需要节省上下文时按字段筛选或按相关性分批核对，不对摘要做字符切片。证据已能回答问题就停止，只有缺少具体事实时才补查。
3. 浏览 Wiki 目录时，省略 `--path` 由服务端按规模返回 `mode=full` 或一级目录 `mode=compact`；遇到 `mode=compact` 时按返回的 `folder.path` 传入 `--path` 逐层下钻；遇到 `status=unavailable` 且 `reason=WIKI_NOT_BUILT` 表示空间未建 Wiki（正常业务态），改用 `ec search` 检索原文。
4. 证据节选不足或目录页返回 `readRef`（`wiki://` / `raw://`）时，用 `ec read --read-ref` 原样回读核对原文上下文，长文档建议直接传 `--max-bytes 65536` 减少翻页。在长文档中定位具体字面词句时，可附加 `--match '<字面文本>'` 与 `--context-lines 2` 在已读正文中本地匹配：保留原始换行和行内空白，并用 `lineIntegrity` 区分整行（`complete_line`）与跨段残片（`leading_fragment` / `trailing_fragment` / `cross_chunk_fragment`）。未读完时的未命中只针对已读范围，触发分页（`hasMore=true`）时将 `nextReadRef` 原样用作下一段 `--read-ref` 续读（优先 27 字符短游标 `cur1_`，向下兼容 `rc1.`/`wc1.`；有效期 5 分钟，仅限 `ec read` 续读，不可跨工具混用；返回 `REF_EXPIRED` 时需通过 `ec search` 或 `ec tree` 重新定位）。
5. 对 `ec ls`、`ec tree` 和 `ec graph-expand`，使用回执的 `nextCursor`（或 `meta.pagination.next_token`）续页，并保持原查询条件（如 `spaceType`、`pageSize`、`path`、`limit`、`direction`）。其中 `ec tree` 与 `ec graph-expand` 的分页游标使用短游标 `cur1_`（有效期 5 分钟，仅限原工具续页，不可跨工具混用；过期返回 `REF_EXPIRED` 时需重新从第一页查询）。展开邻居时使用邻居自己的 `entityRef`，省略旧游标。

## 按原因选择恢复动作

只有当本次检索总命中数为 0 时，才提示 `RECALL_UNAVAILABLE`。任一来源有命中就先核实证据，不因这条提示等待或重试。其他错误独立处理。

检索失败或个别来源不可用时，优先按结构化错误码与 `recoveryCategory` / `recoveryAction` 处理，**禁止无差别并发重试、跨版本拼接或探测无权资源**：

| 原因分类（`recoveryCategory`） | 代表性状态/错误码 | 建议动作（`recoveryAction`） | 处理规则 |
| --- | --- | --- | --- |
| **未就绪或暂不可用**（`not_ready_or_unavailable`） | `INDEX_NOT_READY`、`WIKI_NOT_READY`、`GRAPH_NOT_READY`、`WIKI_GENERATING`、`RECALL_UNAVAILABLE`、`SEARCH_TIMEOUT`、`QUERY_OVERLOADED` | `wait_for_condition` / `narrow_scope` / `switch_source` | 未就绪时用 `ec wiki stat` 或 `ec item status` 核对进度，待条件变化再查；超时或过载时缩小空间或来源范围单次复查；同范围有其他已开启来源可先换来源 |
| **覆盖受限**（`coverage_limited`） | `CAPABILITY_DISABLED`、`WIKI_NOT_BUILT`、`CONTENT_BUDGET_EXCEEDED`、`CONTEXT_SET_LIMIT_EXCEEDED` | `switch_source` / `narrow_scope` | 未开启某层时勿重复查该层，在同范围换用已开启来源或核对 `capabilities`；超预算时缩小 `--context-set`、`--max-bytes`、`--limit` 或下钻目录 |
| **引用失效或版本变化**（`reference_or_version_changed`） | `REF_EXPIRED`（含 `cur1_` 短游标 5 分钟过期）、`VERSION_MISMATCH`、`VERSION_CHANGED`、`CURSOR_INVALID` | `relocate` | 丢弃旧片段与旧游标，在原授权范围内重新通过 `ec search`/`ec tree` 定位或从第一页重新查询并重读，禁止跨版本拼接或跨工具混用 `cur1_` 游标 |
| **权限受限**（`permission_restricted`） | `PERMISSION_DENIED`、`FORBIDDEN`、`NOT_FOUND_OR_FORBIDDEN`、`ENTERPRISE_NOT_ENABLED`、`UNAUTHORIZED` | `stop` | 立即停止回读与重试；对 `NOT_FOUND_OR_FORBIDDEN` 只说明来源不可用或无权，不探测目标是否存在、不扩大查询范围 |
| **输入不合法**（`invalid_input`） | `INVALID_ARGUMENT`、本地参数校验失败（退出码 3） | `fix_input` | 对照对应命令 `--help` 修正参数、空间 UUID 或原样 `readRef`，修正前不重复调用 |

### 正文扫描未完成

收到 `SCAN_INCOMPLETE` 时保留已有命中，不重复全空间扫描，也不能据此断言原文不存在。已有引用时直接用 `dws ec read --read-ref "$READ_REF" --match "$TEXT"` 核对。没有引用时先在原范围用 `dws ec search --context-set "$SPACE_ID" --query "$QUERY"` 定位。需要继续匹配时，将返回的 `nextReadRef` 原样传给下一次 `--read-ref`，沿用匹配条件。`--max-bytes` 仅控制单段大小，不手算偏移量。穷举或计数时仍须核实覆盖范围。

## Wiki 未命中时

检索成功且 `data.evidence=[]` 只表示本次未命中，不能证明知识不存在。混合检索只有原文命中时，保留原文证据。先核对 `sourceResults` 和 `errors`，权限不足时停止访问相应来源。

- 新建或更新中的空间，用 `dws ec wiki stat --context-set "<空间ID>"` 核对发布和同步状态。`servingStatus=READY` 表示页面已可读取，`syncStatus=RUNNING` 时索引仍可能在更新。无需等整库完成才查证，也不能仅凭空结果认定索引故障。
- 在原授权范围内按已有线索选一条路径。按目录浏览 Wiki 页面并取得 `readRef` 用 `dws ec tree --context-set "<空间UUID>"`（支持 `--path` 下钻、`--limit` 与 `--cursor` 翻页）。允许查原文且尚未查过时用 `dws ec search --context-set "<空间ID>" --source raw --query "<原问题>"`。
- 用 `dws ec read --read-ref "<实际引用>"` 核对正文，说明证据来自原文还是 Wiki。仍无依据时说明“在本次检索范围内暂未找到”，列出未覆盖部分。需要 Wiki 结果时待同步有进展后再用原问题复查，不循环重试。

## 引用制度原句前

查看 `evidenceReview` 的 `evidenceState`、`type`、`directText`、`versionBasis`、`coverage` 和 `nextStep`。`type` 为 `graph` 时只说明图谱推断，`wiki` 表示整理内容，`raw` 的检索摘要仍须回读。`directText` 只说明是否拿到了原文文本，不能自动证明某个结论。只有在原文中逐字核对了相关条款才能引用。

例如需要同时核对某项制度的复核岗位与反馈时限时，若图谱缺边，不把其他岗位当作复核岗，在同一授权空间用 `ec search --source raw` 定位后用 `ec read --read-ref`（可配 `--match`）逐字核对同一条款的适用条件、岗位、时限起点和工作日数；只查到其中一项就说明其余项无法确认，没有依据时明确回答“无法确认”，不要扩大查询范围。

统一引用（`wiki://`、`raw://`）读取当时最新已发布版本，`versionBasis` 为 `latest_published`；续读游标（27 字符短游标 `cur1_` 及向下兼容的 `rc1.`/`wc1.`）为 `continuation`，有效期 5 分钟且仅限 `ec read` 续读，版本由服务端校验（过期返回 `REF_EXPIRED` 时需通过 `ec search` 或 `ec tree` 重新定位）；`provided` 表示旧版回执自带版本，`unknown` 表示版本依据不足。检查 `contentTruncated`、`hasMore`、`nextReadRef` 和 `location` 的字节范围，`complete` 也可能只返回一段。

## 确认可用的知识内容

- `ec ls` 回执里的 `capabilities.raw`、`wiki`、`graph` 表示当前可查询的产物。用 `ec stat` 核对空间 `learningMethods`，用 `ec item status` 核对实际学习状态。
- `ec mkdir` 默认构建 RAG（`--learning-method emb`）。明确只要某单层时单传 `--learning-method wiki`、`--learning-method emb` 或 `--learning-method graph`，需要组合时再重复传入（例如 `--learning-method emb --learning-method wiki`），不强制搭配其他层。
- 检索来源与编译枚举分开：原文用 `ec search --source raw`，Wiki 用 `ec search --source wiki`，图谱用 `ec graph-search`；不要把 `emb` 或 `graph` 传入 `--source`。
- 单层空间按已开启层查询，不要把未开启其他层误判为查询失败。区分未开启（`CAPABILITY_DISABLED`）、未就绪（`INDEX_NOT_READY` / `WIKI_NOT_READY` / `GRAPH_NOT_READY`）、无结果（`complete` 且证据为空）与缺权限（`PERMISSION_DENIED`）。
- 图谱是独立构建产物。只有空间的 `capabilities.graph` 为 `true` 才能验收实际实体和关系。检索返回 `GRAPH_NOT_READY` 时，保留该覆盖状态及已有证据，并用 `ec item status --scope space --algorithm-id graph` 核对空间级图谱进度。

## 检索示例

    dws ec ls --space-type TEAM --page-size 20 --format json
    dws ec search --query '本季度上线审批需要哪些材料？' --format json
    dws ec search --query '本季度上线审批需要哪些材料？' --detail full --format json
    dws ec tree --context-set '<空间UUID>' --format json
    dws ec read --read-ref 'raw://<空间UUID>/doc' --max-bytes 65536 --match '审批材料' --context-lines 2 --format json
    dws ec graph-search --context-set '<空间ID>' --query '系统 A 依赖哪些组件？'
    dws ec graph-expand --entity-ref '<回执中的 entityRef>' --direction out
    dws ec customer-graph-search --query '某客户的在跟商机' --type opportunity
    dws ec customer-graph-get --id '<客户图谱回执中的 ID>'

客户列表的总数使用 `source_result.total_count`。当 `has_more=true` 且有 `next_cursor` 时，保持查询条件并将游标原样传给 `--cursor`。若无续页游标，当前清单完整性待确认。
