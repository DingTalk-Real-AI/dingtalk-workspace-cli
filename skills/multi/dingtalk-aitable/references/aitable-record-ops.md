# AI 表格记录操作

仅在任务涉及记录历史、分享、删除恢复、空行或特殊字段值时读取。普通 query/create/update/upsert 走根 Skill；复杂 filter/sort、附件上传和主键文档由根 Skill 分别选择对应终点 Reference。

本文不负责 Base/Table/Field 选路；读取后不要继续加载其他 AITable Reference。

## 查询

```bash
dws aitable +record-query --base-id <B> --table-id <T> --record-ids <R1,R2>
dws aitable +record-query --base-id <B> --table-id <T> --record-ids <R1,R2> --field-ids <F_NAME,F_STATUS>
dws aitable +record-query --base-id <B> --table-id <T> --query "关键词" --limit 100
dws aitable +record-query --base-id <B> --table-id <T> --filters '<JSON>' --sort '<JSON>'
dws aitable record query --base-id <B> --table-id <T> --filters '<JSON>' --all --page-limit 50
```

- `record-ids` 用于稳定 ID 精确读取；`query` 用于全文搜索；复杂条件用 `filters`。
- 用户要求“只返回/仅查看”指定列时，查询必须在工具层传 `--field-ids <ID1,ID2>`。不要先拉取全部字段再只在最终答复中删列；字段投影既是结果契约，也是降低响应 token 的手段。
- filters 使用 `{"operator":"and|or","operands":[...]}`，字段引用使用 fieldId。明确出现 AND/OR、日期或比较操作符时，应由根 Skill 直接选中记录筛选 reference；不要先读本文件再跳到第二个 reference。
- `+record-query` 必须传真实 `base-id` 和 `table-id`。URL 先用 `+url-resolve`；名称先用 `+resolve-base` / `+resolve-table` 唯一解析，禁止自动选第一项。
- 单页 `limit` 为 1-100。返回 `data.records`、`data.hasMore`，存在后续页时还会返回 `data.nextCursor`；把该值原样传给下一次 `--cursor`。
- `+record-query --all --max-records <N>` 支持有界全量读取，`max-records` 默认 10000、范围 1–10000，超限返回错误；`--all` 与 `--cursor` 互斥。原子 `record query --all --page-limit <N>` 按页数限界，达到页上限且仍有更多页时也返回非零错误。只有已确认遍历结束，或按 `record-ids` 查询且所有请求 ID 均已返回时，才能声称结果完整。
- 出现 `pagination_cursor_cycle`、相同 cursor 或重复页时，保留已取记录并立即停止；不要用相同参数重跑，也不要更换查询命令把不完整结果误报为完整。

## 新增

当前没有 `+record-create`，使用原子命令：

```bash
dws aitable record create --base-id <B> --table-id <T> \
  --records '[{"cells":{"fldText":"内容"}}]' --format json
```

长 JSON 写到 cwd 内相对文件后使用 `--records-file ./records.json`。从真实返回的 `data.createdRecordIds[]` 取 recordId（兼容保留 `data.newRecordIds[]`），再用 `+record-query --record-ids` 回读；用户限定返回列时同时传 `--field-ids`。不要从输入顺序、名称或行号推断 ID。

含创建的 `+record-upsert` 在发请求前自动生成或保留 `clientToken`，并保存不含 cell 内容的恢复文件；不能将此保证外推到原子 `record create/upsert`。超时后沿回执的原 Base/Table/token 和 `writeIntentFiles` 调用 `+record-write-result --write-intent <原文件>`，不得自动重放创建。unknown 返回 pending，不代表未写入；创建组只读对账，更新组另按原 recordId 回读。身份或端点不匹配时切回原账号/环境，不能删掉参数或修改恢复文件；同账号换证不代表换号，旧文件仍按原版本严格校验。

## 更新、同步与批量修改

只需传入需修改的字段；省略字段或传 `null` 都保留原值。普通文本用 `""` 清空，附件用 `[]` 清空。`+record-update`、`+record-upsert` 会跳过只含 `null` 的更新项，`updatedRecordIds` 只含实际更新项；整批无写入时为 `status=success`、`executed=false`、`verification.status=skipped`。按键 upsert 命中已有记录且只有 `null` 更新时为 `status=success`、`executed=false`、`result.action=unchanged`，不表示已清空。

记录复合写入沿用服务端的 fieldId/唯一字段名寻址，CLI 不在写前读取字段目录或改写字段键；更新项会移除表示保留原值的 `null`。回读先直接比较；仅缺少对应字段键或需要类型投影时，才读取 `get_fields`，将校验期望中的字段名精确映射为 fieldId，同一轮校验复用目录。目录是写后观测，不能证明与写入时的 schema 原子一致。`+record-upsert-by-key` 的 `--key-field-id` 仍只接受字段 ID，原有唯一键预检不变。dry-run 不新增字段请求；`+record-bulk-patch` 仍查询匹配记录，按键 upsert 仍查询唯一键以生成计划。

