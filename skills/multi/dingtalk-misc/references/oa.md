# OA 审批核心参考

已知命令直接执行。参数或安全语义不明时只查对应 leaf 的 compact Schema，Cobra flag 不明时查该 leaf 的 Help。不要加载产品级 Catalog。

## 按需加载

| 当前任务 | 读取范围 |
|---|---|
| 表单、个人和管理员列表、详情、任务、记录查询 | 只读本文件 |
| 同意、拒绝、转交、评论、追加抄送、撤销 | 只读本文件，报错再按 shared 契约查错误说明 |
| 发起审批、预测流程、组装字段 | [oa-create.md](oa-create.md)，按需查控件和节点 |
| 下载链接、下载/预览授权、上传附件 | [oa-attachments.md](oa-attachments.md) |
| 创建、更新模板及模板 JSON 文档模式 | [oa-template-write.md](oa-template-write.md)，按索引查控件和节点 |

普通查询不预读专项文档。

## 角色来源是对象身份的一部分

先固定用户要求的业务来源，后续 `processInstanceId` 和 `taskId` 必须继承该来源证明。

| 用户意图 | 唯一主来源 | 说明 |
|---|---|---|
| 待我处理、我要审批 | `dws oa +list-pending` 或 `dws oa approval list-pending` | 只处理当前账号待办中的任务 |
| 抄送我的、CC 我的 | `dws oa approval list-cc` | 不得用 pending、executed、submitted 或 admin 实例替代 |
| 我发起/提交过的审批 | `dws oa approval list-submitted` | 支持可选关键词；适合个人全景和模糊定位 |
| 已知模板和时间范围，查我发起的实例 | `dws oa approval list-initiated` | `processCode` 来自真实表单或详情 |
| 我处理过的审批 | `dws oa approval list-executed` | 不等于当前待处理，也不等于抄送关系 |
| 企业内某模板的审批、管理员统计 | `dws oa approval list-by-admin` | 仅在用户明确管理员意图且当前账号有权限时使用 |

`detail` 可访问不证明角色关系。主来源无目标时不得静默切换来源。管理员权限失败时不得用个人列表替代。

个人列表使用登录身份。切换组织或账号用全局 `--profile`，不得用 `--user-id` 覆盖。

当前范围完整且待办为空时只报该范围无匹配，不得改查 `list-submitted` 或 `list-initiated`。

## 查询收敛与分页

抄送用 `dws oa +list-cc`。默认只返回当前页。非空页缺 `hasMore` 时只补读一次，空页确认结束，非空则从该页续查。取前两页用 `--page-all --page-limit 2`。核对 `complete`、`stopReason`、`warnings`，中断时只引用 `partialResult`，不推断无审批。

### 时间字段与兼容入口

创建日期 `--create-time-from/to` 对应 `createTimeFrom/To`；审批完成日期 `--finish-time-from/to` 对应 `finishTimeFrom/To`，不能互换。“我处理过”是角色来源；创建、审批完成日期均不保证是个人办理日期，需先核实端点能力。

`+list-submitted`、`+list-executed`、`+list-cc` 支持 yyyy-MM-dd、yyyy/MM/dd、yyyyMMdd 和 RFC3339。正整数 10 位为 Unix 秒，13 位为 Unix 毫秒。无时区日期时间按 `DWS_TIMEZONE`（默认上海）解释。纯日期截止取上海日末，显式时刻按原值比较。起始不晚于截止。请求按上海日期筛选，支持单端，缺省不代表本月。

- `dws oa +list-executed --create-time-from 2026-11-20 --create-time-to 2026-11-30` 按创建日期筛选。上述三条命令的 `--start/--end` 仅对应创建日期，优先用 `--create-time-from/to`。完成日期用 `--finish-time-from/to`。
- `dws oa +list-pending` 无时间筛选时查上海日期 90 天前至今天的待审批。`--start 2026-11-27` 查至今天，可加 `--end`。两者支持日期、日期时间、RFC3339 或正整数毫秒，按上海日期筛选创建时间。`--create-time-from/to` 逐端优先，合并后起始不晚于截止。
- 需要直接按日期查待办：`dws oa approval list-pending --create-time-from 2026-11-20 --create-time-to 2026-11-30`。
- `+my-initiated` 当前不要求起止时间。需要“这个月发起的审批”，先按用户时区明确自然月边界，再用 `dws oa +list-submitted --create-time-from 2026-11-01 --create-time-to 2026-11-30`；不要把无时间的 `+my-initiated` 当成本月筛选。

