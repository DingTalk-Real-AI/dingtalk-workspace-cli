# Context 空间、来源与本地文件

`dws ec` 使用当前身份的已发布 Context MCP。命令中的空间 ID 选择资源，权限由服务端检查；不能通过 JSON 清单指定调用者身份。

空间发现使用 `ec ls`，统一通过 `list_spaces` 列出可检索空间并保留原文、Wiki、图谱能力与 `spaceType`。支持可选 `--space-type`（`PERSONAL`、`TEAM`、`ENTERPRISE`，作为业务参数传递，不注入 `tenantId=pc`），以及 `--page-size` 和 `--cursor` 组合分页。

自然语言检索使用 `ec search --query`（稳定 Schema 标识 `ec.ask` 指向 `ec search`）。`ec find` 和 `ec grep` 已弃用，仅供仍提供对应工具的环境兼容旧脚本。新流程用 `ec search` 获取候选，拿到引用后用 `ec read --read-ref <引用> --match <原句>` 核对当前片段。按目录浏览 Wiki 页面使用 `ec tree --context-set <空间UUID>`，返回可直接回读的 `wiki://` `readRef`。`ec read --read-ref` 默认读取 32768 字节、上限 65536 字节（长文档建议传 `--max-bytes 65536`），支持 `wiki://`、`raw://` 及续读短游标 `cur1_`（向下兼容旧长句柄 `rc1.`、`wc1.`；`cur1_` 有效期 5 分钟且仅限原工具续页/续读，过期返回 `REF_EXPIRED` 时需通过 `ec search` 或 `ec tree` 重新定位）；既有 `ec read --context-set --page-id` 仍用于按页面 ID 读取或编辑视图（与 `--read-ref` 互斥）。`ec graph-search` 和 `ec graph-expand` 用于已发布图谱。

客户图谱使用 `dws ec customer-graph-search --query '某客户的在跟商机' --type opportunity`。拿到对象或证据 ID 后，用 `dws ec customer-graph-get --id '<回执中的 ID>'` 读详情。查某客户联系人时可加 `--relation contacts`。查客户总数使用 `--type customer` 回执里的 `source_result.total_count`。当 `has_more=true` 且有 `next_cursor` 时，原样传入 `--cursor` 并保持查询条件。登录身份需要有当前组织的客户图谱读取权限。

用 `dws ec tree --context-set <空间UUID> --format json` 浏览 Wiki 目录（底层调用 `list_wiki`）。省略 `--path` 自动返回 `mode=full` 或一级目录 `mode=compact`；传 `--path ""` 或 `--path wiki` 看根目录 `directory` 视图；传 `folder.path` 逐层下钻；支持 `--limit`（1–100，默认 50，保留已弃用别名 `--page-size`）、`--cursor`（原样传入上一页 `nextCursor`，短游标 `cur1_` 有效期 5 分钟，仅限 `ec tree` 且保持查询条件一致；过期返回 `REF_EXPIRED` 需从第一页重查）和可选 `--all`。`--wiki-id` 和 `--version-token` 已废弃，传入时会提示迁移，不会忽略指定版本后读取其他内容。页面项返回 `wiki://<uuid>/p/pid_<12hex>` 格式 `readRef`，可直接传给 `dws ec read --read-ref`。空间未构建 Wiki 时返回 `status=unavailable` 与 `reason=WIKI_NOT_BUILT`（正常业务提示）。

通过 `dws ec spec read --id knowledge-retrieval --format json` 查看证据、范围、续读与覆盖的操作说明。依据 `sourceResults` 和 `errors` 核对覆盖范围。

## 关联 Agent 本地记忆

用户无需提到 Context 或 CLI。对于查找组织 / 团队资料、知识问答、构建或维护知识空间的需求，Agent 先理解目标和范围，优先考虑 Context。
首次关联、或当前配置域尚未核过关联状态时，Agent 从 `dws ec -h` 获知接入规则，
先做只读检查，再执行一次正常初始化；只读检查不能代替接入和原生记忆保存：

```sh
./dws ec memory link --check --format json
./dws ec memory link --format json
```

命令本地执行，无需业务登录，不调用云端。它在已解析的 DWS 配置目录下创建独立的
`context/README.md` 和 `context/MEMORY.md`，以绝对路径返回 `readmePath`、`memoryPath`；
已有文件完整保留，只补齐缺失文件。`--check` 只检查，`--dry-run` 只预览，不创建 Context 目录或文件，
并返回 `hostMemoryStatus=not_requested`，不要求 Agent 保存宿主记忆。
`localMemoryReady` 表示两个独立文件已实际就绪，不表示宿主已经记住。

Agent 先读 `MEMORY.md` 的轻量摘要 / 索引，需要了解使用约定时才展开 `README.md`，
随后使用自己的原生 memory 能力保存 / 更新回执中的 `memoryInstruction`，
按其稳定 `key` 去重并回读。引导版本 9 要求在读取 EC 索引和选路前，用当前账号核对 EC Schema 摘要，资格不可用时回到已有的知识入口，并统一引导 `ec search`、`ec tree` 与 `ec read`。已有偏好版本落后时，Agent 按同一稳定键更新。已有独立文件中的旧命令可只替换相应引用，保留其余内容。
偏好存放的是适合使用 `dws ec` 的需求及独立文件入口，不绑定具体项目、资料、空间名称或 ID。
不需要用户选择 Agent 类型或反复要求“记住”；CLI 不改写 AGENTS.md、CLAUDE.md 或宿主私有记忆。
后续先读取 Agent 自身记忆并匹配当前 query，只有适合 Context 的需求才渐进式读取独立索引、
所需说明或 SPEC；不固定加载全部文件，不匹配则使用其他能力。有效入口可直接复用，
只有首次关联或独立文件缺失时才执行 `memory link`。

