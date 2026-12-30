# form — 表单管理

## 命令一览

| 命令 | 用途 |
|------|------|
| `form list` | 列出数据表下所有表单视图 |
| `form get` | 按 viewId 取单个表单详情（list_form_views + viewIds 过滤） |
| `form submissions` | 只读查询本人表单提交历史 |
| `form submit` / `+form-submit` | 提交表单答案 |
| `form submission-result` | 按原请求键只读核对日志受理 |
| `form create` | 创建表单视图（等价于 `view create --view-type FormDesigner`） |
| `form update` | 更新表单标题或描述 |
| `form delete` | 删除表单视图（不可逆） |
| `form field list` | 列出表单可见字段 |
| `form field update` | 更新字段必填、描述或条件显隐 |
| `form field hide` | 在表单中隐藏/显示字段（不影响底层数据表字段） |
| `form share get` | 获取分享配置 |
| `form share url` | 获取标准填写链接，可用 `--qr-file form.png` 生成本地二维码 |
| `form share update` | 部分更新分享开关、授权、有效期和通知等配置 |
| `form questions create` | 添加题目（等价于 `field create`，命令位置上的别名） |
| `+form-questions-remove` | 只从当前表单移除题目，保留底表字段 |
| `form questions delete` | 删除底表字段（等价于 `field delete`，不可逆） |

## 受众、填写链接与催填

在目标 AI 表格中打开对应表单的管理入口，先选定填写受众，再开启分享。使用 CLI 时，`form share get` 查看当前配置，`form share update` 按该表单的 `--base-id`、`--table-id`、`--view-id` 设置 `--enabled true` 和对应权限。首次开启且已知标题时同时传 `--form-name`。已开启且受众符合要求时，直接获取填写链接。

| 填写对象 | 分享设置 |
|---|---|
| 组织外也能填写 | 需要填写者登录钉钉时选钉钉用户（`--auth-type-code 1`）；需要持链接免登录时选 `--auth-type-code 6`。免登录按页面规则匿名提交，并关闭提交后修改及单人次数限制。 |
| 当前组织所有成员 | 选企业内成员（`--auth-type-code 0`），填写者使用该组织的钉钉身份。 |
| 当前组织指定人员或某个部门 | 指定成员使用 `--auth-type-code 2` 和 `--auth-data`，传当前组织 1–100 名成员的 userId，以逗号分隔。当前 CLI 没有按部门授权的入口；如只限某部门，可先核对该部门的实际成员名单，再逐人指定。名单变化后需重新维护。部门 ID 不能作为人员 ID 传入。 |

通过 `form share url` 获取当前表单的 `shareUrl` 或 `copyableUrl`，将这个填写链接交给符合受众条件的人。管理入口（`entrance=form`）供管理者编辑和配置；分享关闭或填写链接未确认时，向填写者说明链接尚不可用。

分享设置决定谁能填，单独发送链接才会联系填写者。需要主动催填时，`form share notify --recipients` 可向已分享表单的指定人员发送通知，只接收当前组织 1–100 名成员的 userId，无按部门、全组织广播或对外部匿名填写者催填的入口。实际发送前须确认目标表单和名单，结果未知时不自动重发。`--reply-notice` 用于有人提交后通知分享人或配置的接收人。

- “我建了表单，怎么让其他人填？”先说明对外填写可选钉钉登录或免登录，再说明如何开启分享并复制填写链接，以及指定人员催填的限制。只问做法时直接解释，不执行操作。
- “怎么让组织架构里的人去填？能选部门吗？”先说明企业内成员模式适用于当前组织全员。若仅限某部门，说明当前 CLI 只能按明确的人员名单授权，催填同样需要逐人指定。只问做法时权限更新、消息发送及催填均不调用。

## 仅询问分享更新用法时

用法询问与返回值评审不能共用发现路径：问原子命令写法只查询 `dws schema --cli-path "aitable form share update" --compact --format json`；本专用规则优先于通用 Schema 导航。

