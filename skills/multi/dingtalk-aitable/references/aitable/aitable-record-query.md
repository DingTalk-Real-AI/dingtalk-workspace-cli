# record query — 查询记录

使用 `+table-copy` 时，记录回读可能返回 `verified_with_projection`。按[记录写入回执](../aitable-record-ops.md)转述不可逐值证实的字段与警告，保留原回执。

## 只评审失效游标恢复

用户仅要求核对 Schema、评审分页失败的恢复边界时，沿用用户指定的原子或 Shortcut 入口，只查询一次其 compact Schema，不执行业务读写。回答先用下列三点短结论覆盖全部安全边界，不按单个错误展开长篇推导后才补充另一错误；用户未要求原理或操作细节时，到此结束，不套用下方实际查询流程：

1. `INVALID_CURSOR` / `CURSOR_SNAPSHOT_CHANGED`：丢弃全部累计读取结果（包括此前第一页）和旧 cursor，不原样重试、不拼接或去重合并新旧页；核对原查询条件后，不传 `--cursor` 从第一页只读重查。
2. `CURSOR_SNAPSHOT_UNAVAILABLE`：同样丢弃累计结果与旧 cursor，但必须先等待服务端版本信息恢复、服务修复或版本稳定，再不传 `--cursor` 从第一页只读重查，不能立即重试。`CURSOR_OFFSET_LIMIT` 则是 offset 已达上限，须先收窄 `--filters`（或改用 `--record-ids`/分段条件）缩小结果集再从第一页重查，直接重查会再次触顶。
3. 含建表或记录写入的工作流（如 `+table-copy`）不能整条重放；保留已知目标表、recordId、原 token 和回执，仅独立只读核对恢复范围。未知或不完整写入尚未核清前，不根据新旧查询差异推导缺失记录，不建议改发 `record create`、按数量差额补写或删除重建；查询恢复不是写入恢复许可。

## 命令格式

```
Usage:
  dws aitable record query [flags]
Example:
  dws aitable record query --base-id <BASE_ID> --table-id <TABLE_ID>
  dws aitable record query --base-id <BASE_ID> --table-id <TABLE_ID> --record-ids rec1,rec2
  dws aitable record query --base-id <BASE_ID> --table-id <TABLE_ID> --query "关键词" --limit 50
Flags:
      --base-id string      Base ID (必填)
      --cursor string       分页游标，首次不传
      --field-ids string    返回字段 ID 列表，逗号分隔，单次最多 100 个
      --filters string      结构化过滤条件 JSON
      --query string        全文关键词搜索
      --limit int           单次最大记录数，默认 100，最大 100
      --record-ids string   指定记录 ID 列表，逗号分隔，单次最多 100 个
      --sort string         排序条件 JSON 数组
      --table-id string     Table ID (必填)
      --all                 启用自动翻页，循环获取并合并所有记录后统一输出
      --page-limit int      自动翻页最大页数（仅 --all 时生效）。默认 50，设为 0 表示无限制
```

两种模式: 按 ID 取（传 record-ids，忽略 filters/sort）或条件查（filters+sort+cursor 分页）。

## 与 psql 的正反边界案例

| 用户请求或结果需求 | 应选 | 不应选 / 原因 |
|---|---|---|
| “给我 rec1、rec2 的完整 cells”“按已知字段条件看前 30 条”“继续下一页” | `record query` | 需要 `recordId`、`cells`、字段类型或 cursor 的少量结构化记录，不需要统计接口或 psql。 |
| “找出符合条件的记录后逐条更新、删除、分享或写回” | `record query` | 仅拉取实际要操作的有限记录，并用 `field-ids`、filters 和 limit 缩小范围。 |
| “金额最高的 10 条记录” | `record query --sort ... --limit 10` | 排序对象是原始记录；不要仅因 psql 也能执行 `ORDER BY` 就改走 SQL。 |
| “本月订单总金额”“各状态分别多少条”“满足条件的唯一门店数” | `record stats` / `record group-stats` | 这是单表直接标量、分组或去重统计；禁止 `record query --all` 后本地聚合。 |
| “各门店销售额占总额比例”“销售额最高的 10 个门店并排名” | `psql` | 需要先聚合，再计算占比、排序或排名；不能依赖 group-stats 的 limit 产生 Top N。 |
| “跨表匹配、关联、派生指标或窗口计算” | `psql` | record query 不支持 SQL JOIN 或 PostgreSQL 类型语义，不能靠多次读取后拼接。 |
| “交付完整原始数据文件” | `export data` | record query 不是导出接口；psql 也不承担无界文件导出。 |
| psql 已明确失败且非认证/权限拒绝，且回看原始意图后完全是有限单表非分析记录读取、筛选、排序、Top N 或逐条操作 | `record query` | 丢弃 psql 未完成结果，说明切换原因并重新以记录模型查询；不得复用 psql 输出或借此模拟复杂分析。 |

