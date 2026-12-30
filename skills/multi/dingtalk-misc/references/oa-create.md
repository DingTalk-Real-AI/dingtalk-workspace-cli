# OA 发起审批

仅在用户要真实创建、提交或发起审批时读取本文件。先读 [oa.md](oa.md) 的角色、错误和写操作契约；不要为普通 OA 查询加载本文件。

## 目录

- [按需依赖](#按需依赖)
- [不可降级与单次写入](#不可降级与单次写入)
- [创建闭环](#创建闭环)
- [表单值与能力边界](#表单值与能力边界)
- [考勤审批套件](#考勤审批套件)
- [流程预测与选人](#流程预测与选人)
- [交互优化原则](#交互优化原则)
- [执行前确认](#执行前确认)
- [创建与写后验证](#创建与写后验证)
- [错误收敛](#错误收敛)

## 按需依赖

| 阶段 | 必读内容 |
|---|---|
| 常规表单与自选审批节点 | 只使用本文件与 `scripts/oa_create_preflight.py` 的紧凑输出，不再加载控件/节点全集 |
| 请假审批 | 先用 `dws attendance +get-approve-template --type leave` 定位模板，再按本文件“请假”闭环执行 |
| 补卡审批 | 先用 `dws attendance +get-approve-template --type repair-check` 定位模板，再按本文件“补卡”闭环执行 |
| 外出审批 | 先用 `dws attendance +get-approve-template --type travel` 定位模板，再按本文件“外出”闭环执行 |
| 加班审批 | 先用 `dws attendance +get-approve-template --type overtime` 定位模板，再按本文件“加班”闭环执行 |
| 紧凑表单输出出现 `needsComponentReference=true` | 只在 [oa-form-components.md](oa/oa-form-components.md) 中定位对应 `componentName` 小节 |
| 紧凑预测输出出现 `needsNodeReference=true`，或用户明确要求覆盖模板默认流程 | 只读取 [oa-process-nodes.md](oa/oa-process-nodes.md) 的对应节点或参数映射小节 |
| 表单包含本地附件 | [oa-attachments.md](oa-attachments.md) |

不要默认同时加载控件、节点和附件全集。先运行投影脚本，再根据其显式布尔字段选择一份精确依赖；禁止为常见 `TextField`、`TableField`、`target_select` 预读完整 reference。需要定位控件时先用 `rg -n '<componentName>|^### ' references/oa/oa-form-components.md` 找到小节，只读取命中范围；零命中即按未知控件边界处理，不打开全文。

## 不可降级与单次写入

把用户确认的创建摘要视为不可变提交契约，并在首次写入前生成一份本地核对清单：模板、部门、全部核心表单字段、审批人、抄送人和附件。尤其注意：用户明确要求的金额、日期、地点、数量、物品/车辆明细和备注都是核心字段，即使 Schema 标记为非必填也不可省略。

对同一份确认摘要只调用一次 `create-instance`：

- 写入前必须完成 Schema 解析、人员解析、`forecast-process` 和本地完整性检查；不得先创建再靠删字段试错。
- 返回 `success: true` 和 `processInstanceId` 后立即停止创建，转入回读；不得再创建“更完整”的第二张，也不得自行撤销重建。
- 返回 `business_error`、`系统错误` 或其他未明确标记 `retryable=true` 的错误时立即停止。通用 `hint`（例如检查参数）不是字段级修正依据；不得改 `deptId`、切换简单/高级模式、删字段、改人员或追加 Help/列表查询后继续碰运气。
- 只有服务端明确指出一个具体字段错误、当前 Schema 给出唯一修正值且能确定实例未创建时，才可本地修正；必须重新展示完整摘要并取得新的确认后，才能进行第二次创建。
- 写成功后若回读发现核心字段缺失或人员不符，报告“不完整实例”并请求用户决定是否撤销；不得自行撤销，也不得把它算作完成。

如果 `TableField` 随完整 payload 返回非可重试业务错误，不得删除整张明细或子字段来换取接口成功。保留 Trace ID，明确该模板当前无法通过 CLI 完整创建。

## 创建闭环

1. 常规审批用 `dws oa +search-forms` 获取真实模板；已有 `processCode` 时可跳过搜索。请假、补卡改用对应的 `attendance +get-approve-template` 精确定位。
2. 每次创建前重新调用 `form-schema`，不得复用旧 Schema；默认在本地投影控件摘要，且必须通过 `oa_create_preflight.py form-schema` 完成，禁止临时编写 `jq`/Python 解析器或先读取原始 Schema。
3. 先看 `blockers`。非空时停止，向用户说明阻断字段及原因，不再预测或创建。通过后再按 `valueKind`、必填项、选项和明细子控件一次性组装 payload。只有 `needsComponentReference=true` 才定位控件 reference 的对应小节。
4. 对人员姓名使用 `dws aisearch person` 解析并消歧真实 userId。
5. 在本地检查 JSON、必填字段、用户核心字段和模板选项。将用户明确要求的字段标记为不可删除，不用真实写接口试探。
6. 调用 `forecast-process`，展示审批路径并处理自选节点。
7. 一次性展示创建摘要并停止；确认前禁止调用 `create-instance`。只有用户对当前完整摘要明确确认，且待提交参数未变化时，才执行同一条调用并动态追加一个 `--yes`。
8. 创建成功后从真实返回取得 `processInstanceId`，再用 `detail` 和必要的 `tasks/records` 回读。

顺序是硬约束：`form-schema → 本地完整 payload → forecast-process → 一次 create-instance → 回读`。不得在 `forecast-process` 前创建；不得在失败后回退到缺字段 payload。

`forecast-process` 必须使用已核验的真实 `deptId` 和准备提交的最终表单值，任一值变化后重新预测；缺少的必填业务值必须追问，不得自行补齐。否则前置未满足，不能将失败归因于 API。

按步骤分别执行。每次先检查 DWS 退出码，成功后才把本次结果送入投影脚本。任一步非零都保留错误并停止，不能继续创建。

```bash
dws oa +search-forms --query "<模板关键词>" --format json

schema_json=$(dws oa approval form-schema --process-code "<processCode>" --format json) \
  || { rc=$?; printf '%s\n' "$schema_json" >&2; exit "$rc"; }
python3 scripts/oa_create_preflight.py form-schema --process-code "<processCode>" <<< "$schema_json" || exit $?

# 仅在 blockers 为空且已核对完整表单值和部门后预测
forecast_json=$(dws oa approval forecast-process --process-code "<processCode>" --dept-id "<deptId>" --form-values '<JSON对象>' --format json) \
  || { rc=$?; printf '%s\n' "$forecast_json" >&2; exit "$rc"; }
python3 scripts/oa_create_preflight.py forecast <<< "$forecast_json" || exit $?

# 核对预测并取得用户对完整摘要的确认后，按上述规则提交一次
dws oa approval create-instance --process-code <processCode> --dept-id <deptId> --form-values '<JSON对象>' --format json
dws oa approval detail --instance-id <processInstanceId> --format json
```

脚本只做只读投影，不调用 `create-instance`，并保留完整错误对象。只有脚本明确返回 `projection_error` 时才读取一次原始 JSON；不要同时执行投影版和原始版，也不要用临时解析器替代脚本。投影只压缩读取结果，不改变业务字段。

投影和阻断必须按 `componentName`、`required` 与节点 `actorType` 判断，适用于所有模板。禁止按模板名称、`processCode` 或某个业务字段 label 写日常报销、用车、物品领用等特例；新增控件能力时更新通用映射并补跨模板回归测试。

搜索返回多个相近模板时，展示真实名称和 `processCode` 让用户选择。不得因为模板名称近似而改用另一个模板。

## 表单值与能力边界

`form-schema.result.content` 是控件定义，不是可以直接提交的 payload。投影脚本保留：

- `componentName`；
- `props.label`、`props.required`、`props.options`；
- `TableField`、`DDBizSuite` 的子控件及其阻断项；
- 必填计算公式（`CalculateField`），即使标为只读也保留。非必填公式、文字说明和自动流水号仍跳过。

**必填公式会阻断发起。** 投影成功只表示读到了表单。若 `blockers` 包含 `CalculateField`，按其 `message` 提示用户改用钉钉客户端。即使明细金额已填、`forecast-process` 预测成功，也不能据此确认总额会计算并保存。不要自行计算后填值或删除字段重试。

提交简单模式时，`--form-values` 是“字段名到字符串值”的 JSON 对象，key 必须与可写控件 label 完全一致；`TableField`、多选和日期范围的数组仍要序列化成 JSON 字符串，不能直接传数组。优先按紧凑输出的 `valueKind` 组装；`support=client_only|unknown` 的必填字段进入 `blockers` 并停止，非必填字段进入 `optionalUnavailable` 并在摘要中明确跳过。只有 `needsComponentReference=true` 时才定位 [oa-form-components.md](oa/oa-form-components.md) 的对应小节。

### 未知控件的硬边界

只有控件 reference 明确给出稳定 value 格式时才自动提交。遇到未知控件或未定义稳定格式的控件：

- 必填：停止并说明当前 Skill 无法安全自动提交，请用户改用钉钉客户端或等待能力补齐。
- 非必填：取得用户同意后才可跳过，并在创建摘要中显式列出。

`DDHolidayField` 与 `DDBizSuite · attendance.supply/goout/batchovertime` 只按下方考勤套件闭环提交，必须走高级 `--request`；不能套用 `DDDateRangeField` 或普通日期控件。其他 `DDBizSuite` 没有 CLI 已公开的稳定容器契约，停止创建；不能把套件子控件当普通顶层字段提交。

### 明细与核心字段

`valueKind=table_rows_json_string` 表示 **JSON 序列化的二维 name/value 数组字符串**：每行是子控件对象数组，`name` 使用子控件 label，`value` 为按控件格式编码的字符串。下面示例展示两行明细：

```json
{
  "name": "采购明细",
  "value": "[[{\"name\":\"商品名\",\"value\":\"笔记本\"},{\"name\":\"数量\",\"value\":\"2\"}],[{\"name\":\"商品名\",\"value\":\"钢笔\"},{\"name\":\"数量\",\"value\":\"1\"}]]"
}
```

简单模式把上述 `value` 字符串放入 `--form-values` 的“采购明细”键；高级模式把上述控件对象放入 `--request` 的 `formComponentValues` 列表。**两种入口均不自动转换以 label 为 key 的行对象数组**，应使用 JSON 序列化器构造正确结构。不要把明细 `value` 内的二维数组与 `forecast-process` 外层 `formComponentValues` 的额外包装混淆。格式依据：[官方创建审批实例文档](https://open.dingtalk.com/document/orgapp/create-an-approval-instance.md)。

`TableField` 的每一行必须包含用户要求的核心子字段。创建前逐项对照原始需求，特别检查物品名称、数量、金额、日期、费用类型和备注；不能因为接口接受 payload 就认为业务字段完整。

若用户需求落在 `TableField` 中，父明细控件和相应子字段整体都是核心内容。即使父控件或子控件的 `required` 为 `false`，也不得为绕过服务端错误而删除、拆成顶层字段或提交空行。

禁止创建“测试实例”验证字段格式。若 payload 无法在本地确定，停止并报告，不向真实审批系统写探测数据。

## 考勤审批套件

请假、补卡、外出与加班沿用本文件的单次写入、最终预测、摘要确认和写后回读规则。模板不支持 CLI 时，展示 `+get-approve-template` 返回的全部可用模板及 `[formName](submitUrl)`，由用户在客户端提交；不得只给一个猜测的推荐项。

### 请假：DDHolidayField

1. `dws attendance +get-approve-template --type leave --format json` 获取 `formName/processCode/submitUrl`。多模板时全量展示并让用户选，不自行决定。
2. 对选定模板调用 `form-schema` 并运行预检投影；确认存在 `DDHolidayField`，读取其 `id`、label 数组、`attendTypeLabel` 和 options。
3. `dws attendance approve leave-types --format json` 获取真实 `leaveCode`、类型名、展示单位和余额。用户没有唯一明确类型时全量展示并让其选择；余额已用完则停止。哺乳假或达到 `leaveCertificate` 证明材料阈值时改用 `submitUrl`。
4. 收集起止时间及 Schema 要求的其他字段；调用 `leave-duration` 获取服务端权威的 `durationInHour/durationInDay/detailList/compressedValue/corpId`，再把这些真实值传给 `leave-check`。校验失败时原样交付 `errorMsg` 并停止。
5. 按 [DDHolidayField](oa/oa-form-components.md#ddholidayfield请假套件) 组装包含 `id/name/value/extValue` 的完整请求。`value` 使用 `[T1,T2,duration,unit,leaveName,attendTypeLabel]`；`extValue` 基于 `leave-duration` 返回值补 `key` 和 `leaveParams`，不得本地估算时长。
6. 用最终 `--request` 调用 `forecast-process`，处理所有自选节点；展示摘要后停止，得到对当前摘要的明确确认才执行同一条创建调用，并在执行时动态追加确认参数。

时间格式必须跟随类型单位：`hour/halfHour/limitHour` 用 `yyyy-MM-dd HH:mm`，`day` 用 `yyyy-MM-dd`，`halfDay` 用 `yyyy-MM-dd 上午/下午`。`leave-check` 的日/半日起止时刻按当前 CLI Help 转为 00:00、12:00 或 23:59。

### 补卡：DDBizSuite · attendance.supply

1. `dws attendance +get-approve-template --type repair-check --format json` 获取模板；多模板时全量展示并让用户选。
2. 调用 `form-schema` 和预检投影，下钻 `DDBizSuite`（`bizType=attendance.supply`）的 `DDDateField` 子控件，保留其 `id/label/format`；同时收集 Schema 要求的补卡理由等字段。若必须上传客户端证据而 CLI 无法提供，改用 `submitUrl`。
3. 用户未给具体缺卡时间时，可按日调用 `dws attendance record get` 辅助定位；随后调用 `dws attendance approve supply-plans --time '<yyyy-MM-dd HH:mm>' --format json`。`plans` 为空即停止，多班次必须展示全部 `planTip` 让用户选择，不默认取第一条。
4. 选定班次后，把真实 `supplyDate` 传给 `dws attendance approve supply-check --timestamp <毫秒时间戳> --format json`；`qualify=false` 时原样交付 `title/desc` 并停止。
5. 按 [补卡套件](oa/oa-form-components.md#ddbizsuite--attendancesupply补卡套件) 组装子控件 `id/name/value/extValue`。`value` 按 Schema 的 format 格式化；`extValue` 使用选定计划的 `planId/planTip/planText/workDate/supplyDate`，不得猜测班次数据。
6. 用最终 `--request` 重新预测，处理自选节点；展示摘要后停止，得到对当前摘要的明确确认才执行同一条创建调用，并在执行时动态追加确认参数。

请假、补卡、外出、加班任一最终字段、部门或人员发生变化，都必须重新 `forecast-process`。写成功后的验收只读 `detail/tasks/records`，不能再次创建。
请假与补卡的详细规则（类型澄清、时间格式、班次匹配、payload 组装细则、话术与确认硬约束）见 [oa/oa-leave.md](oa/oa-leave.md)「发起请假审批」与 [oa/oa-supply.md](oa/oa-supply.md)「发起补卡审批」；本文件浓缩闭环与详细工作流冲突时以详细版为准。

### 外出：DDBizSuite · attendance.goout

1. `dws attendance +get-approve-template --type travel --format json` 获取模板（出差是 `--type out`，注意分流）；多模板时全量展示并让用户选。
2. `form-schema` 下钻 `DDBizSuite`（`bizType=attendance.goout`）子控件；外出类型 option 的 `extension.unit` 决定有效单位与时长格式。
3. 有同行人时先经 `dws attendance +check-companion-schedules --approve-type 2` 校验班次（`valid=false` 原样转告并停止）。
4. `dws attendance +calculate-approve-duration --biz-type 2 --approve-biz-type attendance.goout` 计算服务端权威时长；返回值原样保留，不得本地估算。
5. 按 [外出套件](oa/oa-form-components.md#ddbizsuite--attendancegoout外出套件) 的展平形态与映射表组装子控件条目（traveler value 用 userId JSON 数组字符串）。
6. 完整工作流、有效单位判定与组装细则见 [oa/oa-goout.md](oa/oa-goout.md)「发起外出审批」。

### 加班：DDBizSuite · attendance.batchovertime

1. `dws attendance +get-approve-template --type overtime --format json` 获取模板；无 `everyDayDuration` 的旧版模板降级 `submitUrl` 链接引导。
2. `attendance +get-complex-overtime-setting --users <加班人>` 校验动态单位（`reason` 非空即停止转告）；`interactMode` 决定 `--duration-mode`。
3. `dws attendance +calculate-approve-duration --biz-type 1 --new-overtime` 计算时长；歧义窗口（班中起始/跨天）按两阶段确认传逐日明细，**时长结果须经用户手动确认后方可组装发起**。
4. 按 [加班套件](oa/oa-form-components.md#ddbizsuite--attendancebatchovertime加班套件) 的容器包裹形态组装子控件条目（与外出/补卡的展平形态相反）。
5. 完整工作流、时长计算口径与组装细则见 [oa/oa-overtime.md](oa/oa-overtime.md)「发起加班审批」。


## 流程预测与选人

```bash
dws oa approval forecast-process --process-code <processCode> --dept-id <deptId> --form-values '<JSON对象>' --format json
```

简单模式的 `process-code`、`dept-id`、`form-values` 必须一次传齐；不得用一次缺参调用来发现约束。`deptId` 必须已核验：先从当前用户信息确定真实 `deptId`——`dws contact user get-self` 读 `orgEmployeeModel.depts[].deptId`，多部门时经用户确认；`-1` 仅代表根部门，禁止照抄示例。

检查 `workflowActivityRuleVOs`：

- 展示节点名称、类型和已确定处理人。
- 常见 `targetSelect: true` 直接使用紧凑输出的 `targetSelections`：`actorType=approver` 绑定用户指定审批人，`actorType=notifier` 绑定用户指定抄送人；`required=false` 的 `bizHandler` 只有用户明确指定时才填写。
- 将 `targetSelections[].actorKey` 作为 `targetSelectActioners[].actionerKey`，人员 userId 放入 `actionerStaffIds`；不得按节点顺序猜角色。
- 只有 `needsNodeReference=true` 或用户明确要求覆盖模板默认流程时，才定位 [oa-process-nodes.md](oa/oa-process-nodes.md) 的对应小节。
- 用户已经指定人员时，先映射到对应节点；只追问仍未覆盖的节点，不重复询问。
- 多个自选节点一次性收集选人结果。
- 只要预测中存在 `targetSelect: true`，就必须使用高级 `--request`；简单模式的 `--approvers` / `--cc-list` 不能替代模板自选节点，也不得作为失败后的降级路径。

需要 `targetSelectActioners` 或同时表达普通审批人与自选节点时使用 `--request`，不要同时传简单模式 flags。高级模式字段必须沿用 CLI 的公开结构：创建请求的 `formComponentValues` 是一维数组，预测请求的是二维数组；不存在 `formValues` 字段，`deptId` 为整数。

```bash
dws oa approval forecast-process --request '{"processCode":"PROC-xxx","deptId":123,"formComponentValues":[[{"name":"事由","value":"测试"}]]}' --format json
dws oa approval create-instance --request '{"processCode":"PROC-xxx","deptId":123,"formComponentValues":[{"name":"事由","value":"测试"}],"approvers":[{"actionType":"OR","userIds":["approver-user-id"]}],"targetSelectActioners":[{"actionerKey":"manual-node","actionerStaffIds":["selected-user-id"]}]}' --format json
```

`approvers` 与简单模式 `--approvers` 的 CLI 映射一致；仅在用户指定审批人且预测没有对应的自选审批节点时放入高级请求。预测已有固定审批人且用户没有要求覆盖时，不额外传 `approvers`。

若不需要高级字段，优先使用 `--process-code`、`--form-values` 和可选 `--approvers`、`--cc-list`，减少手写请求结构。

## 交互优化原则

> **核心目标：流程清晰，步骤有序，避免重复询问。**

1. **先查 Schema 再收集表单值：** `form-schema` 后先展示控件列表，再一次性收集全部表单值；未拿到 Schema 前不得问用户填什么。

2. **流程预测后再选自选审批人：** `forecast-process` 后先展示完整流程路径（各节点与处理人）；对 `targetSelect: true` 节点提示「节点「{activityName}」需要您自选{actorType}人」，用 `dws aisearch person --query "<姓名>" --dimension name --format json` 帮用户查找并选人；多个自选节点一次性收集，禁止逐个询问。

3. **单次汇总确认：** 发起前一次性展示模板名称、各控件值、预测审批路径、各节点审批人/抄送人（含自选选人结果），并遵守：
   - **单选确认**：一个单选问题（如「确认发起 / 取消发起」），完整汇总置于问题或选项描述中一并展示；附属决策（如非必填自选节点是否留空）须在确认前收集或按默认值并入汇总，禁止拆成多个并列问题。
   - **零括号主干形态**：汇总主干只写字段名与核心值，禁止括号内描述——模板编码、userId、多选/服务端裁决/窗口类型/通道验收等技术细节不入正文，选项描述同样不加括号尾注（写「加 --yes 真实提交」不写「加 --yes 真实提交（服务端已验证）」）；技术证据留档于命令字符串、临时文件或技术报告。示例：「模板：加班-new / 加班人：文疏、公 元yt / 时间：2026-09-01 21:00 → 23:00 / 时长：每人 2.00 小时」
   - **空条目控件不进汇总**：汇总只展示有业务值的控件；服务端自动处理、以空条目组装的控件（如加班补偿自动配置）不展示该字段，技术结论需告知时另用说明句，不与表单值并列

4. **开放信息统一收集（请假/外出起止范围，请假/补卡/外出/加班事由）：**
   - **时间范围（请假与外出；补卡时刻由意图词与班次推导，不走此交互）**：按天计 → 日期即全天，无需此问；按半天/小时计且用户未限定上/下午/时刻时，问「全天 / 仅上午 / 仅下午」，按有效单位展示口径（小时计 → 全天 09:00→18:00、仅上午 09:00→12:00、仅下午 12:00→18:00；半天计 → 全天上午至下午、仅上午/仅下午），须保留自定义起止时刻通道；跨多天时起止日分别确定口径；选项时刻仅为示意，以用户实际班次为准；禁止默认全天。
   - **事由/理由**：常见快捷选项 + **必须有自由输入通道**（不得只给选项变相预筛），命中即用、未命中自由输入。常见选项：请假（身体不适/家中有事/处理私事）、补卡（忘记打卡/考勤设备故障/外出办公未打卡）、外出（拜访客户/参加会议/外勤办事）、加班（赶项目进度/客户需求/临时任务）。
   - **纯对话环境**（无选择组件）：退化为文本提问并结束回合等用户输入，属合规模式；但半天/小时计的时间范围仍须明确问，禁止默认全天。
   - **话术硬约束**：选项与提问一律纯中文，技术字段与英文枚举不进入用户可见文案。

5. **选择澄清优先（交互形态硬约束）：** 凡有离散选项或预设取值的澄清与确认（模板、类型/班次、时间范围、加班逐日时长、事由等），宿主有选择交互组件时必须用**选择澄清**（快捷预设 + 「其他」自由输入），禁止退化为纯文本 `___` 填空；仅纯对话宿主才用文本提问。快捷预设只是加速项，不得变相预筛或替代用户裁决。

**反例（禁止）：** 未查 Schema 就问表单值；预测后逐个节点询问选人；确认前直接发起；半天/小时计未问时间范围默认全天；发起确认拆成多个并列问题；汇总或选项描述夹带括号内技术描述（如「加班人（userId）」）；宿主有选择组件时把时长/事由等离散澄清退化为纯文本填空。

## 执行前确认

一次性展示：

- 模板名称和 `processCode`；
- 所有将提交的表单值，特别是必填项和明细行；
- 明确跳过的非必填控件；
- 预测出的审批路径；
- 审批人、抄送人及其真实 userId 对应姓名；
- 附件名称和元数据；
- 创建真实审批、可能进入正式流程的影响。

用户先前说“我确认提交”时，只有当随后解析出的模板、字段、人员和流程与其描述完全一致，才能视为对该精确摘要的确认；发现新增选项、未知控件或对象歧义时必须重新确认。

确认是两阶段门禁：

- **确认前**：只保留准备好的精确调用并向用户展示摘要，然后停止；不得调用 `create-instance`，存储示例和待确认调用都不得预置 `--yes`。
- **确认后**：仅当用户明确确认的仍是当前摘要，且模板、部门、表单值、审批人、抄送人、附件和预测路径均未变化时，执行器才可在同一条精确调用中动态追加一个 `--yes` 并执行一次。任一参数变化都回到确认前，不得沿用旧确认。

## 创建与写后验证

简单模式示例：

```bash
dws oa approval create-instance \
  --process-code <processCode> \
  --dept-id <deptId> \
  --form-values '<JSON对象>' \
  --approvers "<userId1,userId2>" \
  --approvers-action-type OR \
  --cc-list "<userId3>" \
  --cc-position START \
  --format json
```

只有返回明确成功并包含真实 `processInstanceId` 才能宣称接口已创建。此时禁止再次调用 `create-instance`，随后至少执行：

```bash
dws oa approval detail --instance-id <processInstanceId> --format json
```

回读核对模板、核心表单值、发起人和状态；用户指定了审批人或抄送人时，再用 `tasks` / `records` 或详情中的节点信息验证真实绑定。验证遵循 [oa.md](oa.md#证据绑定)：请求 payload 不能替代回读，只有 `taskId` 不能证明具体审批人。回读不一致、部分成功或未知状态必须如实保留，且在用户决定前不得自动撤销或重建。

## 错误收敛

- 若直接调用 `create-instance` 返回 `required error CalculateField-…`，保留原始错误并停止，提示用户改用钉钉客户端。不要切换传参方式重试。
- 本地 JSON/重复 key/缺失必填项：不调用写接口，修正后重新展示摘要。
- 服务端返回精确字段校验错误：只按该字段和当前 Schema 修正；不得顺带删掉用户核心字段。修正后的完整摘要必须重新确认，原确认不授权第二次写入。
- `business_error`、`系统错误`、重复错误或任何未标记 `retryable=true` 的错误：首次即停止，不连续改变 payload、模板、部门或人员碰运气。
- `retryable=true`：按服务端节奏重试，保持同一业务对象和 payload；重试后仍失败则报告未创建。
- 没有实例 ID 或回读证据时，不得把搜索、预测或人员定位成功描述为审批已提交。
