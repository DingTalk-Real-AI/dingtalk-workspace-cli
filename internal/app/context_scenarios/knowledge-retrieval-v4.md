# 知识检索最佳实践

## 按目标选择命令

| 适用场景 | 命令 | 使用的输入 |
| --- | --- | --- |
| 发现可检索空间及原文、Wiki、图谱能力 | ec ls | 使用回执中的真实空间 ID |
| 围绕问题检索证据 | ec search | 非空字符串 --query。可选 --context-set 和 --source（raw、wiki），均可重复 |
| 按标题、文件名或 Wiki 路径定位对象 | ec find | --context-set 必填。--query 可省略进入浏览模式，--path-prefix 可收窄 Wiki 目录 |
| 查找片段中的字面字符串 | ec grep | --pattern 和 --context-set 或 --read-ref。--path-prefix 与 --read-ref 互斥 |
| 顺着命中引用核对正文或续读 | ec read | 原样传 --read-ref，可用 --max-bytes 控制本段大小。已有 Wiki 页面 ID 时仍可用 --context-set 和 --page-id |
| 查实体、属性或关系 | ec graph-search | --query 和可选的 --context-set。使用已发布图谱 |
| 展开实体的一跳关系 | ec graph-expand | 原样传 --entity-ref。可用 --direction in、out 或 both |
| 查当前组织有权访问的客户和业务关系 | ec customer-graph-search | 提供 --query、--type 或 --filters，如 --type customer |
| 查客户图谱对象、证据或关系分类 | ec customer-graph-get | 原样传回执中的 cg1 或 cg2 ID，可用 --relation contacts 等分类 |

## 渐进式查询

1. 圈定问题、范围和已知线索。没有指定空间时，ec search 可由服务端确定范围。按标题或路径找资料时，用 ec find 并传真实空间 ID。
2. 根据问题决定要读原文还是 Wiki。ec search 默认按各空间可用能力查询，--source 接受 raw 或 wiki。结合 status、sourceResults 和 errors 判断覆盖，空证据本身不能证明资料不存在。
3. 围绕缺失事实收窄，一次追问一个未确认的问题。核对正文节选和原文上下文。证据有 readRef 时用 ec read 原样回读。只有标题、文档 ID 或展示链接时，用 ec find 获取回读引用。下一段把 nextReadRef 原样用作 --read-ref。
4. 对 find、grep 和图谱展开，使用回执的 nextCursor（或 meta.pagination.next_token）续页，保留查询条件。展开邻居时使用邻居自己的 entityRef，省略旧游标。版本变化或引用过期时，重新定位。

## 确认可用的知识内容

- ec ls 回执里的 capabilities.raw、wiki、graph 表示当前可查询的产物。用 ec stat 核对空间 learningMethods，用 ec item status 核对实际学习状态。
- ec mkdir 默认构建 RAG（--learning-method emb）。需要 Wiki 时同时传入 --learning-method emb --learning-method wiki，构建 RAG + Wiki。
- 图谱是独立构建产物。只有空间的 capabilities.graph 为 true 才能验收实际实体和关系。检索返回 GRAPH_NOT_READY 时，保留该覆盖状态及已有证据。

## 检索示例

    dws ec search --query '本季度上线审批需要哪些材料？'
    dws ec find --context-set '<空间ID>' --query '上线审批' --source wiki
    dws ec grep --context-set '<空间ID>' --pattern '审批材料'
    dws ec read --read-ref '<回执中的 readRef>' --max-bytes 4096
    dws ec graph-search --context-set '<空间ID>' --query '系统 A 依赖哪些组件？'
    dws ec graph-expand --entity-ref '<回执中的 entityRef>' --direction out
    dws ec customer-graph-search --query '某客户的在跟商机' --type opportunity
    dws ec customer-graph-get --id '<客户图谱回执中的 ID>'

客户列表的总数使用 `source_result.total_count`。当 `has_more=true` 且有 `next_cursor` 时，保持查询条件并将游标原样传给 `--cursor`。若无续页游标，当前清单完整性待确认。