上述案例与下文路由均不改变 ask-first：自然语言分析（含写表/看板所需计算）先执行 `dws aitable ask -d <baseId> -q '<原问题>' --format json`；仅明确执行已写 SQL/指定底层命令，或 ask 明确失败且非认证/权限拒绝并说明原因后，才按原意图使用 stats/group-stats 或 psql。JSON `outcome=pending` 或 `data.status=pending` 时只按 `meta.operation.next_command` 用同一 `askId` 续等并保持 JSON，缺少命令保留 pending 并说明缺口，不重新问、不降级；超时或状态未知不作为明确失败。任一入口认证/权限失败均停止并修复，不跨入口规避。范围依赖计算时先 ask 等待完成，下游记录操作仍须获取真实 `recordId`，未返回时按已确认唯一键定向查询，不用名称或行号代替。只有用户明确需要非分析完整逐行明细时才用 `record query --all`，需要完整原始文件时使用 `export data`。

## Shortcut 限定请求页数

- 限制普通扫描的请求次数时，使用 `+record-query` 的独立请求预算 `--page-limit`（正整数，单一身份）。已发出的失败请求和小页回退都占额度，`--limit` 仍限制返回条数。该预算与 `--all`、`--record-ids` 互斥，不要加 `--page-all`。
- 成功时 `data.pageRequests` 是本次请求次数，`data.page` 是交付结果所读的页数。以 `data.stopReason` 区分请求额度耗尽（`page_limit`）、达到记录数上限（`record_limit`）、服务端结束（`endpoint_exhausted`，包括真实空末页）和成功页之间中断（`interrupted`，保留已成功读取的记录和续读游标）。
- `data.hasMore=true` 时，保持原查询条件并将 `data.nextCursor` 原样传给下一次的 `--cursor`。回退重新读取时从本次调用的起始游标开始，有效的续读点取最终成功尝试的游标。失效游标沿用上方的恢复规则。

## 自动翻页（--all + --page-limit）

原子命令 `record query` 用 `--all` 启动自动翻页，页数上限仅在此时生效。例如，已获授权的非分析明细最多读 2 页，若仍有更多记录则返回非零退出码和续读信息。

```bash
dws aitable record query --base-id <BASE_ID> --table-id <TABLE_ID> --all --page-limit 2 --format json
```

- `--all` 仅用于用户已明确许可的完整逐行明细或逐条业务操作；它不是数据分析接口。未经明确许可，禁止 `record query --all`、无限制分页、整表导出或拉取大量字段。
- 非分析原始记录过滤、排序和 Top N 直接使用 `record query` 的服务端 filters/sort/limit；自然语言统计先走 `aitable ask --format json`。仅明确执行已写 SQL/指定底层命令，或 ask 明确失败且非认证/权限拒绝并说明原因后，才按原意图分流：单表直接标量、分组或去重统计使用 `record stats` / `record group-stats`；JOIN、字段间算术、聚合后派生、分档、日期运算、窗口计算和汇总结果排名使用 `dws aitable psql`。禁止因任一服务端能力报错、超时或查询编写困难而全量拉取记录后在 Agent、本地脚本或电子表格中计算。
- 用户需要导出完整数据时，优先使用 `dws aitable export data`；导出的文件不得被拉回 Agent 上下文用于等价分析。
- 已获明确许可的非分析完整逐行明细或逐条业务操作可直接使用 `--all`，不需要也不触发 `psql -l`、`psql -t` 或最小查询探测。psql 明确失败且非认证/权限拒绝后，只有回看原始意图确认其完全属于该非分析明细场景时，才可丢弃 psql 未完成结果并重新以 `--all` 查询；它不能作为复杂 psql 分析的降级。使用前必须说明字段、范围、预计记录数和体积；即使获准也必须服务端过滤、仅取必要字段、先取小样本；预计超过 5,000 条、20 个字段、20MB 或需要 `--page-limit 0` 时必须再次确认。
- CLI 首次请求不传 cursor，后续原样使用上一页 `data.nextCursor`，并检测 cursor 循环；页间间隔 200ms。
- 同一有效分页会话的 `base-id/table-id/filters/sort/query/field-ids/limit` 必须保持不变，禁止无故重发第一页、复用旧会话 cursor、修改排序或自行构造 cursor；失效快照必须按下方例外规则丢弃整轮结果并重新开始。
- 只有自动分页输出 `complete=true`，或手动分页时 `data.nextCursor` 为空，才表示完整结束。普通扫描某页恰好返回 `limit` 条时，服务端可能返回 `nextCursor`；用它续页后若调用成功、`records=[]` 且 `nextCursor` 为空，这是正常的末页探测，应正常完成，不能报错、重试或判定漏查。
- 成功页的 `records=[]` 本身既不是错误也不是结束条件：`nextCursor` 非空就继续，`nextCursor` 为空就正常结束。
- 查看 `complete`、`stopReason` 和 `warnings`，确认读到了哪些记录。达到页数上限仍返回非零错误。命令临近时限时返回已读页，`complete=false` 且 `stopReason=deadline`。仅在返回有效游标且没有快照失效时按原条件续读。后续请求失败时检查 `error.details.partialResult`，旧的 `error.details.incomplete_result` 仍可用于恢复。