命令入口与 CLI 产品分组已统一为 `ec`；CLI Schema 叶子标识同步为 `ec.*`。`--context-set`、
`DWS_CONFIG_DIR` 下的 `context/` 目录、记忆键及后端接口名保持原契约。
`hostMemoryStatus=agent_action_required` 明确保存主体仍是当前 Agent；宿主没有可写 memory 时
如实报告，当前业务继续，不伪造保存成功。明确撤销的偏好不能自动恢复。

本轮仅实现通用独立文件与记忆引导；身份分区、空间索引与自动端云同步
仍待后续实现。实际业务的权限、状态与答案继续通过既有命令取得本次云端证据。

## 服务错误执行报告

`dws ec -h` 和 `memory link` 返回的记忆指引要求 Agent 在当前任务目录产出 Markdown 执行报告，并在回复中给出路径。每次尝试记录 CLI 版本、环境、含时区的调用时间、脱敏命令、已经观察到的 MCP 工具和有证据的下游接口、失败阶段及脱敏错误。优先引用 `--format json` 回执中的 `error.trace_id`、`error.upstream_code`、`error.stage` 和 `error.details.mcp_tool`。缺少 Trace ID 时写明「未返回」，另记已知的请求、空间、上传或任务 ID。

记录写请求是否已发出、是否受理、原任务回读结果和未确认事项。结果不明时先做原范围的只读核对，保留本次受理回执。除去令牌、上传凭据、签名链接和无关正文。

## 内置场景与使用顺序

Context 用于知识空间构建、资料接入、空间与 Wiki 浏览、知识检索问答及相关管理。
先理解用户 query 的目标、范围与已知信息，优先判断适用场景；需要了解场景时查询目录并取得完整 SPEC。已掌握适用 SPEC 可复用，已判断无适用场景也不必重复查目录。验收依据本次需求和适用 SPEC 的执行结果，不以查询次数判断。
无适用场景时根据 `dws ec -h` 和对应叶子 Help 继续任务；普通列表、问答、单文件上传无需反复加载构建 SPEC。

```sh
./dws ec spec ls --format json
./dws ec spec read --id create-enterprise-space --format json
./dws ec spec read --id create-team-space --format json
./dws ec spec read --id create-personal-space --format json
./dws ec spec read --id knowledge-retrieval --format json
./dws ec spec read --id summarize-public-url --format json
```

两个命令本地只读，不需要业务登录，不调用模型或业务接口。`spec ls` 返回轻量目录，
支持 `--page-size`（默认 20，范围 1～100）和 `--cursor`；续页读取 `meta.pagination.next_token`，
以 `endpoint_exhausted` 判断结束。游标绑定目录修订和页大小，变化后从第一页重读。
`spec read` 返回所选场景的完整正文、版本、SHA256 和场景步骤。企业和个人场景必填构建目的。
团队还需要明确知识贡献者，缺失时请用户补齐。团队方案确认时展示知识贡献者和管理员；企业方案确认时展示默认开放范围。

SPEC 指导发现、筛选、确认、编译和核验，不是执行引擎或新增的后端强制规则。
公开链接总结场景优先复用可写个人空间。多个空间都匹配时由 Agent 选一个，确认无匹配后按文章的长期主题用 `dws ec mkdir --space-type PERSONAL` 创建。查询失败或信息不足时不创建。创建后回读空间类型和写权限，再按同一空间 ID 接入总结。创建和接入遵守现有命令确认契约。
仅使用 SPEC 允许的来源，先排除再排序。加载企业 SPEC 不会自动扩大权限。贡献者范围、可见性、编译或写入无法落实时报告具体阻塞。
真实用户确认具体方案后才构建，必须回读空间、目录、页面和引用；受理或 pending 不等于完成。
无匹配时的回退仍受用户授权、已确认范围、排除条件及实际命令能力约束。

入选前围绕目的核对真实目录和正文；知识库只有部分条目相关时，选择具体文档。企业 V4 在当前组织内按质量和敏感性筛选，在线文档须核实实际阅读人数至少为 5，上传文件通过其余质量条件后由用户确认。团队 V5 逐位召回贡献者名下的钉钉文档、钉钉知识库与 AI 听记。两种场景均须核对实际使用权限，保留覆盖缺口及待核验项。

个人场景适用于为自己沉淀学习笔记、工作方法等知识。确认构建方案后用 `dws ec mkdir --space-type PERSONAL` 创建并回读实际类型和访问范围。空间默认仅本人可用，仅使用明确授权用于个人沉淀的钉钉知识库、钉钉文档（两者均包含 AI 表格）和 AI 听记。准备分享时重新核验内容和引用来源的共享权限。

## EC Skill 与灰度资格

CLI 内嵌 [dingtalk-ec Skill](../internal/app/context_skill/dingtalk-ec/SKILL.md)。默认账号具有 EC 灰度资格时，普通 DWS 命令可将它同步到 multi Skill 安装位置。Help、补全和 Schema 发现视图使用当前账号的灰度缓存；直接执行已知命令时可刷新过期资格。`schema --all` 始终导出完整的编译时接口契约。知识空间业务权限仍由服务端独立校验。

## 创建与添加

`dws ec mkdir` 支持 `--space-type TEAM|ENTERPRISE|PERSONAL`（映射 `tenantId=ec|ek|pc`）；`dws ec ls` 统一调用 `list_spaces`，将 `--space-type TEAM|ENTERPRISE|PERSONAL` 作为业务参数传递，不注入 `tenantId=pc`。

