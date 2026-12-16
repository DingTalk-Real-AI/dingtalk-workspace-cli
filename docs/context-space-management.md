Context 空间管理命令使用当前登录身份；所有操作都必须指定单个 `--context-set`。
后端继续校验空间管理、组织管理员和成员授权权限。

| 操作 | 命令（省略公共的 `--context-set <空间ID>`） |
| --- | --- |
| 元数据 | `dws ec stat --view metadata` |
| 更新资料 | `dws ec space edit --description '空间说明' --color blue` |
| 删除 | `dws ec rm` |
| 查看权限 | `dws ec acl get` |
| 组织访问开关 | `dws ec acl set --enabled=true` |
| 成员列表 | `dws ec acl ls --page-size 20` |
| 授权成员 | `dws ec acl grant --members @members.json` |
| 撤销授权 | `dws ec acl revoke --grant-id <授权记录ID>` |

资料更新仅修改显式提供的字段；例如 `--description ''` 清空说明，
省略 `--description` 保持原值。支持 `name`、`description`、`icon` 和 `color`，
名称不能清空。布尔开关必须显式提供，关闭时使用 `--enabled=false` 等形式。

写入回执的说明位于 `data.result.description`。随后使用
`dws ec stat --view metadata --context-set <空间ID> --format json` 从
`data.description` 回读已保存的说明。服务端返回顶层字符串时优先使用该值，
否则使用 `ext.remark` 中的字符串。空字符串按原值返回，服务端省略说明时
该字段可缺失。原始 `data.ext.remark` 仍可供已有调用方读取。

写操作需要交互确认；已得到用户授权的自动化调用可添加 `--yes`。
`--dry-run` 在本地校验并预览请求，不发现或调用远端服务，也不读取版本。
删除只有收到明确的 `deleted: true` 才返回 `success`。`deleted: false` 时按回执查询原空间。删除回执缺少必需字段或空间 ID 不一致时，错误详情保留原请求的空间 ID 和幂等键，回查动作指向原空间元数据。一次读不到空间也可能由权限或可见性导致，需结合原删除请求确认结果。

## 成员与分页

`members.json` 是 1～50 个授权的数组：

```json
[
  {
    "principal": {"type": "USER", "id": "<目标 UID>"},
    "actionCode": "contextSet.view",
    "expiresAt": "2027-01-01T00:00:00+08:00"
  }
]
```

将目标 UID 替换为真实成员的数字字符串。`expiresAt` 可省略；
提供时必须是带时区的 RFC3339 时间。授权只包含空间查看权限，
不同时授予来源系统的访问权限。重复成员、未知字段和重复 JSON 键会被拒绝。
`--members` 也支持内联 JSON 或 `-` 从标准输入读取；
标准输入方式须同时指定 `--yes` 或 `--dry-run`，避免确认提示消费 JSON。

成员列表一次返回一页。将 `meta.pagination.next_token` 传入下一次的
`--cursor`；以 `endpoint_exhausted` 判断是否结束，不能因当前页为空停止。
撤销支持重复 `--grant-id` 或逗号分隔，一次最多 50 个不同的真实授权记录 ID。

## 版本与重放

组织访问和成员写操作默认读取最新权限快照的 `accessVersion`。
版本冲突直接返回给调用者，不会自动读取新版本覆盖并发修改。
版本按 64 位非负整数处理，保留超过 JavaScript 安全整数范围的精度。

每次写操作（资料更新除外）默认生成幂等键。可以提供 `--idempotency-key`。
权限写操作可通过 `--expected-access-version` 指定原请求使用的版本。

重放时必须复用完整原请求，包括版本、操作参数和幂等键。
不同操作不能复用同一个键。仅服务调用结果未知时，CLI 会在本次执行内
用完全相同的参数与键重试一次；业务拒绝和版本冲突不会重试。
