# 应用权限管理

权限点以 `scopeValue` 为稳定标识。查询、申请和取消都走 `dws dev app permission`。

## 最短命令路径

```bash
# 按名称/API/权限点定位；单权限可直接用 --scope-value
dws dev app permission list --unified-app-id <id> --keyword <关键词> --page-size 50 --format json
dws dev app permission list --unified-app-id <id> --scope-value <scopeValue> --format json

dws dev app permission add --unified-app-id <id> --scope-values <scope1,scope2> --dry-run --format json
dws dev app permission remove --unified-app-id <id> --scope-values <scope1,scope2> --dry-run --format json

# 查全部权限点的数据范围（含按成员配置的工号）
dws dev app permission data-scope get --unified-app-id <id> --format json
# 只查一个权限点的已保存和待生效范围
dws dev app permission data-scope get --unified-app-id <id> --scope-value Calendar.Event.Write --format json
```

最初请求只允许执行 dry-run。展示预检返回的应用 ID、add/remove 动作、完整 `scopeValue` 列表及影响，等用户对该预览明确确认后，才把同一命令仅由 `--dry-run` 换成 `--yes`；目标或权限列表变化就重新预检并确认，确认前不得真实增删权限。写后只回读目标 `scopeValue`。

分页只有 `--cursor`：读取 `meta.pagination`，`endpoint_exhausted=false` 时把原样 `next_token` 传给下一次 `--cursor`，直到 true。CLI 不支持 `--page` 或 `--page-num`；权限记录在 `data.items[]`。

## 数据范围查询

用户问「这个权限能访问哪些人或部门」「是否全员」「有没有待生效的范围」时，用只读的 `data-scope get`。传企业内部应用的统一应用 ID，可选 `--scope-value`，不传 AppKey、组织 ID 或操作者 ID。这个命令不修改范围、不申请或回收权限；`permission list` 也不能代替它确认数据范围。

成功时读取 `data.app`、`data.totalCount` 和 `data.items[]`，不分页。不传 `--scope-value` 查询全部；只查一个时传已核实的 `scopeValue`，精确匹配而非按权限名搜索。命中 `totalCount=1`；未命中 `totalCount=0`、`items=[]`，不能读成未配置或未授权。每项的 `authed` 是权限是否已开通，和数据范围是否配置是两回事。

| 返回状态 | 怎么解读 |
|---|---|
| `supportsDataScope=false` | 该权限点不支持数据范围配置；范围字段为空不等于未配置或全员。仍可读取 `scopeValue`、`scopeName`、`authed`。 |
| `NOT_CONFIGURED` | 支持数据范围，但没有已保存的范围配置；不是显式配置了全员，也不能据此说权限已开通。 |
| `CONFIGURED` | 已保存范围看 `allPermit`、`conditionGroups`；`allPermit=true` 表示显式全员，不能用条件组为空来反推全员。 |
| `PENDING_EFFECTIVE` | 有待生效变更。已保存范围仍看 `contentType`、`allPermit`、`conditionGroups`；待生效范围另看 `pendingOperation`、`pendingType`、`pendingContentType`、`pendingAllPermit`、`pendingConditionGroups`。不要把待生效配置当成当前范围。 |

### 关键字段对照

| 路径（相对 `data.items[]`） | 含义 |
|---|---|
| `scopeValue` / `scopeName` / `authed` | 权限点标识 / 展示名称 / 是否已授权。标识用于筛选；不要把定义状态或范围配置当成授权状态。 |
| `defStatus` | 数据范围定义状态：`1` 启用，`0` 停用，`-1` 下线或历史占位；无值不等于没有授权。 |
| `dataScopeType` / `pendingType` | 范围模式：`0` 复用应用可见范围，`1` 自定义；有待生效变更时单独读取 `pendingType`。 |
| `contentType` / `pendingContentType` | 分别是已保存和待生效的内容类型：`ALL` 全员，`PARTIAL` 按条件限定。缺字段不等于全员。 |
| `pendingOperation` | `SAVE` 是待生效的保存或更新，`DELETE` 是待生效的删除；删除不需要范围正文。 |
| `conditionGroups` / `pendingConditionGroups` | 已保存 / 待生效条件；外层组间 OR，内层组内 AND。 |
| 条件的 `dim` / `operator` / `ids[]` | `user` 人员、`department` 部门、`role` 角色、`dynamicGroup` 动态组；`IN` 属于、`NOTIN` 不属于、`EQ` 等于、`NE` 不等于；`ids[]` 是相应维度的原始标识。不能把部门、角色、动态组当作已展开的人员名单。 |
| `dim=user` 的 `users[].userId` | 新版只返回查到的组织内**字符串工号**，与 `scope get` 一致。`ids[]` 仍是内部 UID，查不到工号的人只从 `users[]` 省略，两数组不能按下标配对；`users[]` 为空不代表权限已回收。 |

例如 `authed=true`、`CONFIGURED`、`PARTIAL`、`allPermit=false`，且只有一个 `dynamicGroup IN [id]` 条件：权限已开通，已保存的访问范围限定为该动态组，不是全员；不能从组 ID 推断组名、成员或工号。

**旧回执识别**：若人员行仍出现独立的 `staffId` 或 `staffIdResolvable`，说明收到的是旧契约：工号看 `staffId`，`userId` 不能当工号，解析失败条目也可能存在。旧回执有待生效变更却未区分 `pendingContentType` 时，不要用单一 `contentType` 判断当前范围。通讯录 RPC 失败时整次报错，不能当成空人员列表。
- 调用失败、工具未加载（例如 `TOOL_NOT_FOUND`）、或响应缺少判断所需的字段时，不得推断为「未配置」「全员」或「无人可访问」。指定权限点时若回执包含其他权限点或多于 1 条，不能称精确查询成功，应先核对网关入参映射。工号转换按本次查询涉及的去重 UID 计数，上限 2000；全量超限而已有明确目标权限点时可改用 `--scope-value`，同一范围超限不原样重试。

## 选择与状态

- 选择顺序：用户给的 `scopeValue` → API 名匹配 `apiPreview.name` → 权限名匹配 `scopeName/scopeDesc`。多候选时让用户选，不取第一条。
- `authed=true` 已开通，跳过重复 add；`allowedActions` 含 `apply/remove` 才能执行对应动作。
- `requiredApproval=true` 的变更会进入版本通道；权限写入成功后按 [`version.md`](./version.md) 创建并发布版本。
- remove 逐条核对 `removedScopeValues/rejectedScopeValues`，不要只看整体布尔值。
- 用户只说“去掉一个多余权限”却未给唯一标识时，不得为了猜目标拉取 150+ 全量：仅当本轮上下文已给出候选名称/scope 时做一次关键词定向查询，否则直接请求一个名称或 `scopeValue`。暂停 remove，但继续其它独立查询和可安全步骤；不要自行猜测并删除。
- 目标 add 已是 `authed=true` 时说明无需重复申请。没有任何权限写入成功时，不创建/发布版本；缺少 remove 选择也不能用发布空版本替代业务变更。
- 仅用户要求全部权限时才翻到 `meta.pagination.endpoint_exhausted=true`；普通关键词查询不要拉取 150+ 全量。最终给匹配数和相关项，避免整段 JSON。

已知路径不跑 group help；只有 flag 确有疑问时查一次精确 leaf compact Schema，Schema 不可用才查一次 leaf help。
