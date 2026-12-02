# 文档节点个人事件

<!-- dws-intent: event.listen.drive -->钉钉文档（drive）节点变化使用 `dws event consume` 个人事件长连接。事件码共 11 个，
前缀 `user_drive_node_`：

| 变化 | EventKey |
|---|---|
| 创建 / 编辑 / 移入回收站 / 重命名 | `user_drive_node_create` / `user_drive_node_edit` / `user_drive_node_recycle` / `user_drive_node_rename` |
| 评论创建 / 修改 / 删除 | `user_drive_node_comment_create` / `user_drive_node_comment_modify` / `user_drive_node_comment_delete` |
| 成员新增 / 变更 / 移除 | `user_drive_node_member_add` / `user_drive_node_member_modify` / `user_drive_node_member_remove` |
| 共享范围变化 | `user_drive_node_share_scope_change` |

读文档正文用 `dws doc`，管理文件/节点实体用 `dws drive`；本技能只负责节点变化的实时通知。
订阅需目标资源 manager 及以上权限。

## 发现与监听

```bash
dws event list --category drive --format json
dws event schema user_drive_node_create --flatten --format json
dws event consume user_drive_node_create --resource-type my_file --flatten --duration 10m -f ndjson
dws event consume user_drive_node_create user_drive_node_edit user_drive_node_rename --resource-type my_file --flatten -f ndjson
```

多个文档事件可共享同一组 `--resource-type/--resource-id` 场域参数，各自建立订阅但共享
bus。业务消费必须加 `--flatten`；默认 transport 输出保留投递协议原样，仅用于排查。

## 场域选择决策树

- 只关心自己的钉盘文件 → `--resource-type my_file`
- 只关心自己知识库下的节点 → `--resource-type my_wiki`
- 关心某个团队空间（文件或知识库）→ `--resource-type team_file` / `team_wiki`，配 `--resource-id <空间根 dentryUuid>`（获取命令见下文「空间根 dentryUuid 获取」）
- 只关心单个文档或文件夹子树 → `--resource-type node`，配 `--resource-id <节点 dentryUuid>`（与文档链接 token、`dws doc`/`dws drive` 的 nodeId 同值）
- 关心某个群的群空间 → `--resource-type group`，配 `--resource-id <openConversationId>`
- 关心多个空间/节点 → 分别创建订阅，每个订阅对应一个场域

## 六场域参数表

| resource-type | resource-id | 约束 |
|---|---|---|
| `my_file` | 不传（传了报错） | 当前用户个人钉盘 |
| `my_wiki` | 不传（传了报错） | 当前用户个人知识库 |
| `team_file` | 必填：空间根 `dentryUuid`（32 位字母数字） | 单个团队文件空间 |
| `team_wiki` | 必填：空间根 `dentryUuid`（32 位字母数字） | 单个团队知识库 |
| `node` | 必填：节点 `dentryUuid`（32 位字母数字） | 单文档/文件夹子树 |
| `group` | 必填：单个 `openConversationId`（`cid` 前缀） | 群空间；订阅人须在群内，多群分别建订阅 |

- `--resource-type` 必填；`resourceId` 按上表决定是否携带，`corpId` 一律由服务端按请求
  组织换算，CLI 不传。
- 过滤规则序列化为 String 类型 `filterRule`：`{"resourceType":"node","resourceId":"<uuid>"}`
  （个人场域只有 `resourceType` 键），整串不超过 1024 字节。
- 不接受 `--user`、`--open-dingtalk-id`、`--group`、`--role-types`、`--query`、
  `--filter-json`、`--calendar-ids`；复用 `--subscribe-id` 时也不能带场域参数。
- 场域参数只对文档事件有效；和其他业务事件混用时整组参数被拒绝。

## 扁平输出

11 个事件共用同一输出结构，动作层按事件类型出现：