1. 固定用户指定的角色、时间和关键词。
2. 确认读完仍为空，有依据才放宽一个条件（如去除关键词），说明变化且不超授权范围。有候选就停止扩展。
3. 按 `hasMore`、续页标识或总数判断余页。“全部”须确认读完，无证据不盲翻。
4. 放宽后仍明确为空就报告指定来源无匹配，不切换角色。
5. 定位时只取必要字段，选定后才读详情、任务或记录。只读请求涉及多个近似候选时逐个查证并分组交付，写入前须唯一定位每个对象。

没有固定“最多两次查询”的机械限制，每次扩展须有新证据或业务理由。

## 目标绑定与写操作闭环

任何审批决定、转交、评论、追加抄送或附件操作前，核对并保存：

- 角色来源和 profile；
- 流程名称/`processCode`、发起人、状态；
- `processInstanceId`、当前 `taskId`；
- 用户指定的金额、标记、附件、时间冲突等业务前提。

缺少或不匹配任何一项都停止。用户说“就是这条”只确认此前摘要中的同一实例；重新搜索到的相似对象必须重新核对。业务前提检查失败时，不得在审批意见里宣称该前提已满足。

按精确叶子的确认要求执行，仅在要求且已确认时追加 `--yes`。写后核对业务字段，退出码或能访问对象不足以证明成功。

## 证据绑定

- 流程名称和 `processCode` 必须保存为同一响应中的二元组；后续 Schema、实例和最终答复都不得把不同候选的名称与标识拼接。
- 请求、预测或提交 payload 只证明“计划发送”，不证明服务端已保存；只有详情、任务或记录中实际回读到的值才能标为“已验证”。
- 回读字段缺失、为空、值为字符串 `"[]"` 或输出被截断时，标为“未验证”，不得用请求值补齐。只有 `taskId` 也不能证明具体审批人已绑定。

## 高频读取闭环

所有结构化读取使用 `--format json`。

### 待处理审批及完整上下文

```bash
dws oa +list-pending --start 1785513600000 --end 1786118399999 --page 1 --limit 20 --query "补卡" --format json
dws oa approval detail --instance-id <processInstanceId> --format json
dws oa approval tasks --instance-id <processInstanceId> --format json
dws oa approval records --instance-id <processInstanceId> --format json
```

示例查上海时间 2026 年 8 月 1–7 日待办中的“补卡”。近 7 天按请求重算起止毫秒，精确时段再核对 `createTime`，缺时间不能断定匹配。保留关键词、模板和发起人筛选（`--query`、`--process-code`、`--originator-user-id`）。`--limit` 为 1–100，有后页按 `meta.pagination.next_token` 的页码续传 `--page`。核对 `instances` 和 `complete`，`null` 不作空页。中断保留 `partialResult` 并说明缺页，不能报零。仅完整成功的空数组可报无匹配。需排序时按真实创建时间比较。

`+list-pending` 为兼容入口，不在公开快捷命令目录。从目标行取 `processInstanceId`，按需查详情。成功回执中的 `result.formComponentValues` 才是表单字段，缺失不当空表。

### 个人审批全景

```bash
dws oa approval list-submitted --page 1 --limit 20 --query "<可选关键词>" --format json
dws oa approval list-executed --page 1 --limit 20 --query "<可选关键词>" --format json
dws oa approval list-cc --page 1 --limit 20 --query "<可选关键词>" --format json
```

