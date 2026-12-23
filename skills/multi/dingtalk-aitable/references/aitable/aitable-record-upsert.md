# 行记录 Upsert（record upsert）

使用 `+record-upsert` 时，记录回读可能返回 `verified_with_projection`。按[记录写入回执](../aitable-record-ops.md)转述不可逐值证实的字段与警告，保留原回执。

按 `recordId` 是否存在，自动把入参拆分到 update 链路或 create 链路：批次混合"已存在改 + 新出现建"时用，省掉客户端按 ID 分批的逻辑。

## 命令

```
dws aitable record upsert \
  --base-id BASE_ID --table-id TABLE_ID \
  --records '[{"recordId":"<可选>","cells":{...}}, ...]'
```

| flag | 说明 |
|------|------|
| `--base-id` | 必填（可用 `--base` 别名） |
| `--table-id` | 必填 |
| `--records` | 待 upsert 的记录 JSON 数组，**单次最多 100 条**（必填）|
| `--records-file` | 从文件读入（命令行 JSON 太长时用），与 `--records` 互斥优先级更高 |

## --records 结构

每项 JSON：

```jsonc
{
  "recordId": "rec1",                  // 可选；带 → update，缺省 → create
  "cells": {                            // 必填；key 支持 fieldId 或当前表内唯一字段名，value 按字段类型
    "fldTitleId": "新标题",
    "fldNumberId": 42
  }
}
```

`cells` 支持 fieldId 或当前表内唯一字段名，推荐 fieldId，字段名须精确匹配。带 `recordId` 的更新项中，省略字段或传 `null` 都保留原值。普通文本用 `""` 清空，附件用 `[]` 清空。字段取值格式见 [aitable-cell-value.md](./aitable-cell-value.md)。

## 返回结构

```jsonc
{
  "data": {
    "createdRecordIds": ["recX", "recY"],   // 不带 recordId 的项产出
    "updatedRecordIds": ["recA", "recB"]    // 实际更新的项产出
  }
}
```

`createdRecordIds` 顺序对应入参里**不带 recordId**的项（按出现顺序汇总），`updatedRecordIds` 对应实际更新的项。

`+record-upsert` 跳过只含 `null` 的更新项，这些记录不计入 `updatedRecordIds`；整批没有实际写入时，返回 `status=success`、`executed=false` 和 `verification.status=skipped`。`+record-upsert-by-key` 匹配已有记录且更新字段只有 `null` 时，返回 `status=success`、`executed=false` 和 `result.action=unchanged`。两者都表示保留原值；创建项仍按创建契约处理 `null`。

## 典型用法

```bash
# 1) 全部新建：所有项都不带 recordId
dws aitable record upsert --base-id BASE --table-id TBL --records '[
  {"cells":{"fldTitleId":"任务1","fldStatusId":"待办"}},
  {"cells":{"fldTitleId":"任务2","fldStatusId":"待办"}}
]'

# 2) 全部更新：所有项都带 recordId
dws aitable record upsert --base-id BASE --table-id TBL --records '[
  {"recordId":"rec1","cells":{"fldStatusId":"已完成"}},
  {"recordId":"rec2","cells":{"fldStatusId":"已完成"}}
]'

# 3) 混合：第 1 条更新（带 recordId），第 2 条创建（不带）
dws aitable record upsert --base-id BASE --table-id TBL --records '[
  {"recordId":"rec1","cells":{"fldStatusId":"已完成"}},
  {"cells":{"fldTitleId":"新增任务","fldStatusId":"待办"}}
]'

# 4) 长 JSON 用文件
dws aitable record upsert --base-id BASE --table-id TBL --records-file ./batch.json
```

## 与 record create / record update 的关系

| 场景 | 命令 |
|------|------|
| 确定全是新增 | `record create` |
| 确定全是更新（每条独立 cells） | `record update` |
| 确定全是更新（共享同一 cells） | `record batch-update` |
| **不确定有没有，按 recordId 自动分流** | `record upsert`（本命令） |

`record upsert` 的 `--records` 入参格式与 `record update` 完全相同，唯一差别是 `recordId` 字段在 upsert 里是可选的。如果批次确定全是更新或全是新建，用专用命令更清晰；批次混合时（典型场景：定时同步外部数据，源里既有已存在的也有新出现的），用 upsert。

## 注意事项

- **单次最多 100 条**（创建 + 更新合计），超出请客户端拆批。
- `cells` 的 key 支持 fieldId 或当前表内唯一字段名；推荐从 `field get` 获取真实 fieldId，字段名须精确匹配。
- 只读字段（formula / lookup / 系统字段）不能写入 — upsert 链路与 update 链路同样限制。