| 字段 | 含义 |
|---|---|
| `type` | 固定为事件码 |
| `event_id` / `timestamp` | 平台投递事件 ID 与时间；仅排查用 |
| `subscribe_id` | 本次接收的个人事件订阅 ID |
| `biz_id` | 单事件业务幂等键，重投保持不变；按此去重 |
| `event_time` | 业务发生时间（毫秒），重投不变；排序按此字段 |
| `schema_version` | body 协议版本，首版 `1` |
| `resource_type` | 资源真实场域（事件实际发生的域，可能与订阅场域不同） |
| `node_id` | 节点 `dentryUuid`，与文档链接 token、`dws doc`/`dws drive` 的 nodeId 同值，可直接交接 |
| `name` / `node_type` / `content_type` | 节点当前名称；`folder`/`file`；内容类型 |
| `open_conversation_id` | 仅群场域事件携带 |
| `change.new_name` / `change.old_name` | 仅 rename；`new_name` 必有，`old_name` 有可靠来源才输出 |
| `comment.comment_id` / `comment.content` / `comment.content_truncated` | 仅评论三事件；`comment_id` 为服务端合并后的评论锚点（commentKey 优先，newCommentId / 数字 commentId 回退），与评论接口返回的 commentKey 同值，可直接用于 `dws drive comment batch-query` 等按 commentKey 的接口 |
| `permission.members[].user_id` / `open_conversation_id` / `dept_id` / `role` / `old_role` | 仅成员三事件；按成员类型出现身份键，内部 uid 不透出 |
| `permission.mode` / `outer` | 权限变动模式与是否外部协作 |
| `permission.old_share_scope` / `share_scope` | 仅共享范围变化；含 `visibility`、`partner_included`、`node_role`、`can_search`、`can_recommend`、`require_password`、`expire_at`、`expire_days`；密码本体永不输出 |

去重用 `biz_id`、排序用 `event_time`。同一节点的不同事件 `biz_id` 互不相同，不假定
`event_id` 等于 `biz_id`。含 `projection_error` 的记录为协议异常记录，不作为业务事件
处理，以该字段判断而不是 stderr 告警。成员事件不保证只含单个成员；以 members 数组
为准。收到 `member_remove` 或共享收紧后不要假设节点已不可访问，权限以 `dws drive`
实时查询为准。

## 评论事件覆盖范围（2026-11-24 生产实测）

评论 MCP/CLI 接口（`dws doc +comment-create`、`dws drive comment create-v2` 等）对
文档与上传文件均返回 `commentKey`；服务端投递事件时不区分文件类型，将
commentKey / newCommentId / 数字 commentId 按优先级合并输出到 `comment.comment_id`。
实测各场域评论创建 API 返回值与事件 `comment_id` 一致。

上传文件（DENTRY 类型）的评论事件受服务端开关
`CommonSwitch.dentryCommentEventEnabled` 控制：开关关闭时评论创建成功（返回
commentKey）但事件不投递；开启后正常投递。本组织该开关已于 2026-11-24 开启，
复测 my_file / team_file 上传文件的评论创建/修改/删除三事件均实时投递，
`comment.comment_id` 与评论 API 返回的 commentKey 同值。my_wiki / team_wiki
在线文档（DOCS 类型）不受此开关影响，始终投递。若某组织上传文件评论创建成功
但长时间收不到评论事件，优先排查该开关，而不是 CLI 订阅问题；开关未开启期间
上传文件评论需轮询 `dws drive comment list-v2`。

## team_wiki / team_file 空间根 dentryUuid 获取

`--resource-id` 需要的是**空间根**的 dentryUuid（32 位字母数字），不是数字 spaceId，
也不是库内某个文档的 nodeId。按场域直接执行：

```bash
# team_file：列出组织空间，按 spaceId 匹配条目，取其 rootFolderId
dws wiki space list --type orgSpace -f json   # → 匹配 spaceId 的 rootFolderId

# team_wiki：任取库内一个根层文档，读其 parentFolderId
dws wiki +node-get --node <库内文档 nodeId> -f json   # → parentFolderId
# 校验该节点确为空间根（name 为 #ROOT#）
dws wiki +node-get --node <parentFolderId> -f json
```

`drive +info` / `drive list` / `drive +list` 均不返回空间根，不要用它们猜测。订阅报
`52602602`（subscription requires manager permission or above）表示当前身份对目标
空间不足 manager，可先用 `dws drive permission list` 核实角色再换空间。

## 订阅权限

订阅创建需对目标资源有 manager 及以上权限；群场域要求订阅人在群内。文档事件目录登记、
filterRule 校验与创建收件已于 2026-11-24 在生产环境实测通过（my_file / my_wiki /
team_file / team_wiki 四场域）。使用 CLI 默认的事件服务和 Stream 连接配置。