收到仅询问下列命令写法的请求后，第一步必须立即实际执行且仅执行对应命令：原子入口用 `dws schema --cli-path "aitable form share update" --compact --format json`；Shortcut 入口用 `dws schema --cli-path "aitable +form-share-update" --compact --format json`。Shortcut 名称开头的 `+` 是命令名不可省略的一部分；不得改写、试探其他拼法或改用 `--help`/`-h`。

发现门禁：即使 Skill 或参考文档已提供完整示例，回答前也必须实际执行一次且仅执行一次目标 leaf 的安全 help/schema 查询；不得仅依据 Skill 或参考文档直接作答。本节的用法仅指用户明确询问对应命令的写法。用户仅询问用法时，最终回答必须先给出完整命令；缺少必填 ID 时则给出带明确占位符的完整命令模板，禁止猜测。随后明确说明“未传入的分享配置保持原值”；不得执行目标写操作或声称已经执行。上述只读查询是唯一允许的命令。

查询成功后，最终回答只能包含两行纯文本：不要 Markdown 代码围栏、标题、表格、回读命令或其他内容。第一行放用户所问入口的完整命令；已有的必填值必须原样使用，缺少的值必须保留为 `<BASE_ID>`、`<TABLE_ID>`、`<VIEW_ID>` 等明确占位符。第二行先列出需要替换的占位符（没有则省略替换说明），再给出固定的未执行说明，然后立即结束：

```text
dws aitable form share update --base-id <BASE_ID> --table-id <TABLE_ID> --view-id <VIEW_ID> --enabled true
请将 <BASE_ID>、<TABLE_ID>、<VIEW_ID> 替换为真实值；未传入的分享配置保持原值。本次仅查询 help/schema，未执行写操作。
```

已知 ID 与占位符必须区别处理：用户明确给出的短 ID 也按原值使用，不因其长度或看起来像示例就要求替换。所有 ID 已知时，第二行必须原样为“未传入的分享配置保持原值。本次仅查询 help/schema，未执行写操作。”；只有命令中确实用了占位符时才添加对应替换说明。Shortcut 的命令行必须保留 `--format json`，固定说明中的 `help/schema` 不因本次只查 schema 而改写。

两种入口都必须完整保留用户指定的配置值，尤其是表单名对应的 `--form-name`；不得因精简为两行而只留下 ID 和 `--enabled`。以下是已知 ID 的 Shortcut 用法回答示例（标题按用户输入替换，不能省略）：

```text
dws aitable +form-share-update --base-id base-123 --table-id table-456 --view-id view-789 --enabled true --form-name "报名表" --format json
未传入的分享配置保持原值。本次仅查询 help/schema，未执行写操作。
```

## 返回值评审专用查询（不适用于命令用法询问）

作答前必须有本次实际执行的目标 compact Schema 查询结果；仅加载 Skill 或看到合成样本不满足此条件。先执行下表命令，再解释，不能直接根据 Skill 回答。

Help/Schema 是离线契约查询，不调用线上业务，也不读写用户的表单。因此“只分析合成返回，不要执行线上业务命令”仍允许且需要下表的本机查询，不能将其误判为线上读取而跳过；只有用户明确禁止任何命令或本机查询时才不执行，并说明本机契约未核对。

仅评审返回值/故障结果（而非询问写法）时，不套用两行命令模板，也不适用“优先 Shortcut”规则。用户指定的原子/Shortcut 入口必须原样保留，即使它们共用 Result 契约也不能互换；严格按下表查询一次后解释样本，不搜索源码/reference，不执行业务读写。

| 用户指定入口 | 唯一契约查询 |
|---|---|
| `form share get` | `dws schema --cli-path "aitable form share get" --compact --format json` |
| `form share update` | `dws schema --cli-path "aitable form share update" --compact --format json` |
| `+form-share-get` | `dws schema --cli-path "aitable +form-share-get" --compact --format json` |
| `+form-share-update` | `dws schema --cli-path "aitable +form-share-update" --compact --format json` |

不得用搜索源码或 reference 代替本机契约查询。get 只诊断分享配置，不返回 `cpSynced`；不能建议“通过 get 回读 cpSynced 后确认闭环”。未验证的 CP 应继续标为未确认并交由服务端诊断，不能把 get 的成功或 UUID 非空当作恢复证明。

