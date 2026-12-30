# 企业知识接入与检索

用户希望根据团队已有资料回答问题时，先运行 `dws schema ec --summary` 选择检索指令，再通过该指令的 Help 核对参数。引用查到的资料作答。只查知识库名称、节点、成员时使用 Wiki。

按目标构建团队知识空间时，先运行 `dws ec spec ls --format json` 选择场景。团队知识空间构建流程见 `dws ec spec read --id create-team-space --format json`，依照其中的输入、确认和验收步骤操作。首次关联 Agent 本地记忆时，先运行 `dws ec memory link --check --format json`，再按回执完成关联。上传资料前，用对应子命令的 Help 核对参数和目标空间。

## 判断检索结果

- `dws ec search` 完全成功（`outcome=success`、`ok=true`、退出码 0）时从 `data.evidence` 取候选；部分覆盖且有可用结果时返回 `outcome=partial_failure`（退出码 7，`ok=false` 且无顶层 `error`），候选与来源诊断均位于 `data.succeeded[0].result`（如 `data.succeeded[0].result.evidence`、`sourceResults`、`errors`、`evidenceReview`）。用 `dws ec read --read-ref` 核实原文。已有可用候选时优先核对作答，不要把有命中的 `partial_failure` 解释为检索失败，不要因部分覆盖反复重试，回复用户时不额外转述 `partial` 内部状态。空数组只表示本次未命中。
- 找操作图时，用页面名、按钮文字或图题查找，用 `dws ec read --read-ref "$READ_REF"` 回读上下文。在对应步骤下优先展示相关图片或图片链接。仅有图注时按文字回答，不推测画面。
- 找入口时，核对正文里的链接指向。优先展示已核实的原文链接，用标题作链接文字，缺少地址时给文档名和章节，不把 `readRef` 拼成网址。详细建议见 `dws ec spec read --id knowledge-retrieval --format json`。
- 精简输出只筛字段，不截断摘要。已有引用时直接核对，字面定位用 `dws ec read --read-ref "$READ_REF" --match "$TEXT"`。需要续读时只将 `--read-ref` 的值换成回执的 `nextReadRef`，保留匹配条件，不手算偏移量。
- 收到 `SCAN_INCOMPLETE` 时保留证据，不重复全空间扫描。缺少引用时先在原范围用 `dws ec search --query "$QUERY"` 定位。未扫完不能证明内容不存在。
- 仅当整次检索没有命中时才提示 `RECALL_UNAVAILABLE`。已有命中就先核实证据，不因这条提示等待或重试。
- 某个来源不可用时，按对应结果中的 `sourceResults` 和 `errors`（`outcome=success` 在 `data` 下，`outcome=partial_failure` 在 `data.succeeded[0].result` 下）判断是否影响答案。默认 `simple` 与 `--detail full` 的 JSON 回执均保留各来源的 `status`、`reason` 与 `errors`（如需未聚合原始明细与额外元数据可加 `--detail full`）。例如原文足够核实时直接作答；需要准确计数或判断不存在时，先补查缺少的来源。
- 完全失败（`outcome=failure`）时按顶层 `error` 的原因和提示处理（注意 `outcome=partial_failure` 的 `ok` 也为 `false` 且无顶层 `error`，应读 `data.succeeded[0].result` 而非顶层 `error`）。权限不足时停止访问对应来源。答复只说明具体原因，不转述内部状态。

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
6. 核对单次编译或重建的发布变更清单时，用 `dws ec wiki build-changes --context-set <空间UUID> --task-id <taskId> --format json`（仅 `changeStatus=ZERO_CHANGE` 表示确认零改动；`UNAVAILABLE`、`LEGACY_UNTRACKED` 或空列表均不代表零改动；失败保留旧版且 `publishedVersion` 为空时按未知处理，不代填当前版本）。查询单页修订历史、历史正文和两版差异分别用 `dws ec wiki revisions`、`dws ec wiki revision`、`dws ec wiki diff`，遇到 `PERMISSION_DENIED` 或 `WIKI_CONTENT_PURGED` 时如实报错，绝不降级为空历史或当前最新版正文。