`ec ls --space-type TEAM` 自动翻完团队可检索空间；企业和个人同理。需要按游标手动分页时，可组合 `ec ls --space-type PERSONAL --page-size 20`，续页保持页大小与类型并传回执中的 `--cursor`。

创建时可用 `ec mkdir --wiki-learning-instructions '<JSON 对象>'` 设置 Wiki 学习规则，`ec put --name` 同样接受该选项。对象内可以提供 `wikiInstructions`、`wikiPageInstructions` 和 `wikiDirectoryInstructions` 三个可选字符串。规则适用于支持这项能力的 Dataset 空间，并用于后续 Wiki 学习。需要创建仅 Wiki 空间时使用 `ec mkdir --learning-method wiki`，需要同时启用 RAG 和 Wiki 时使用 `ec mkdir --learning-method emb --learning-method wiki`，再按空间 ID 接入文件。

用 `ec space edit --context-set <空间ID> --wiki-learning-instructions '<JSON 对象>'` 更新规则。省略选项保留原规则，`{}` 清空，非空对象整体替换。可以先用 `ec stat --context-set <空间ID> --format json` 读取现有规则并保留还要使用的字段。编辑后用同一命令回读。规则写入依赖已发布 MCP 声明该对象，缺少契约时 CLI 拦截写入。

Dataset 创建回执返回空间 ID 后，`ec mkdir` 确认实际类型。需要时 CLI 按该 ID 回读元数据。暂时无法回读时返回 `TYPE_VERIFICATION_PENDING`，按回执中的命令查询原空间。来源是否学完另用 `ec item ls` 回读。

`add-resource`、`rm`、`source refresh`、`source rm`、`acl` 各子命令仍保留 `--space-type` 供需要指定租户的调用使用。显式选择类型时，若对应的已发布 MCP 未声明 `tenantId`，CLI 会提示契约不支持该参数。指定类型的钉钉文档挂载先核验文档，再使用完整来源工具。

移除单条失效来源时，使用 `dws ec source rm --context-set <空间ID> --source-id <sourceScopeId>`，按提示确认，或在已获用户确认后传 `--yes`。
明确确认全组织可访问后再创建 `ENTERPRISE`。省略该选项时，创建和发现沿用既有流程。

```sh
./dws ec mkdir --name '项目资料' --space-type TEAM --dry-run
./dws ec ls --space-type PERSONAL --format json
./dws ec stat --context-set '<空间ID>' --format json
./dws ec stat --context-set '<空间ID>' --view runtime --format json
./dws ec wiki ls --context-set '<空间ID>' --format json
./dws ec tree --context-set '<空间ID>' --format json
./dws ec item status --context-set '<空间ID>' --scope space --format json
./dws ec item ls --context-set '<空间ID>' --format json
./dws ec item stat --context-set '<空间ID>' --item-id '<条目ID>' --format json
```

`ec stat` 默认读取元数据，Dataset 空间可省略 `generation`，CLI 保留服务端实际返回的字段。
运行态使用 `--view runtime`，存在游标时通过 `meta.pagination.next_token` 续读。
已有 Dataset 空间的上述读取命令可直接传空间 ID，由服务端解析归属。

`ec source ls` 使用已发布的 `context_personal_sources_list` 按空间 ID 读取来源分页。要查看 Dataset 的学习条目，使用
`ec item ls`。独立文件或单篇文档可用 `--name` 定位，再将实际 `itemId` 传给 `ec item stat`。只在查询知识库、目录、会话等聚合来源的下级条目时给这两个命令添加 `--source-id`。查看来源整体进度（包括单文件来源）用 `ec item status --source-id`。按学习代次筛选时从对应回执取 `--expected-learning-generation`。

读取 Wiki 正文时，先用 `dws ec tree --context-set <空间UUID>` 获取 `wiki://` `readRef`，再用 `dws ec read --read-ref '<readRef>' --max-bytes 65536` 读取正文（编辑视图仍使用 `dws ec read --context-set <空间ID> --page-id <页面ID> --view edit`）。

创建支持显式 `--idempotency-key`，同时适用于空空间、来源清单和 adoc 入口。
自动化应在用户确认方案后生成唯一操作键，保存原身份和完整参数，并在首次提交时传入该键。

```sh
./dws ec mkdir --name '<已确认的空间名称>' --idempotency-key '<本次操作键>' --dry-run
```

预览保留显式操作键。实际提交的成功和待确认回执在 `data.idempotencyKey` 返回操作键，写入回执异常时可在 `error.details.idempotencyKey` 取得原键。已知空间 ID 时，先按回执提供的 `ec stat` 核对原空间。原结果仍未确认时，保留回执中的操作键和可用 Trace ID 继续核查。恢复同一请求使用原键、原身份和全部业务参数。新的创建意图使用独立的键。

已有 adoc 入口继续可用：

```sh
./dws ec mkdir --name '产品知识' --source 'https://alidocs.dingtalk.com/i/nodes/<文档ID>' --dry-run
./dws ec add-resource --context-set '<空间ID>' --source 'https://alidocs.dingtalk.com/i/nodes/<文档ID>' --dry-run
```

完整来源通过 UTF-8 JSON 数组文件传入。创建与添加使用相同格式。每次 1～100 项，文件最多 4 MiB。`--source` 和 `--sources-file` 互斥。清单只接受来源引用和对应业务字段。

企业或团队 Dataset 空间的钉钉来源可以逐条指定可选的 `sourceUid`，填写来源所属成员的原生数字 UID（64 位正整数）。例如 `[{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["<真实文档ID>"],"sourceUid":123456789}]`。省略时按本人接入。为其他成员接入需要同组织超级管理员权限，由服务端检查成员和来源范围。操作人仍使用当前登录身份。可用 `dws ec source validate --sources-file ./sources.json --local-only` 检查清单格式。