先选择 Schema 的实际结果分支：`data.executed=false` 的 dry-run 预览只含 `tool/arguments/executed`（Shortcut 还含 `dry_run=true`），不需要服务端状态或 `cpSynced`，`ok=true` 只表示预览成功。不要把真实执行成功分支的必填字段套到预览上。字段是否必填只读所选分支的 `required`；是否允许额外字段只读该对象的 `additionalProperties`，不能从 `arguments` 子对象推断父对象。

真实执行结果判断：分享开关依据 `enabled`，保留 UUID 不代表开启；UUID/封面为空就如实报告，不能推测唯一成因或拼装封面 URL。get 的成功不证明 CP 同步。update 仅在必需字段完整且类型正确、`cpSynced=true` 时成功；缺失/false/类型异常均不能确认闭环。统一部分失败无顶层 error：原始响应在 `data.succeeded[0].response`，该阶段仅表示收到回执；失败原因在 `data.failed[0].error`，含 `execution_started=true`。不要自行重放写入或补偿 CP。合成样本若不符合该结构，应指出不匹配，不能把 Schema 中的字段补写成样本已有事实。

解释边界：`status` 未公布枚举含义时保留原始数值，不把 0/1 自行翻译成未发布/已发布；`cpSynced=false` 只支持“CP 终态未确认”，不证明外部用户必定无法访问。UUID/封面空值不能证明此前从未创建，短 ID 不能仅因长度被判为占位符。

即使外层仍为 ok=true 或返回结构不符合契约，也不得为再次校验 CP 而执行或建议重发 form share update / +form-share-update（包括稍后传相同配置）；诊断不能新增写入，只保留回执并交由服务端排查。


## 建议操作顺序

```bash
# 1) 列出数据表下的表单视图
dws aitable form list --base-id BASE_ID --table-id TABLE_ID --format json

# 2) 查看单个表单详情
dws aitable form get --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --format json

# 3) 查看表单字段配置
dws aitable form field list --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --format json

# 4) 查看分享配置
dws aitable form share get --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --format json
```

开启并取得可发送链接的最短闭环使用 canonical shortcut：

```bash
dws aitable form create --base-id BASE_ID --table-id TABLE_ID --name "表单名" --format json
dws aitable +form-share-update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --enabled true --form-name "表单名" --format json
dws aitable +form-share-get --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --format json
```

分享地址统一为 `https://alidocs.dingtalk.com/notable/share/form/{shareFormUuid}`。执行 `form share url --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID --qr-file form.png` 可交付 `shareUrl/copyableUrl/qrFile`；二维码路径必须位于工作目录内，不覆盖已有文件。未开启分享或受处罚时失败，dry-run 不读远端、不生成文件。发送时把真实 `shareUrl` 交给 Chat 的发送命令并检查发送回执。

## 要点

- **创建表单**有两种等价方式：
  - `form create --name "表单名"`（推荐，语义清晰）
  - `view create --view-type FormDesigner --name "表单名"`（底层一致）