三类来源必须分别执行，不能用 `&&` 合成一次大输出；可以并行，但须分栏保留来源标签。它们支持 `--process-code`、`--originator-user-id` 和 `yyyy-MM-dd` 创建/完成时间筛选；submitted/executed 还支持流程状态，cc 支持 `--unread-only`。某一来源返回 `hasMore=true` 且用户要求完整范围或分组统计时，只对该来源递增 `--page` 直到 `hasMore=false`；分页途中只保留实例 ID、标题、状态和创建时间等列表字段。用户要求每类最新一条时，对完整候选集按真实时间排序，只对非空类别分别读取 `detail` 和 `records`；只有读到该来源的空结果才能说该类别为空。

### 表单与我发起的实例

```bash
dws oa +search-forms --query "<关键词>" --format json
dws oa approval list-forms --cursor 0 --limit 100 --format json
dws oa approval form-schema --process-code <processCode> --format json
dws oa approval list-initiated --process-code <processCode> --start "<ISO-8601>" --end "<ISO-8601>" --cursor 0 --limit 20 --format json
```

已知关键词优先使用公开 shortcut `oa +search-forms`；名称搜索为空时，可去掉口语中的“流程/审批/申请”等通用后缀做一次有依据的放宽。放宽后已有候选就停止继续拆词或搜索其它同义词。只有用户要求枚举可见表单时使用 `list-forms` 并检查分页。多个相近模板时保留搜索响应中的 `(processName, processCode)` 绑定；只读链路逐项读取并分组交付，真正创建时再要求选定唯一模板，不根据近似名称擅自创建。

用户询问模板字段时，`form-schema` 的字段定义就是交付结果：最终答复至少列出字段名、是否必填及可见的类型或选项，不得只报告“已查到 Schema”。

`list-initiated` 的 `--start/--end` 保持 ISO-8601，时间跨度不得超过 120 天。

### 查询可管理的审批模板及详情

```bash
dws oa approval template list --format json
dws oa approval template detail --process-code PROC-EXAMPLE --format json
```

- `template list` 无业务参数，调用 `oa/list_manage_templates`，查询当前用户在当前组织可管理的模板。
- `template detail` 只接收一个必填的 `--process-code`，调用 `oa/get_template_detail` 时转换为单元素 `processCodes` 数组。
- 两个命令通过统一输出的 `data.templates` 返回模板数组；详情中的 `schemaContent` 和 `processConfig` 保留为服务端 JSON 字符串，其余模板字段原样保留。
- 管理权限列表与 `list-forms` 的可发起模板列表语义不同。查看审批实例使用 `oa approval detail`；读取发起审批所需字段定义使用 `form-schema`。
- 服务端 `success=false`（例如 `dingOpenErrcode=830001`）会使命令失败。

### 管理员模板实例

```bash
dws oa approval list-by-admin --process-code <processCode> --start "<ISO-8601>" --cursor 0 --limit 20 --statuses RUNNING,COMPLETED --format json
```

权限错误立即作为管理员查询失败交付，不尝试个人来源替代。`processInstanceId` 可继续用于 `detail`、`records` 和 `tasks`。

## 审批处理闭环

批量同意或拒绝须先读完所选范围的待办，再逐项核对 `detail` 和 `tasks`，指定实例也不例外。只认本人当前唯一可办的数字 `taskId`，缺失、歧义或不能精确表示时停止，禁选首项或传占位值。

按顺序预览总数、排除项及每项实例、任务、业务明细、动作、意见与影响。**逐项获确认**后才提交该项，变化须重审。按下表逐项回读，区分成功、失败和未知。未决先查证，禁止重放成功项，仅将确认未生效且仍需处理的项重新预览并确认。