```sh
./dws ec mkdir --name '业务知识' --sources-file ./sources.json --learning-method emb --dry-run
./dws ec add-resource --context-set '<空间ID>' --sources-file ./sources.json --dry-run
./dws ec source ls --context-set '<空间ID>'
```

创建默认仅构建 RAG，CLI 发送 `learningMethods: ["emb"]`。可通过 `--learning-method` 单选 `wiki`、`emb` 或 `graph`，或重复传入任意不重复组合（如 `wiki` + `emb`、`wiki` + `graph`、`emb` + `graph`、`wiki` + `emb` + `graph`），CLI 按选择原样透传，不做组合限制，也不自动补齐或降级其他层。非强制兼容性提示：上游服务端版本可能对单选 `graph` 等组合有限制；若服务端拒绝，CLI 原样返回服务端错误和可用 trace，不自动改写参数或重试。使用旧入口 `--algorithm` 时仍保持原旧算法契约（`emb`，或 `emb` 加 `wiki`/`wiki-v2`），与 `--learning-method` 互斥，不混用。重放仍受支持的创建请求时，保留原参数及幂等键。创建统一调用 `context_set_create`。添加来源沿用目标空间的学习方式。Dataset 按空间 ID 添加和移除来源，服务端准入。其他空间先读取实际配置代次，再提交带幂等键的写入。已有空间调整学习方式使用 `ec space upgrade`，同样按选择原样透传（上游升级接口当前可能要求包含 `emb` 或完整组合，服务端拒绝时原样回传错误与 trace）。

## 来源清单字段

创建、添加和校验共用同一个业务格式。已有目标空间使用 `dws ec ls` 查到的空间 ID，填入 `--context-set`。每项 `sourceIds` 填原系统资源 ID 的字符串数组。接入后，使用回执里的 `sourceScopeId` 查状态。CLI 会按来源类型映射请求字段。

添加已配置连接器中的文档时，先用 `dws ec connector ls --format json` 获取当前身份可见的实例、授权状态和工具 Schema。通过 `dws ec connector call` 按工具 Schema 调用 `list_options`（如提供）和 `list_resources`。将选中文档的 `resourceLocator` 原样保留，若回执包含非空 `displayName`，将它填入 `selection.name`。将本次查询的 `selectedPath` 序列化一次得到 `selection.pickerRefs`。`dws ec add-resource -h` 有完整数组示例，`dws schema --cli-path 'ec add-resource' --compact --format json` 的 `sources-file` 参数也列出了字段来源。`EC_CONNECTOR / OPEN_PLATFORM` 清单单独提交，每篇文档一项。

用 `dws ec add-resource --context-set <空间ID> --sources-file ./connector-sources.json` 提交。按 `results[].requestIndex` 对应清单行，以回执的 `sourceScopeId` 执行 `dws ec item status --context-set <空间ID> --source-id <来源ID>`。授权取当前登录会话，连接器选源权限与目标空间写权限分别由服务端校验。语雀预发工具带 `keyword` 搜索时使用 `pageSize=20`。

下表提供取值建议，其他已知有效的来源标识符仍按既有规则传入。查询时可加 `--format json`。命令返回多个标识时，用同条资源链接或详情核对标题、类型和归属，再原样传入所选字段。无法确认时，指出缺的是哪个标识符。

| 平台与来源类型 | 推荐查找方式 | 清单取值 |
| --- | --- | --- |
| 钉钉整库 `KNOWLEDGE_BASE` | `dws wiki space list --type orgWikiSpace` | `sourceIds` 优先取 `wikiSpaces[].workspaceId`，与同条 `spaceUrl` 的库标识核对。 |
| 钉钉文档、在线表格、演示、AI 表格或钉盘文件 `DOCUMENT` | `dws drive search --target file --query '<名称>'` 或 `dws wiki node list --workspace '<库标识>'` | `sourceIds` 取文件节点的 `dentryUuid`。查询结果里的 `fileId` 或 `nodeId` 可与原文 URL 节点标识核对。 |
| 钉钉文件夹 `DOCUMENT_DIRECTORY` | `dws wiki node list --workspace '<库标识>'` 或 `dws drive list` | `sourceIds` 取目录节点的 `dentryUuid`。钉盘列表同时返回 `fileId` 和数字 `dentryId` 时，优先取与目录链接一致的 `fileId`。可选 `workspaceKey` 指明所属知识库。 |
| 钉钉群聊和单聊 `IM` | 群聊用 `dws chat search --query '<群名>'`，单聊用 `dws chat +recent-conversations` | `sourceIds` 分别取 `result.groups[].openConversationId` 或已核对的 `data.conversations[].conversationId`。 |
| 钉钉听记 `FLASH_NOTE` | `dws minutes list all` | `sourceIds` 取 `result.itemList[].uuid`，即听记录制的原始标识。 |
| 钉钉日程 `CALENDAR` | `dws calendar book list` 和 `dws calendar event list` 可查候选 | 推荐使用同一条选源结果的事件 ID 与真实数字 `calendarId`。如果日历命令仅返回 `primary`，或只找到未核对的事件 `id`，请补齐 EC 选源标识。 |
| 钉钉邮件 `MAIL` | `dws mail message search` 查邮件，`dws mail folder list` 查文件夹，`dws mail mailbox list` 查邮箱 | `sourceIds` 取 `messages[].id`，或用 `folderIds` 填 `folders[].id`。两种方式都需从选源确认对应 `mailboxId`。邮箱列表的 `email`、`emailUid` 是否可直接替代须按实际合同确认。 |
| 钉钉审批 `APPROVAL` | `dws oa approval list-submitted` 或 `dws oa approval list-pending` | `sourceIds` 取 `result.values[].processInstanceId`，该值标识整笔审批实例。 |
| 钉钉待办 `TODO` | `dws todo task list` | `sourceIds` 取 `result.todoCards[].taskId`，原样作为正整数的字符串。 |
| 飞书 `FEISHU_ARCHIVE` | 已获授权的飞书连接器或选源界面 | 按 `resourceDomain` 取飞书原始资源 ID，文档另带 `documentType`，日程另带 `calendarId`。 |
| 业务系统 `DOCUMENT`、`KNOWLEDGE_BASE` | 组织已配置的业务系统连接器 | 分别取文档节点和目录节点的业务 ID，原样保留，与其他平台分开提交。 |
| 本地文件 | `dws ec put` 或 `dws ec put-batch` | 从本地文件路径发起上传。 |