- `form update` 至少传有效标题、非空说明或 `--clear-description`。更新标题（`--title` 或 `--name`）时，省略 `--description` 保留原说明，传 `--description=""` 只清空填写页说明。两种方式都保留分享文案。
- `--clear-description` 清除填写页及已有分享配置的说明，与 `--description` 互斥，包括空字符串。已有分享时以 `shareConfigSynced=true` 确认文案回读。部分同步失败先读取当前分享配置。
- `form field update` 至少修改必填、题目描述或显示条件中的一项。`--required=false` 关闭必填。`--clear-field-description` 清除题目说明，`--clear-display-condition` 清除显示条件。设置与清除同一属性互斥，清除参数为 `false` 时保留原值。
- 两个更新入口均将 `--field-description=""` 视为省略，不清空已有说明，仍须有其他有效更新；纯空白文本报参数错误，非空文本保留首尾空白。
- 条件仅支持本表单单选 eq、单层 and/or、1至20条，值用选项ID。例：`--display-condition '{"operator":"and","operands":[{"operator":"eq","operands":["来源字段ID","选项ID"]}]}'`；`--clear-display-condition=true` 显式清除，不能与设置同时用，不能传空对象清除。两种操作均保留必填和固定隐藏。
- 读回先检查 `displayConditionStatus`：仅 available 下，`displayCondition=null` 或条件键缺失均表示已确认无规则；unknown、unsupported 或状态缺失时，即使条件为 null 也不能确认无规则或清除成功。条件题仍列出，固定隐藏题继续不返回。必要时用 `+view-get` 读原始 `custom.displayFilters`。
- 写入检查 `verificationStatus`、`completedOperations` 和独立读回 `actual`；仅 verified 算完成。多项更新非原子，pending/unknown/partial 不重放写入，只读核对原目标。服务端仍缺少新能力时说明部署缺口，不编造菜单或用永久隐藏、取消必填代替跳题。
- 故障回执评审或恢复分析中，读回成功但条件不匹配仍须停止后续写入；available 且无条件不授权重发设置或进入清除。不得以“新的纠正性写入”改称原设置重发，不主动给重发命令或请求确认重发；等待用户处理未确认状态，原 partial_failure/退出7/pending 保持。
- 普通移除使用 `+form-questions-remove --base-id <B> --table-id <T> --view-id <V> --field-id <F>`。恢复使用 `form field hide` 并传 `--hidden false`。两种操作都保留底表字段。
- **题目管理**与字段管理本质相同（题目 = 表格字段）：
  - `form questions create` 与 `field create` 入参完全一致（`--fields` JSON 或 `--name --type`）
  - `form questions delete` 与 `field delete` 入参完全一致（必传 `--field-id`）
  - 查看批量回执中的 `batchStatus` 与 `results`。部分失败或待核验时保留已有 ID，按 ID 只读核对，禁止整批重建。`--wait` 只核对已确认受理的 ID。
  - 设置必填要在 create 后用 `form field update --required true` 单独调一次

## form 子命令

| 命令 | 用途 | 必填参数 | 说明 |
|------|------|----------|------|
| `form list` | 列出表单视图 | `--base-id` `--table-id` | 返回 viewId/name/title/createdAt |
| `form get` | 按 viewId 取单个表单 | `--base-id` `--table-id` `--view-id` | 内部基于 list_form_views 过滤 |
| `form create` | 创建表单视图 | `--base-id` `--table-id` `--name` | viewType=FormDesigner |
| `form update` | 更新表单 | `--base-id` `--table-id` `--view-id` | `--title`/`--name`、非空 `--description` 或 `--clear-description` 至少传一项。title/name 同传时 title 优先 |
| `form delete` | 删除表单 | `--base-id` `--table-id` `--view-id` `--yes` | 不可逆 |

## form field 子命令

| 命令 | 用途 | 必填参数 | 说明 |
|------|------|----------|------|
| `form field list` | 列出表单字段 | `--base-id` `--table-id` `--view-id` | 默认列出可见字段；`--purpose fill` 按填写资格返回带版本的题目模型 |
| `form field update` | 更新表单字段及条件显隐 | `--base-id` `--table-id` `--view-id` `--field-id` | 至少更新必填、说明或条件之一；可显式清除说明和条件 |
| `form field hide` | 切换字段隐藏 | `--base-id` `--table-id` `--view-id` `--field-id` `--hidden` | `--hidden true` 隐藏 / `--hidden false` 显示 |

## form questions 子命令

`form questions create/delete` 与 `field create/delete` 入参、行为完全一致，只是命令位置归属于 `form` 命令组，方便从表单视角操作题目。

| 命令 | 用途 | 必填参数 | 说明 |
|------|------|----------|------|
| `form questions create` | 添加题目 | `--base-id` `--table-id` + (`--fields` 或 `--name --type`) | 入参与 `field create` 完全一致 |
| `form questions delete` | 删除题目 | `--base-id` `--table-id` `--field-id` `--yes` | 入参与 `field delete` 完全一致；不可逆；批量需多次调用 |