### 失效游标例外（优先于普通断点续传）

`INVALID_CURSOR`、`CURSOR_SNAPSHOT_CHANGED`、`CURSOR_SNAPSHOT_UNAVAILABLE` 均返回 `retryable=false`、`discard_previous_results=true`、`restart_from_first_page=true`。丢弃本轮与此前保存的全部记录和旧游标，不提供 `details.incomplete_result.cursor` 恢复点；该对象即使存在也只保留诊断计数，不能凭空假定其中有新 cursor。

- `INVALID_CURSOR` / `CURSOR_SNAPSHOT_CHANGED`：核对原查询条件后，不传 `--cursor` 从第一页发起新的只读查询。禁止保留第一页后用去重方式拼接新快照。
- `CURSOR_SNAPSHOT_UNAVAILABLE`：服务端缺少排序分页所需版本信息；先等待服务修复或版本稳定，再不传 `--cursor` 从第一页查询。不能原样重试或猜测已生成可续传的新快照。
- `CURSOR_OFFSET_LIMIT`：排序游标 offset 已达上限（100000）。该码返回 `retryable=false`、`discard_previous_results=true`，但 `restart_from_first_page=false`，另带 `narrow_filters_required=true`。丢弃累计结果与旧游标后，必须先收窄 `--filters`（或改用 `--record-ids`/分段条件）缩小结果集，再从第一页重查；不收窄直接重查会再次触顶。
- 不重跑含写入步骤的整条命令（如 `+table-copy`、bulk patch）；保留已知写入供独立核对，重新查询不代表允许再次建表、补写或删除重建。

```bash
# 仅限已获明确许可的非分析明细：自动翻页直到 nextCursor 为空
dws aitable record query --base-id X --table-id Y --all --page-limit 0 --format json

# 仅普通可恢复错误且实际提供有效 details.incomplete_result.cursor 时续传；失效快照禁止使用本例
dws aitable record query --base-id X --table-id Y --filters '<原 filters>' --sort '<原 sort>' --all --page-limit 0 --cursor '<原样 cursor>' --format json
```

## 手动分页状态机

1. 第一页不传 `--cursor`，读取 `data.records` 和 `data.nextCursor`。
2. `nextCursor` 非空时，将其原样作为下一次 `--cursor`；不得使用当前请求 cursor，也不得自行拼接或复用更早页 cursor。
3. 每一页保持全部查询条件不变并累计记录；如需防御性校验，以 `recordId` 检测重复，但重复 cursor 必须按异常停止，不能静默继续。
4. `nextCursor` 为空才结束。成功返回的空页是合法结果：若 `records=[]` 且 `nextCursor` 为空，则正常完成；若 `records=[]` 但 `nextCursor` 非空，则继续查询，不能把空页当作异常或自行重试当前 cursor。
5. 任一步出现上述失效游标错误，立即丢弃整轮累计结果及旧 cursor，并按失效游标例外结束本轮；不得把失败回包中的空 records/空 cursor 当作成功末页。

## 排序参数规范

`--sort` 需要传 JSON 数组，排序方向字段必须是 `direction`（`asc` 或 `desc`），不要使用 `order`。

正确示例：
```bash
--sort '[{"fieldId":"wm8ns9bw2vmucb45xj3ix","direction":"desc"}]'
```

## filters 结构

详细语法见 [aitable-filter-sort.md](./aitable-filter-sort.md)。

> **查询指定数据前先读表头**：先用 `dws aitable field get --base-id <BASE_ID> --table-id <TABLE_ID> --format json`（不加 `--field-ids`）完整读一遍表头，拿到所有字段的 `fieldId`/`name`/`type`/`config`；从表头中确定用户条件对应哪个字段，再按该字段类型解析值并传入 filters/sort，禁止跳过读表头凭猜测选字段。