手里已有可信原文链接时，可核对整库链接 `/i/spaces/<库标识>/overview`、文档链接 `/i/nodes/<节点标识>` 或目录链接 `/i/desktop/folders/<节点标识>`，把所选资源的标识填到 `sourceIds`。`spaceId`、`sheetId`、`tableId`、群号、人员 UID 和接入后的 `sourceScopeId` 各有独立用途。

每项 `sourceIds` 支持 1～100 个不重复的非空字符串。普通钉钉和业务系统按 ID 顺序展开为多个来源；MAIL 的多个邮件保留为一个邮箱选择，飞书资源保留为一个同域选择。展开后的总来源不能超过 100 项；回执 `requestIndex` 对应展开后从 0 开始的顺序，而不是原清单行号。来源数不等于其下的邮件 / 文档数量。

`sources.json` 示例（TODO 和 MAIL 可以放在同一份清单中）：

```json
[
  {"sourceType":"TODO","platform":"DINGTALK","sourceIds":["123456","234567"]},
  {"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"<邮箱ID>","sourceIds":["<邮件ID1>","<邮件ID2>"]}
]
```

```sh
./dws ec mkdir --name '待办与邮件知识' --sources-file ./sources.json --dry-run
./dws ec add-resource --context-set '<空间ID>' --sources-file ./sources.json
./dws ec item status --context-set '<空间ID>' --scope space
```

钉钉其他类型使用相同的 `sourceIds` 字段：

```json
[
  {"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["<dentryUuid>"]},
  {"sourceType":"KNOWLEDGE_BASE","platform":"DINGTALK","sourceIds":["<wikiSpaces[].workspaceId>"]},
  {"sourceType":"DOCUMENT_DIRECTORY","platform":"DINGTALK","sourceIds":["<根dentryUuid>"],"workspaceKey":"<workspaceKey>"},
  {"sourceType":"IM","platform":"DINGTALK","sourceIds":["<openConversationId>"]},
  {"sourceType":"FLASH_NOTE","platform":"DINGTALK","sourceIds":["<听记uuid>"]},
  {"sourceType":"CALENDAR","platform":"DINGTALK","sourceIds":["<事件uniqueId>"],"calendarId":"<calendarId>"},
  {"sourceType":"APPROVAL","platform":"DINGTALK","sourceIds":["<processInstanceId>"]}
]
```

MAIL 按文件夹选择时改用 `folderIds` 字符串数组，不能同时提供 `sourceIds`。可用成对的带时区 RFC3339 时间限定范围；CLI 自动转换成旧接口需要的毫秒字符串和数组序列化，不在清单中填写字符串化 JSON。

```json
[
  {"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"<邮箱ID>","folderIds":["<文件夹ID>"],"startDateTime":"2026-01-01T00:00:00+08:00","endDateTime":"2026-02-01T00:00:00+08:00"}
]
```

飞书统一用 `FEISHU_ARCHIVE`，由 `resourceDomain` 区分领域。同一项的资源使用相同领域和类型；不同文档类型或会话类型应分成不同项。

```json
[
  {"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"DOCUMENT","sourceIds":["<documentToken>"],"documentType":"docx"},
  {"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"WIKI","sourceIds":["<wikiResourceId>"]},
  {"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CHAT","sourceIds":["<chatId>"],"chatType":"GROUP"},
  {"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"MINUTES","sourceIds":["<minutesId>"]},
  {"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","resourceDomain":"CALENDAR","sourceIds":["<eventId>"],"calendarId":"<calendarId>"}
]
```

DOCUMENT 必填 `documentType`（doc / docx / sheet / bitable / slides / file）；CHAT 的 `chatType` 为 GROUP 或 P2P，可用带时区 RFC3339 `startDateTime` 作为归档起点，此时必须提供 `chatType`。Dataset 日程推荐提供明确事件及其 `calendarId`。CLI 仍可解析只含时间范围的清单，实际接入能力按服务端回执判断。

企业业务系统使用独立清单：

```json
[
  {"sourceType":"DOCUMENT","platform":"BUSINESS_SYSTEM","sourceIds":["<业务资源ID>"]}
]
```

公开发布的钉钉文档或知识库使用 `accessMode="PUBLIC_PUBLISHED"` 与 `publicLink={"url":"<公开发布链接>"}`。企业业务系统需由组织配置接入和外部身份。整库导入若已有连接器提供的旧格式，可保留目录原始 `externalSourceId` 和其明确的 `selectionFingerprint="ALL"`。网站和开放平台连接器的新增能力以当前发布工具为准。

CLI 根据明确的类型进行字段映射，但并不保证资源已授权或可学习。资源的最终准入、飞书授权、时间范围、业务系统身份及学习结果由服务端校验。