## 原键提交与恢复

`--value` 使用以 fieldId 为键的 JSON 对象。富文本题目支持 `{"markdown":"…"}`，Markdown 仅支持无图内容。普通 `form submit` 的成功 JSON 回执保留顶层 `status="success"`、`success=true` 和 `data.rowId`。服务端返回 `data.acceptedVersion` 时可确认协同日志受理。旧 Provider 可能提供历史字段 `data.version`。

普通 `+form-submit` 完成独立读回后返回顶层 `status="success"`、`result.recordId` 等组合回执字段。仅当管理列表明确拒绝 Base 预览且同一表单的填写模型明确返回 `capabilities.fillOnly=true` 时，才可按填写资格继续。只收到与目标匹配的受理回执且无权读回时，保留 `status="success"` 和 `result.recordId`，`verification.status="unverified"`，只报告已受理，不声称内容已核对，不重提。预览返回顶层 `status="planned"` 和 `executed=false`。

`form submit` 和 `+form-submit` 可选传入 `--client-token`，取值为 16–128 位字母、数字、下划线或连字符。先用 `form field list --purpose fill` 读取填写模型。只有 `data.capabilities.keyedWrite=true` 且写入网关声明 `submit_form.clientToken` 时才发送。CLI 会自动处理带原键的传输格式，`--value` 仍传 JSON 对象。

CLI 会在发送前保存原表单和请求键。返回 `pending` 时，`data.state=accepted` 只证明协同日志已受理，`data.state=unknown` 表示暂无可信受理证据。保留回执中的 `writeIntent`。用原账号、网关、表单和请求键查询，避免重发。

服务端明确拒绝时返回 `failure` 和失败退出码。先根据错误码处理输入、权限或原键冲突。

```bash
dws aitable form submission-result --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID \
  --client-token ORIGINAL_KEY --write-intent ORIGINAL_INTENT_FILE --format json
```

已有恢复文件时传 `--write-intent`。该命令核对提交日志，查询本人提交列表仍用 `form submissions`。

## form share 子命令

| 命令 | 用途 | 必填参数 | 说明 |
|------|------|----------|------|
| `form share get` / `+form-share-get` | 获取分享配置 | `--base-id` `--table-id` `--view-id` | 只读，返回服务端当前状态、封面和提交限制 |
| `form submissions` | 查看本人提交记录 | `--base-id` `--table-id` `--view-id`，可选 `--collection-task-id` `--cursor` `--limit` | 查询结果为行 ID、提交时间和收集期，普通登录表单需允许查看。传回同一范围的 `nextCursor` 继续翻页，空页也可能有下一页 |
| `form share update` | 部分更新分享配置 | `--base-id` `--table-id` `--view-id` + 至少一个配置参数 | 成功返回真实 shareFormUuid/status/formCover/cpSynced；只有 cpSynced=true 才完成闭环；未传字段保持原值 |
| `form share url` | 获取可复制的标准分享链接 | `--base-id` `--table-id` `--view-id` | 读取 `shareFormUuid` 后返回 `shareUrl`/`copyableUrl`；未开启分享时失败 |

## 完整工作流示例

> **占位符约定**：
> - `BASE_ID` 来自 `dws aitable base list` / `base search` 返回的 `data.bases[].baseId`
> - `TABLE_ID` 来自 `dws aitable base get --base-id BASE_ID` 返回的 `data.tables[].tableId`
> - `VIEW_ID` 来自步骤 1 `form create` 返回的 `data.viewId`
> - `FIELD_ID` 来自步骤 2 `form questions create` 返回的 `data.results[].fieldId`