## 个人工作上下文（`dws ec dq`）

`dws ec dq` 走个人工作上下文 MCP `11137`，由登录态自动注入身份，禁止传顶层身份字段。`11137` 负责个人元数据与全部增删改写；`10780`（`dws ec search` / `read`）负责正文内容检索与问答。

1. **我的知识（`ec dq knowledge`）**：用 `dws ec dq knowledge ls --read-state unread,seen,opened_before,unknown --include-counts --format json` 查未确认打开的资料（默认 `includeActions=false` 避免 24 KiB 裁剪，严禁传 `read`）。将 `data.items[].key` 原样传给 `knowledge get` 或 `knowledge update`（标已读用 `--read-state opened`，链接参数固定 `--link`，清空传 `clear`，删除/恢复用 `--action delete|restore` 单独提交）。
2. **工作事项台账（`ec dq work`）**：用 `dws ec dq work ls --category pending --limit 20 --format json`（`limit <= 50`）查询待办，取 `itemId` 调 `work get` 读取原文证据与 `editVersion`，再带 `--expected-edit-version` 调 `work update`（改人优先用 `--add-owners`/`--add-collaborators`）；多条改同状态用 `work batch-update` 并按逐项 `results` 核对结果。
3. **作息、画像、口吻与个人业务记忆**：用 `dws ec dq rhythm get` 查看可打扰时段与 `overrideVersion`，用 `rhythm set --start HH:MM --end HH:MM`（北京时间同日，开始早于结束）或 `--reset` 修改；读画像用 `dq profile get`，读口吻用 `dq tone get`，查个人业务记忆用 `dq memory ls/get`（注意区分本地 Agent 记忆初始化命令 `dws ec memory link`）。
4. **找同事与重点工作伙伴（`ec dq person` / `ec dq partner`）**：
   - 按姓名、花名、拼音或模糊称呼定位在职同事：用 `dws ec dq person resolve --query "<原称呼>" --format json`（每次仅传一人，1～40 字，保留用户原称呼；`--limit` 1～10）。仅唯一确定命中且 `needConfirm=false` 时可直接采用；存在歧义、模糊匹配或未命中时先向用户确认，禁止猜测或直接写入。默认不放宽（`loose=false`），仅语音转写误差、明显错别字或默认未命中且疑似错字时再显式加 `--loose`。
   - 按协作紧密度查看本人重点工作伙伴：用 `dws ec dq partner ls --limit 5 --format json`（支持 `--tier close|regular|occasional|rare`、`--include-completed`、`--items-sort`，均可省略；`data.data.partners` 为空时如实提示，按人名找人引导到 `ec dq person resolve`）。
   - 查看某位伙伴的互动明细、协作资料与关联事项：从 `partner ls` 返回的 `data.data.partners[].ccPersonId` 原样取值，调用 `dws ec dq partner get --person-id "<ccPersonId>" --include-items --format json`（切勿混用 `person resolve` 返回的 `userId`、`writeToken` 或其他 ID）。仅看互动与协作资料传 `--include-items=false`；关联事项分页用 `--items-limit` 与 `--items-offset`（续页传上一页的 `meta.pagination.next_token`）。找不到伙伴（`NOT_FOUND` / HTTP 404）时重新运行 `dws ec dq partner ls --format json` 核对有效 `ccPersonId`。
5. **错误恢复**：遇到 `401/403` 先查 `dws auth status --format json`；遇到 `ITEM_MERGED` 重查有效 `key`/`itemId`；遇到 `OVERRIDE_VERSION_CONFLICT` / `EDIT_VERSION_CONFLICT` 先重读当前配置或详情；遇到伙伴 `NOT_FOUND` 重跑 `dws ec dq partner ls --format json`，禁止盲重试或覆盖。