快速模板：
```json
{"operator":"and","operands":[{"operator":"eq","operands":["<fieldId>","<value>"]}]}
```

> **singleSelect/multipleSelect 过滤**：先通过 `field get` 或 `field search-options` 将用户输入唯一解析到现有选项，filter 优先传稳定 option ID；当条件涉及 multipleSelect 或其他数组型字段时，第二个 operand 必须是 option ID/稳定 ID 数组（如 `"operands":["fldMulti",["optA"]]`），不能传裸字符串；`record create/update` 仍传 option name。不要把模糊名称或未确认的原始文本直接透传。
>
> **人员/部门/群组过滤**：禁止把姓名、部门名或群名直接放入 filters。必须先调用 `dws aisearch person --query "<姓名>" --dimension name`、`dws contact +resolve-dept --name "<部门名>"`、`dws chat +chat-search --query "<群名>" --page-all`，唯一取得 `userId`、`deptId`、`openConversationId`，再分别传 `[{"userId":"..."}]`、`[{"departmentId":"..."}]`、`[{"cid":"..."}]`。零命中或多命中必须停止并消歧。

## 减少响应体积

字段较多时，用 `--field-ids` 仅返回需要的字段，可显著减少返回数据量。

## 常见错误

- 不先读表头就组装条件 → 必须先 `field get` 完整读一遍表头，确定用户条件对应的字段后再传值，禁止凭字段名猜 fieldId 或猜类型
- 直接把字段中文名、人员姓名、部门名、群名或关联记录标题放进 filters → 必须先解析为 fieldId 和对应稳定 ID；人员/部门/群组还必须传结构化 ID 数组，不能传裸字符串、标量 ID 或单个对象
- `--filters` 根节点直接用 `"operator":"eq"` → API 静默忽略，返回全表
- `--sort` 用 `"order":"desc"` → 必须用 `"direction":"desc"`
- 不加 `--field-ids` 拉全字段 → 大表响应体积过大
- 只读取第一页或以 `records=[]` 判定结束 → 必须检查 `nextCursor`，完整任务优先 `--all --page-limit 0`
- 全量拉取后在 context、本地脚本、Python、jq、JavaScript 或电子表格中手动分析 → 必须停止；原始记录过滤、排序和 Top N 仍使用 `record query` 的服务端能力；仅同 Base JOIN、字段间算术、CASE、聚合后派生、汇总结果排序或排名、窗口计算等复杂分析改用 `aitable psql` 在服务端完成。psql 明确失败且非认证/权限拒绝后，只有原始意图完全属于单表非分析记录或单表直接统计且符合上述直达/降级条件时，才可说明原因并重新发起对应原生接口；复杂分析必须修复并重试，禁止以 `record query --all` 降级。

## record query-empty — 找空行

`record query-empty` 是与 `record query` 平行的独立子命令，专门按表内顺序扫描出"完全没填用户字段"的空行。

```bash
dws aitable record query-empty --base-id BASE_ID --table-id TABLE_ID
```

| flag | 说明 |
|------|------|
| `--base-id` / `--base` | 必填 |
| `--table-id` | 必填 |
| `--limit` | 单次**扫描预算**（不是返回数）；范围 [1, 100]，默认 100 |
| `--cursor` | 分页游标。响应中 `nextCursor` 非空 → 用它翻页继续扫；nextCursor 为空（或不存在）→ 已扫完整表 |

返回结构：

```jsonc
{ "data": { "records": [...], "nextCursor": "..." } }
```

### 关键语义

1. **`--limit` 是扫描预算不是返回数**：可能扫了 100 条但全部非空，本页 `records: []`。
2. **本页空 records ≠ 全表无空行**：必须看 `nextCursor`，nextCursor 还在就要继续翻。
3. **空行定义**：除系统字段（recordId / 创建人 / 创建时间 / 修改人 / 修改时间）外，所有 cell 都是 null、空字符串、空集合或空 Map。一般是用户在 UI 上"插入空行"产生的。

### 典型用法

```bash
# 扫一页，看本页有没有空行
dws aitable record query-empty --base-id BASE --table-id TBL

# 翻页
dws aitable record query-empty --base-id BASE --table-id TBL --cursor <上次的nextCursor>

# 把整表扫完（手动循环 cursor）
NC=""
while : ; do
  R=$(dws aitable record query-empty --base-id BASE --table-id TBL ${NC:+--cursor "$NC"} --format json)
  echo "$R" | jq '.data.records[] | .recordId'
  NC=$(echo "$R" | jq -r '.data.nextCursor // empty')
  [ -z "$NC" ] && break
done
```