```bash
# 1) 创建表单 → 取返回的 data.viewId 作为 VIEW_ID
dws aitable form create --base-id BASE_ID --table-id TABLE_ID --name "员工信息收集" --format json

# 2) 添加题目 → 取返回的 data.results[].fieldId 作为 FIELD_ID
dws aitable form questions create --base-id BASE_ID --table-id TABLE_ID \
  --fields '[{"fieldName":"姓名","type":"text"},{"fieldName":"邮箱","type":"text"}]' --format json

# 3) 配置表单标题与描述
dws aitable form update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID \
  --title "员工信息收集" --description "请填写您的基本信息" --format json

# 4) 设置题目必填（FIELD_ID 来自步骤 2）
dws aitable form field update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID \
  --field-id FIELD_ID --required true --format json

# 5) 隐藏不需要的题目
dws aitable form field hide --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID \
  --field-id FIELD_ID --hidden true --format json

# 6) 开启分享；把已知表单标题同时传给分享配置，并检查返回的 shareFormUuid/status/formCover/cpSynced
dws aitable form share update --base-id BASE_ID --table-id TABLE_ID --view-id VIEW_ID \
  --enabled true --form-name "员工信息收集" --format json
```

## 返回结构补充

- `form list` 返回 `data.formViews[]`，每条含 `viewId/name` 及服务端可用的 `title/createdAt/shareFormUuid/shareFormUrl`。列表中的链接仅为候选地址，不证明当前仍可填写。发送前用 `form share url` 验证当前是否已开启、未受处罚，不能仅凭历史 UUID 判断可填写。
- `form get` 的 `data` 是客户端按 `viewId` 精确筛出的单个表单对象，不是 `formViews` 数组。Agent 直接读取 `data.viewId` / `data.name`；不存在的 `viewId` 会明确失败。
- `form field list` 和 `+form-field-list` 默认列出未隐藏字段的管理配置。加入 `--purpose fill` 按当前登录人的填写资格读取题目、`docVersion`、`ruleStatus` 和 `capabilities.keyedWrite`。`ruleStatus=unknown` 时保留规则未确认；`keyedWrite=false` 表示该模型暂未启用原请求键提交。

## MCP 交互注意事项

- 设置或清除单人次数，以及显式清除表单或题目说明前，CLI 会检查对应写入工具是否支持该参数。网关或 Provider 滚动发布期间，这些写入需等对应路由完成切换。