| 意图 | 前置 | 写命令 | 写后验证 |
|---|---|---|---|
| 同意 | `list-pending → detail/tasks/records` | `dws oa approval approve --instance-id <id> --task-id <taskId> --remark "<意见>" --format json` | `detail` + `records` + 必要时 `list-executed` |
| 拒绝 | 同上 | `dws oa approval reject --instance-id <id> --task-id <taskId> --remark "<原因>" --format json` | `detail` + `records` + 必要时 `list-executed` |
| 转交 | 当前 `taskId` + 真实目标 userId | `dws oa approval redirect-task --task-id <taskId> --to-actioner-id <userId> --remark "<说明>" --format json` | `tasks` + `records` |
| 撤销我发起的审批 | 从 submitted/initiated 核对为本人发起 | `dws oa approval revoke --instance-id <id> --remark "<说明>" --format json` | `detail` + `records` |
| 评论 | 核对实例及来源 | `dws oa approval oa-comments --instance-id <id> --content "<评论>" --format json` | 用能展示评论的真实返回/读取结果验证；无法独立回读时明确说明 |
| 追加抄送 | 核对实例 + 真实 userId | `dws oa approval oa-cc-noticer --instance-id <id> --users <userId1,userId2> --format json` | `detail` 或对应真实返回验证 |

姓名先用 `dws aisearch person --query "<姓名>" --dimension name --format json` 解析并消歧，禁止把姓名直接当 userId。

## 发起审批路由

用户要创建、提交或发起审批时，继续读取 [oa-create.md](oa-create.md)。不要凭本文件直接组装 `form-values`，也不要用真实 `create-instance` 试探 payload。

## 附件路由

处理附件时继续读取 [oa-attachments.md](oa-attachments.md)。核心能力边界如下，保留这些语义用于快速选路：

| 目标 | 命令 | 关键边界 |
|---|---|---|
| 获取单个附件临时下载链接 | `dws oa approval attachment download-url` | 只返回链接，不保存文件 |
| 为当前用户授权下载 | `dws oa approval attachment authorize-download` | `fileInfos` 最多 10 项；不返回下载链接 |
| 授权审批内预览 | `dws oa approval attachment authorize-preview` | `fileIds` 最多 20 项；不等于下载授权 |
| 上传本地审批附件 | `dws oa approval attachment upload` | 返回附件元数据，供创建审批字段使用 |
| 上传本地审批图片 | `dws oa approval image upload` | 返回 mediaIdV2，供组装 DDPhotoField 图片控件 value |

附件实例也必须来自用户指定的角色来源。生成下载链接成功不能证明下载授权成功，反之亦然。

## 错误与最终交付

- 空结果不是错误，按“查询收敛与分页”处理。
- 参数或命令错误只在 Help/Schema 给出明确修正依据时纠正一次。
- 业务错误先读 JSON 中的 `retryable`、`retry_after_seconds`、`next_retry_at`、`hint` 和 `actions`；只有明确可重试才重试，参数变体不重置预算。
- 权限错误、不可重试错误或重复业务错误立即停止，不切换角色来源或相邻能力碰运气。
- 预留最终答复时间；没有成功字段和写后证据时明确说“未完成”。

<!-- VISIBLE_SHORTCUTS_START -->
## Shortcuts（无专用脚本/recipe 时优先）

以下 shortcut 同时进入公开 catalog 与 Runtime Schema。按本 skill/recipe 路由，命中时 Shortcut 优先于原子命令。参数只查 `dws schema --cli-path "oa +<shortcut>" --compact --jq '{cli_path,parameters,constraints,confirmation}' -f json`；仅需且已发布 `result` 时查 `--jq '{cli_path,outcomes:.result.outcomes,pagination}'`，字段级再查 `data_schema`；缺失不以 Help/样例推断。Schema 不可用才读一次已知 leaf Help；`unknown flag` 用同 leaf Help 修正一次。`unknown command` 禁 Help：错误 suggestion → 已加载 Skill/reference 明确入口；均无则报漂移。禁全 Catalog/root/parent/product Help；仅映射、接口或 provenance 审计省略 `--compact`。现有路由和 reference 均无法定位低频能力时，才用 `dws shortcut list --service oa --format json` 发现。

| Shortcut | 风险 | 适用场景 |
|---|---|---|
| `dws oa +search-forms` | read | 按关键字模糊搜索当前用户可见的审批表单 |
<!-- VISIBLE_SHORTCUTS_END -->

### 创建和更新模板路由

用户要创建或更新审批模板时，继续读取 [oa-template-write.md](oa-template-write.md)。不要凭本文件直接组装 `--schema-content` 或 `--process-config`。