### 兼容性与 ID 边界

旧来源清单保留读取兼容，但新的帮助和示例只使用业务字段；同一项混用新旧字段会被拒绝，不猜测哪个优先。`--dry-run` 返回的是映射后的真实接口预览，不是供复制的业务清单格式。原 HSF / MCP 方法、字段、身份和权限校验均不改变。

`sourceIds` 是接入前的 taskId、邮件 ID、文档 ID 等资源标识；`source status`、`source refresh` 和 `item` 命令中的 `--source-id` 则是接入回执 / 来源列表返回的 `sourceScopeId`。二者不能互换。

`ec source ls` 和 `ec source status`（含 `--wait`）在服务省略 `hasMore` 时沿有效的 `nextCursor` 继续翻页，空页带游标也继续。服务明确返回末页，或沿游标取到无下一游标的空页后，标记 `complete: true`。如果服务未提供可继续翻页的游标且无法确认末页，标记 `complete: false`。需要了解总体构建进度时，执行回执给出的 `ec item status` 命令。

以下三条命令仅支持 SC 空间。`ec source status` 查询来源构建并支持等待，`ec source log` 查看来源更新日志，`ec source refresh` 提交单来源刷新。Dataset 空间用 `ec source ls` 查看已接入来源，用 `ec item status --context-set <空间ID> --scope space` 或 `--source-id <来源ID>` 查看学习进度。Dataset 尚未开放来源更新日志和单来源刷新。

## 来源接入异常排查

```sh
./dws ec source validate --sources-file ./sources.json --local-only
./dws ec source validate --context-set '<SC空间ID>' --sources-file ./supported-sources.json
./dws ec source validate --context-set '<SC空间ID>' --source 'https://alidocs.dingtalk.com/i/nodes/<文档ID>'
```

正常接入直接使用 `ec mkdir` 或 `ec add-resource`。服务端在提交时校验权限和来源准入。SC 的文档添加请求会携带当前配置代次。

遇到清单错误时，`--sources-file --local-only` 返回 `validationLevel=LOCAL_ONLY` 和 `availabilityChecked=false`，用于定位本地结构问题。SC 空间可指定 `--context-set` 核查接口支持的来源可用性。Dataset 的远端预检在 CLI 本地拒绝。使用 `ec add-resource` 接入时由服务端校验准入，再用 `ec source ls` 和 `ec item status` 核查已接入来源。

## 空间权限

```sh
./dws ec acl get --context-set '<空间ID>'
./dws ec acl ls --context-set '<空间ID>'
./dws ec acl set --context-set '<空间ID>' --enabled=true
./dws ec acl grant --context-set '<空间ID>' --bindings @bindings.json
./dws ec acl update --context-set '<空间ID>' --grant-id '<授权ID>' --space-role KNOWLEDGE_CONTRIBUTOR
./dws ec acl update --context-set '<空间ID>' --grant-id '<授权ID>' --content-visibility SOURCE_ACL
./dws ec acl revoke --context-set '<空间ID>' --grant-id '<授权ID>'
```

全组织开关让组织成员查看和问答已有原文权限的知识，单独授权的较高权限继续生效。单独授权支持 `USER`、`DEPARTMENT`、`DIRECTORY_ROLE`，`principal.id` 填对应主体的数字 ID 字符串。以下 USER 示例中的 `123` 仅为占位，须替换为被授权人在目标组织中已核实的钉钉原生 UID。不要用工号、未经核实的通讯录 `userId`、`corpId` 或 `unionId`。`--dry-run` 只验证请求结构，数字格式不能证明身份。通过 `spaceRole` 选择空间成员、知识贡献者或空间管理员，通过 `contentVisibility` 选择仅原文有权或空间全部知识。

```json
[
  {
    "principal": {"type": "USER", "id": "123"},
    "spaceRole": "SPACE_MEMBER",
    "contentVisibility": "SOURCE_ACL"
  }
]
```

授权前后用 `dws ec acl ls --context-set "$SPACE_ID" --format json` 核对已有记录。遇到 `INVALID_PARAMETER`，先核对主体类型、ID 和权限字段，勿换号试错。遇到 `CREATOR_BINDING_PROTECTED`，停止重试，保留创建者授权。

`acl ls` 的 `result.items` 返回单独授权。续页使用 `meta.pagination.next_token`。修改已有授权时可只提供一项，CLI 会从同一权限版本读取并保留另一项。变更实际授权前需确认对象、角色和问答范围。写入使用权限版本和幂等键，遇到版本冲突先重新核对；恢复同一请求时复用原版本、幂等键和完整权限值。

## 文件

```sh
./dws ec file capabilities
./dws ec file capabilities --context-set '<空间ID>'
./dws ec mkdir --name '本地资料' --dry-run
./dws ec put --context-set '<空间ID>' --file ./guide.pdf --dry-run
./dws ec put --name '本地资料' --file ./guide.pdf --dry-run
./dws ec put-batch --context-set '<空间ID>' --files ./one.md --files ./two.md --dry-run
./dws ec put-batch --context-set '<空间ID>' --directory ./documents --dry-run
./dws ec task status --operation-id '<文件接口返回的任务ID>'
```

### 从另一台终端找回 Dataset 批次

使用提交时的账号和组织，从 `ec ls` 获取空间 ID。无需本地回执即可查看近七天本人提交且仍有查看权限的批次。

```sh
./dws ec task list --context-set '<空间ID>' --limit 1 --format json
./dws ec task list --context-set '<空间ID>' --limit 1 --cursor '<上一页的 nextCursor>' --format json
./dws ec task list --context-set '<空间ID>' --status FAILED --format json
./dws ec task status --operation-id '<列表中的 taskId>' --limit 10 --format json
```