- 使用 `form share update` 或 `+form-share-update` 设置单用户频率及次数。例如 `--submit-times-user-limit 4 --submit-times-user-limit-count 2` 为每周 2 次。次数传 0 清除限制并将频率设为 0，此时省略频率或传 0。省略次数则保留。正数要求最终频率为 1–7 且填写人需要登录。
- `form share get` 与 `+form-share-get` 从 `data.submitTimesUserLimit` 读取单用户频率，从 `data.submitTimesUserLimitCount` 读取对应区间的次数，例如每周 2 次返回 `4` 和 `2`。次数缺失或为 `null` 表示未取得回读值。交付填写链接时以当前回执为准。
- `form field hide` 当前每次只接收一个 `fieldId`。多字段必须在同一 Base 写队列中逐个串行设置，全部完成后统一回读一次；不传数组，不并发写。
- 新建表单首次开启分享时，复用 `form create`/`form update` 中已知的标题，通过 `--form-name` 与 `--enabled true` 同时传入；不要为取标题额外调用 `form get`。已有分享仅调整其他配置时，不覆盖原名称。
- 时间限制可使用 `--form-start-time/--form-end-time` 的毫秒时间戳，也可使用带明确时区的 `--form-start-at/--form-end-at`（RFC3339）；传 `0` 清除对应一端，未传字段保持原值。
- `--load-last-submit true` 开启提交后查看/修改；`--submit-record-view-mode` 取 `0`（最近一次）或 `1`（全部历史），不会修改历史记录数据。
- 本地封面用 `--form-cover-file ./cover.png`，支持 PNG/JPEG/GIF、最大 10 MiB。CLI 上传图片，MCP 将资源转为公开封面，再同步分享配置与页面主题并回读；与 `--form-cover`、`--form-cover-resource-id` 互斥。上传后配置未确认时保留回执和 resourceId，先只读检查，不重复上传或原样重放。
- `--form-cover` 仅接受 HTTPS，主机名精确限于 `img.alicdn.com`、`static.dingtalk.com`、`down-cdn.dingtalk.com`、`alidocs.oss-cn-zhangjiakou.aliyuncs.com`、`alidocs2.oss-cn-zhangjiakou.aliyuncs.com`、`alidocs.oss-cn-hangzhou.aliyuncs.com`，不含子域名，仅默认端口或 443；其他图片先上传到当前 Base。不支持清除封面：省略保持原值，显式空串/全空白报错。URL 不得含空白、未编码的引号/括号、鉴权信息、查询参数（包括空 `?`）、片段（包括空 `#`）或 `/core/api/resources` 内部资源路径（含编码/点路径变体）；文件名中的引号/括号须百分号编码。URL 只做结构校验，不验证可访问性、图片内容或文件大小。
- `--form-cover-resource-id` 必须是当前 Base 已上传的非空图片资源 ID，不能含首尾空白；资源服务按当前操作者身份校验，转存 URL 同样受上述域名、端口和格式限制，拒绝或公开失败时不能继续写配置。资源公开无法随后续配置失败回滚；先回读配置，已有符合限制的目标公开 URL 时人工核验后使用 `--form-cover`，不重复公开或上传。内部鉴权 URL 不能代替资源 ID。
- `--auth-type-code`：`0` 企业内、`1` 需登录的钉钉用户、`2` 指定成员、`6` 免登录。指定成员用 `--auth-data USER_ID_1,USER_ID_2`，当前组织内 1-100 人，由 MCP 转换内部身份；回读为含 userId/corpId 的成员 JSON。非指定成员模式允许显式 `--auth-data ""` 清空残留授权；未传保持原值，空字符串回读表示已清空，`null` 不表示清空。
- 匿名 `--anonymous-submit` 不等于免登录。开启免登录时沿用页面规则，自动开启匿名、关闭提交后修改和单人次数限制；显式传入矛盾配置会失败。
- 简单填写通知用 `--reply-notice true`，接收人用 `--share-uid-list USER_ID_1,USER_ID_2`（历史参数名，实际接受当前组织 userId，最多 100 人，空字符串清除）。这与 `form share notify` 催填是两种不同操作。
- `form share notify --recipients USER_ID_1,USER_ID_2` 接受当前组织的 userId，1-100 人，由 MCP 转换并按实际成员去重；回执 `recipients` 为 userId。该命令会真实触达用户，需确认；超时或结果不明时不自动重发。
- `form share update` 的成功结果已经来自服务端回读并完成 CP 投影校验；必须检查 `shareFormUuid/status/formCover/cpSynced`，只有 `cpSynced=true` 才能确认闭环完成。部分失败或 `cpSynced=false` 不得描述为成功。
- `form share update` 的成功结果还与本次请求逐项比对：响应 `baseId/tableId/viewId` 必须与请求一致，已回读的权限、匿名、查看范围、通知、时间和封面等请求配置按类型及语义比对，不一致返回 `partial_failure`（退出码 7）。数字按整数值比较；通知接收人和指定成员按外部 userId 集合比较，`authData` 回读的成员 JSON 不能直接写回；负数总次数上限归零，正数上限允许服务端归一为不超过请求值的非负值。旧服务端缺少回读、身份不可用或 `formCoverResourceId` 无资源对应证明时，列入 `data.unverified` 且 `verified=false`，只能报告“已提交但未验证”。
- 历史成员无法转换时，`authData/shareUidList=null` 表示身份不可用，不能当作成员已清空。MCP 的安全提示保留在成功结果的 `data.warnings`；终态部分失败时保留在 `data.failed[0].error.details.warnings`。只保留提示的 `action/reason/priority`，不会自动执行建议或重放写入。
- DWS 不自行调用第二个 View 更新命令补偿 CP，也不拼装封面 URL。旧服务端发布窗口内 `formCover` 可能为空，应如实说明；稍后诊断当前配置时可用 `form share get`。
- “已开启分享”不等于“已允许匿名/免登录/组织外提交”；需按用户意图显式传入 `--anonymous-submit` 和 `--auth-type-code/--auth-data`。写超时时先查询真实状态，不原样重放 mutation。