普通记录写入按下列 `verification` 回执处理。保留原写入回执与已知 recordId；附件未确认时按附件专项恢复说明核对。

| 回读结果 | 含义与处理 |
| --- | --- |
| `verified_with_projection` | `verification.status` 与 `verification.readback` 均为此值。人员、部门、群的内部 ID、金额舍入或富文本版式等转换只能核对可比较部分。`verification.unprovableFields` 列出无法逐值证实的字段 ID，`warnings` 说明原因。退出码 0，跳过退避并继续原计划后续分片；投影成功不授权重放写入。 |
| `failed` / `readback=unavailable` | 字段目录读取失败、不完整或映射有歧义，无法完成比较。非零退出并停止只读退避，保留回执供只读核对。 |
| `failed` / `readback=mismatch` | 字段缺失或内容不符（含富文本正文或链接丢失），退出码 1。 |
| `pending` / `readback=pending` | 记录尚不可见。`+record-upsert`、`+record-batch-create` 与按键创建仅在此时按 500ms、1500ms 退避重读。预算耗尽仍报告未确认，按原 ID 或唯一键只读核对。 |

已知 recordId：

```bash
dws aitable +record-update --base-id <B> --table-id <T> \
  --records '[{"recordId":"<R>","cells":{"fldStatus":"完成"}}]'
```

`+record-update` 自动按 100 条分片并逐批回读；该 shortcut 只接受 `--records`。超长文件输入需要改用原子 `record update --records-file`，不要给 shortcut 猜造 flag。

批量 shortcut 必须检查 `completed/failed`、`verification` 和 `checkpoint`；`partial_success` 不是完成。存在失败项时保留已完成批次和续跑位置；写入效果未知时只按真实 recordId 回读，不重放成功批次。

单选、多选等字段的写入值可能是名称字符串，读回则是 `{id,name}` 或对象数组。若 shortcut 因原始类型不同返回 commit-unknown/read-back mismatch，禁止重放更新；只按返回的 recordId 做一次 `+record-query`，把单选按 `name`、多选按名称集合归一化比较。归一化后与目标一致时，按“独立读回已确认写入”报告，并保留 shortcut 的误报信息供排障。

按业务唯一键同步使用 `+record-upsert-by-key`：0 条创建、1 条更新、多条冲突停止。按条件批改使用 `+record-bulk-patch`，必须提供 filters/query/record-ids 中至少一种选择条件，或显式 `--all`，并设置合理 `--max-matches`。

## 删除

```bash
dws aitable +record-delete --base-id <B> --table-id <T> --record-ids <R1,R2>
```

删除不可逆。只使用已确认的真实 recordId；shortcut 自动分片并验证记录已不存在。未知结果按 recordId 回读，不重放已完成批次。

## 常用字段值

| 字段类型 | 写入值 |
|---|---|
| 文本、单选 | 字符串；单选使用已有选项名称 |
| 多选 | 选项名称数组 |
| 数字、评分 | JSON number |
| 复选框 | boolean |
| 日期 | 日期字符串（如 `"2026-03-15"`、`"2026-03-15 09:00"`）、含时区的 RFC3339 字符串或整数毫秒时间戳（允许 `0` 和负值） |
| URL | 按当前字段 Schema 要求的对象或字符串 |
| 人员 | 使用真实 userId，不用姓名代替 |
| 关联记录 | `{"linkedRecordIds":["<真实 recordId>"]}`，不是 recordId 数组或字符串 |
| 附件 | 本地文件用 `+attachment-put` 完成上传和记录写入；在线 URL 通过原子 `record create/update` 传 `[{"url":"https://..."}]`，独立回读验证异步转存结果 |

日期的含时区字符串和毫秒时间戳按固定 UTC+8 转为分钟精度写入，秒和毫秒不保留，转换后的年份须在 0001–9999。合法日期读出统一为东八区 RFC3339 字符串，不保留原始输入类型。写入后查询读回示例：`1788883200000` → `"2026-09-09T00:00:00+08:00"`；`0` → `"1970-01-01T08:00:00+08:00"`；`-60000` → `"1970-01-01T07:59:00+08:00"`。

公式、查找引用、创建人/时间、修改人/时间等只读字段不得写入。字段类型不明时只读取目标字段配置一次。

## 历史与分享

- 记录历史：`dws aitable +record-history-list --base-id <B> --table-id <T> --record-id <R>`。已有真实 recordId 直接执行，不扫描 Help 或产品 Catalog。
- 批量记录分享：`dws aitable +record-share-links --base <B> --table <T> --record-ids <R1,R2>`；单条也可用 `+record-share-url`。
- 用户要求把分享链接“发给”联系人时，AITable 的职责在链接生成后结束；随后加载 `dingtalk-chat`，用 `dws chat +dm --to <姓名> --content <包含全部链接的文本>` 对每位收件人分别发送并检查真实回执。只解析联系人或只生成 URL 都不算完成。