列表按提交时间倒序返回。可用 `--from`（含）、`--to`（不含）限制 Unix 毫秒范围。`FAILED` 也命中包含失败项的混合批次。列表和详情分别使用自己的游标，每页 1 至 100 项。空页也要检查 `nextCursor`，有值时保持原查询条件继续翻页。

`put-batch` 为 Dataset 中通过预检的文件按顺序登记一批（最多 1000 份），返回 `taskId` 和逐文件回执。登记失败时停止上传。受理不明时先按空间查找，避免重复提交。已登记文件不会自动换键重传。批次详情在 `result.summary` 给出全批统计，`result.items` 按登记顺序返回当前页。`uploadPhase=SUCCEEDED` 仅表示接入成功，文件学习以 `learningStatus` 为准。整批学习成功时 `learningReady=true`。单文件仍可按原 `operationId` 查询接入。

### 上传与接入

省略创建来源时可创建待上传空间。`ec put --name` 先创建默认的团队空间，仅构建 RAG（`emb`），再准备文件上传。需要指定空间类型或学习方式时，先用 `ec mkdir` 创建，再按空间 ID 上传。新空间尚未准备好时，CLI 返回 pending、真实空间 ID 及继续上传的命令。

每个文件的字节直传默认超时 30 分钟。`ec put` 和 `ec put-batch` 均可用 `--timeout 3600` 将其调至 1 小时，单位为秒，低于 1800 秒仍按 30 分钟，最高 24 小时。批量上传逐文件计时。此设置不会延长上传凭据有效期或后台学习时限。

同一已有空间用 `ec put-batch` 一次提交文件列表，或通过 `--directory` 上传目录下一级可见普通文件。CLI 内部按每组最多 5 份调度，默认同时上传 5 份，可用 `--concurrency` 调低，复用进程内连接和文件能力查询。stderr 展示逐项进度，JSON 逐项返回接入状态和已获得的 ID。用 `ec task status-batch --operation-ids <ID1> --operation-ids <ID2>` 并行查询接入。

Dataset 文件接入成功后由后台学习。保存回执给出的 `dws ec item status-batch` 命令，新开终端也可按原文件 ID 回读。命令只查回执中已接入且有文件 ID 的文件，逐项保留 `processingStatus` 与服务端失败详情。回查失败的条目按 ID 单独报告。学习成功以条目的服务端状态为准。

未登记的批量上传在限流或产品权限暂时无法核验时，CLI 对原请求最多退避重试两次。若仍未取得可用上传凭据，逐文件返回申请凭据阶段的错误，文件尚未直传。直传后提交结果不明确时，使用原 `operationId` 核对接入状态。

直传后立即确认接入。确认结果不明时查原任务，对未登记的上传，确认直传完成且原任务仍为 `PENDING` 时用原幂等键再次确认。服务端确认原任务因凭据过期而失败后，CLI 为未变化的本地文件重新申请一次上传凭据。部分失败时保留已受理项和待确认项的回执。

上传先读取服务端当前的全局及逐格式限制。服务端为音频声明了时长限制但没有单独字节上限时，CLI 按全局字节上限检查，最终准入以服务端初始化回执为准。上传和学习不可用、格式不支持、大小超限或依赖未就绪时，不初始化上传。每个上传条目必须为非空普通文件，上传期间保持打开的文件描述符，并在完成提交前检查大小及修改时间。

文件字节通过短期上传信息直传，支持 `OSS_POST`、`OSS_PRESIGNED_PUT` 与原生 `STS_SIGNATURE`。未支持的协议（例如协商为 `HTTP_TO_CENTER`）会明确失败，不会猜测协议或降级到其它组织/存储。直传不会打印上传凭据、附加业务 OAuth 或跟随重定向。单文件模式不会自动重传文件字节。未登记的批量模式仅在原任务被服务端确认为凭据过期且文件未变化时重新传输。

收到完整传输确认后才提交 complete。传输结果未知时不会提交学习，错误保留 uploadId/operationId 供核实。文件任务 SUCCEEDED 返回 success，并以 learningReady=false 提醒另查学习状态；上传接入操作与来源学习 READY 是不同状态；使用 `ec item status --context-set <空间ID> --scope space` 核对学习结果。命令 dry-run 不访问业务服务或上传字节，不能用作真实业务验收结果。

Markdown（`.md`、`.markdown`，扩展名大小写不敏感）上传固定声明 `text/markdown`，不依赖操作系统 MIME 注册表。原生 STS 回执中的无 scheme OSS 主机补全为 HTTPS；显式 HTTP 仍被拒绝。传输失败保留经过脱敏的具体原因和 uploadId/operationId，不输出签名 URL、凭据或服务端响应正文，也不会提交学习或自动重传。

### 错误恢复边界（2026-11-16）

真实 Agent 验收中，上传命令每次执行都会生成新幂等键。Agent 曾在未确认原写入结果时重新上传，并在收到 `FILE_UPLOAD_CLOSED` 后继续新建上传。收到这些错误时先核对原任务；仅凭 `NOT_FOUND_OR_FORBIDDEN` 无法判断是同步竞态、资源不存在还是权限不足。

上传失败通过现有错误信封的 `stage` 和 `details.write_request_sent` 区分阶段。会话及能力检查失败、尚未发出任何创建或上传写请求时，标记 `execution_started=false`；可以先执行原范围的只读诊断，在原准入条件恢复且仍获用户授权时继续原上传。一旦创建或上传写请求已发出，错误不再声称写入未开始；先核对原结果，禁止自动重新上传。已知的安全 `contextSetId`、`uploadId`、`operationId` 放入 `details`，有任务 ID 时 `actions` 指向原任务；不输出上传凭据。

只读诊断成功不证明原写入成功或没有副作用。只读命令收到 `NOT_FOUND_OR_FORBIDDEN` 且没有明确重试决定时，允许原范围内有界重试：默认等待 3 秒、同一轮最多 5 次；保留服务端明确的禁止重试、退避时间和下一次重试时刻。该策略不推断错误根因，也不授权重放写入。`FILE_UPLOAD_CLOSED`、`FILE_UPLOAD_EXPIRED`、`FILE_CLOSED` 明确停止本轮自动恢复、移除重复查询动作并保留原错误码；当前没有会话恢复入口时交维护者核实，不换键或新建任务绕过。

## 个人工作上下文（`dws ec dq`，MCP 11137）

`dws ec dq` 接入已发布的「个人工作上下文-业务」MCP `11137` 全部 18 个已上线工具。所有请求复用 EC 统一 Runner、单一 `--profile` 校验、鉴权、请求头、确认与错误处理，由登录态自动注入身份，禁止传入顶层 `appId`、`orgId`、`ownerId`、`corpId`、`userId`、`unionId`。

| 命令 | 底层 11137 工具 | 读写 | 关键约束 |
| --- | --- | --- | --- |
| `dws ec dq knowledge ls` | `list_personal_knowledge` | 只读 | 默认 `includeActions=false` 防 24 KiB 裁剪；严禁 `--read-state read`，查未读用 `unread,seen,opened_before,unknown` |
| `dws ec dq knowledge get` | `get_personal_knowledge_item` | 只读 | `--key` 原样取自 `items[].key` |
| `dws ec dq knowledge add` | `create_personal_knowledge_item` | 写入 | `--title` 与 `--link` 至少填一项；链接字段名为 `--link`（不改名 `url`） |
| `dws ec dq knowledge update` | `update_personal_knowledge_item` | 写入 | 标已读用 `opened`；清空传 `clear`；`delete`/`restore` 须单独提交，删除设软删屏障并同步清理 10780 |
| `dws ec dq work ls` | `list_work_ledger` | 只读 | `--limit` 上限 50；不筛选上级交办时省略 `--assigned-by-manager`；游标翻页 |
| `dws ec dq work get` | `get_work_ledger_detail` | 只读 | 返回 `evidence`、`editVersion` 及合并跳转 `redirectedFrom` |
| `dws ec dq work add` | `create_work_ledger` | 写入 | 手动新建 `origin=manual` 事项；优先级 `P0|P1|P2` |
| `dws ec dq work update` | `update_work_ledger` | 写入 | 支持 `--expected-edit-version` 乐观锁与增量 `--add-owners`/`--add-collaborators`；非 `open/in_progress/blocked` 动作须单独提交 |
| `dws ec dq work batch-update` | `batch_update_work_ledger_status` | 写入 | 1～50 条；`PARTIAL` 与 `ALL_FAILED` 保留逐项 `results` 回执 |
| `dws ec dq rhythm get` | `get_personal_rhythm` | 只读 | 默认 `includeStats=false`；返回当前可打扰时段与 `overrideVersion` |
| `dws ec dq rhythm set` | `set_active_hours` | 写入 | `--start`/`--end` 按北京时间同日设置，开始时间须早于结束时间，与 `--reset` 互斥；支持 `--expected-override-version` |
| `dws ec dq profile get` | `get_profile` | 只读 | 支持 `--mode full|brief|identity|work_style` 与 `--include-stale` |
| `dws ec dq tone get` | `get_tone` | 只读 | 支持 `--mode`、`--audience`、`--include-general`；`EMPTY`/`NEEDS_REVIEW` 正常返回 |
| `dws ec dq memory ls` | `list_memories` | 只读 | 查云端个人业务记忆（区别于 `dws ec memory link`）；游标翻页 |
| `dws ec dq memory get` | `get_memory` | 只读 | 按 `--mode full|brief` 与 `--kind` 读取当前生效的个人业务记忆 |
| `dws ec dq person resolve` | `resolve_person` | 只读 | `--query` 必填（1～40 字，单次一人原称呼），支持 `--limit`（1～10）与 `--loose`（默认不放宽）；唯一命中可采用，歧义/未命中先确认 |
| `dws ec dq partner ls` | `list_work_partners` | 只读 | 按协作紧密度查本人重点工作伙伴，参数均可省略；保留 `data.data.partners[].ccPersonId`，按姓名找人引导 `person resolve` |
| `dws ec dq partner get` | `get_work_partner_detail` | 只读 | `--person-id` 原样取自 `partner ls` 的 `ccPersonId`（勿混用 `userId`/`writeToken`）；支持 `--include-items`、`--items-limit`、`--items-offset`（保留显式 0）与 `--items-sort`；找不到伙伴引导重跑 `partner ls` |

职责边界：`11137` 是个人知识元数据与增删改写唯一事实源，`10780`（`dws ec search` / `ec read`）负责正文内容检索与问答；严禁用 `10780` 增删源代替个人知识写入。`person resolve` 的 `userId`/`writeToken` 与 `partner ls` 的 `ccPersonId` 不可混用。错误保留原始 `upstream_code`、`message` 及可用 `traceId`/`requestId`：`401/403` 引导核实 `dws auth status`，`ITEM_MERGED` 引导重查有效主键，`OVERRIDE_VERSION_CONFLICT` / `EDIT_VERSION_CONFLICT` 引导先重读最新配置或详情，伙伴 `NOT_FOUND`（含 HTTP 404）引导重跑 `dws ec dq partner ls`，禁止盲重试或覆盖。
