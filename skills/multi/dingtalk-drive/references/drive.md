# Drive 低频能力参考

兼容入口 `dws drive +search-docs --query "计划" --limit 10 --page-all --page-limit 2` 搜索在线文档。单页从 `--cursor` 传回服务端的 pageToken，不能单独传 `--page-limit`。钉盘文件列表仍用 `--max-pages`。读取 `complete`、`stopReason` 和 `warnings`，分页失败时 `partialResult` 仅包含已读结果。

- `dws drive +list --folder root --limit 60` 按每页 50 条查根目录。`--node root` 和 `--parent root` 等效，大小写不限。兼容入口 `dws drive +search-docs --query "方案" --limit 60` 按每页 30 条查文档。
- 不传 `--page-all` 时，超单页的 `--limit` 为目标总条数，上限 500 条、20 页。页内截断会返回 `complete=false`、`hasMore=true` 和 `stopReason=max_items`，不提供下一页游标，以免跳过未返回的条目。去掉 `--limit`，用 `--page-all` 从原起点重查。显式使用 `--page-all` 时，`--limit` 仅表示单页大小。
- `dws drive +download --node <dentryUuid> --output-dir ./downloads` 下载到工作目录下，自动创建缺失目录，使用清洗后的原文件名，不覆盖已有文件。与 `--output` 二选一，禁止绝对路径、目录逃逸和符号链接。

仅在根 Skill 的 Golden Route 不足时读取本文件的一个相关章节。高频搜索、列表、检查、单文件传输和文件夹同步直接按根 Skill 执行。

## 身份与目标位置

- `--node`、`--folder`、`--remote-folder` 使用 dentryUuid/fileId；数字 dentryId 不能替代。
- 回收站恢复使用 `recycleItemId`，不能复用删除前的 nodeId。
- URL 类型不明时只执行一次 `dws drive info --node <URL> --format json`，按真实 nodeId/nodeType 分流。
- 普通文件夹目标使用 `--folder`；明确知识库 workspace 才使用 `--workspace`。零命中、多候选或类型不明时停止。

## Runtime 确认与首次执行

- 先解析唯一目标，再以精确 leaf Schema 和 Runtime gate 判断是否需要确认；不要通过一次缺少 `--yes` 的失败调用探测确认要求。
- Runtime 要求确认且当前请求已明确授权具体节点/文件夹、动作与影响时，首次正式远端写调用直接追加 `--yes`。诸如“整理一下”“处理这些文件”不能视为对删除、覆盖、移动或公开状态变更的精确授权。
- Runtime 不要求确认时不添加 `--yes`。对象、范围或影响不完整时先询问；确认后必须保持同一 profile、目标、动作、范围和关键参数，任一项变化都要重新确认。
- `--dry-run`、差异预览和只读检查不加 `--yes`；预览结果符合授权范围后，正式执行才追加。收到 `confirmation_required` 仅表示尚未通过预执行门禁，不代表业务写入成功，也不能据此盲目重放。

## 高级目录列表

普通浏览优先 `+list`。需要递归、名称模式、节点类型或修改时间过滤时使用 managed leaf：

```bash
dws drive list --folder <dentryUuid> --depth 2 --pattern "*周报*" --format json
dws drive list --folder <dentryUuid> --type file --start 7d --format json
```

- `--depth` 最大 5；递归总量上限以结果中的 `truncated/errors` 为准。
- `--type file|folder` 是节点类型；`search --file-types` 是内容类型，二者不同。
- `--start/--end` 接受 `24h/7d/2w`、日期或 RFC3339，按修改时间过滤。
- 过滤模式是客户端有界扫描；`truncated=true` 不能声称全量。需要关键词检索时改用 `+search`。
- `--latest` 遇到截断或目录读取失败会拒绝给出不完整 Top-N，按错误中的目录和恢复命令缩小范围。

## 非落盘下载地址

Agent 沙箱跨文件系统、或外部系统要自行控制下载行为与时机时，用 managed leaf 加 `--url-only` 只换取临时下载地址与签名请求头，不落盘：

```bash
dws drive download --node <dentryUuid> --url-only --format json
dws drive download-version --node <dentryUuid> --version 3 --url-only --format json
```

- `downloadUrl` 为带临时授权签名的链接，应尽快使用；`headers` 为需原样携带的签名请求头（OSS 预签名 URL 场景为空对象，签名已内含在地址里）；`fileName/fileSize/version` 为服务端携带时的辅助字段。
- `--url-only` 与 `--output/--overwrite/--part-size/--parallel/--no-resume` 互斥；权限控制与现有下载链路一致；要把文件保存到本地路径时改用 `+download`。

## 回收站

```bash
dws drive +delete --node <dentryUuid>
dws drive +recycle-list --limit 20
dws drive +recycle-restore --id <recycleItemId>
```

删除前核对名称、类型和 ID；恢复从回收站列表真实返回取 `id`，不要使用删除前的 nodeId 发起恢复。

- `+delete` 将节点移入回收站，不是永久删除；本节提供回收项列表与恢复入口，当前没有已验证的回收项永久删除入口。用户要求彻底删除时，如实说明能力限制和已知资源状态，不将软删除报告为彻底删除，也不猜测替代写命令。
- 已知列表或恢复任务直接使用上方入口；仅当现有路由无法定位其他低频能力时，才执行一次 `dws shortcut list --service drive --format json`。命令发现入口在顶层 `shortcut`，不是 `drive shortcut`；不要为上述已明确的能力限制反复查 Help 或清单。
- 恢复成功并读回确认后，使用返回的新 nodeId，不沿用旧 ID。
- 若错误回执表明 `accepted=true`、`readbackComplete=false`，表示恢复已受理但尚未确认完成，不得宣称恢复成功，也不得重复执行 restore。
- 保留回执中的回收项 ID、原路径及其他定位信息；有确切父目录 ID 时，可在原位置有界列表核对。不得仅凭同名结果认定恢复节点；无法确认身份或达到读取预算时，报告“恢复已受理，尚未确认完成”，并保留回执供后续核查。

## 普通文件历史版本

| 意图 | 入口 | 完成证据 |
|---|---|---|
| 列版本 | `+version-history` | 版本集合与分页字段 |
| 查看版本 | `+version-get` | 请求的 version |
| 下载版本 | `+version-download` | 相对路径存在且 sizeBytes > 0 |
| 回滚版本 | `+version-revert` | Runtime 确认后读回最新版本 |

这些入口只用于普通文件。adoc 版本走 Doc，axls 版本走 Sheet。

## 收藏、统计与封面

- 收藏列表：`+star-list`；收藏/取消：`+star-add` / `+star-remove`。
- 节点统计和封面优先并入 `+inspect --include-stats` / `--include-cover`；只取单项才用 `+stats` / `+cover`。
- 收藏是个人状态，不代表共享或权限变化。

## 普通文件评论

普通 PDF、DOCX、XLSX 等本地文件使用 `dws drive comment`，复用 Doc/Sheet 的新评论服务链路。当前固定为文件级全文评论 `topicId=global`，不支持划词、单元格、页码、anchor 或 mention。

旧 `drive comment list/create` 保留旧评论服务的行为和输出，仅作 deprecated 兼容入口。Agent 必须使用下面的 `list-v2/create-v2` 进入新评论体系。

```bash
dws drive comment list-v2 --node <dentryUuid> --format json
dws drive comment create-v2 --node <dentryUuid> --content "请补充结论"
dws drive comment list-replies --node <dentryUuid> --comment-key <commentKey> --format json
```

完整生命周期包括 `list-v2/create-v2/reply/update/delete/batch-query/list-replies/resolve/restore/react-reply`。分页游标必须原样回传；`list-v2` 每页上限为 50，超过上限直接报错；写操作按 Runtime confirmation 执行，后续操作的 `commentKey` 必须来自真实返回。

## 公开状态

```bash
dws drive +publish-get --node <dentryUuid>
dws drive +publish-unset --node <dentryUuid>
```

`+publish-get` 只读；`+publish-unset` 为高风险写。Runtime 虽注册了 `+publish-set`，但当前 Catalog Availability 为 unavailable，不要用它开启互联网公开；开启互联网公开统一走 `permission set-share-scope --visibility PUBLIC`。`+publish-unset` 与 `permission set-share-scope --visibility PRIVATE` 终态等价（scope=0、同样打断继承），保留仅 CLI 兼容；`+publish-get` 与 `permission get-setting` 仅差 pendingApproval 一个字段（待服务端补齐后可完全平替），保留仅 CLI 兼容。

## 权限

| 意图 | managed leaf |
|---|---|
| 查看成员权限 | `drive permission list` |
| 查询节点权限设置（权限模式/分享范围/策略） | `permission get-setting` |
| 添加、修改、移除成员 | `permission add` / `update` / `remove` |
| 设置节点分享范围（可见性） | `permission set-share-scope` |
| 转移所有者 | `permission transfer-owner` |
| 查看可申请权限和审批人 | `permission apply-info` |
| 发起权限申请 | `permission apply` |

只在意图命中时读取一个精确 leaf Schema。成员变更、转移所有者、发起申请和公开状态变更必须明确节点、用户、角色与影响范围。转移所有者时，在构造最终命令前必须让用户分别明确决定 `--reserve-role <MANAGER|EDITOR|DOWNLOADER|READER|NONE>` 和 `--recursive=<true|false>`；Agent 不得根据默认值、对象类型或便捷性自行选择任一项。两项决策与目标、新所有者均明确后，才按 Runtime confirmation 构造首次正式调用。

`permission get-setting` 返回 `permissionMode`（INHERITED/INDEPENDENT，未知时为 null）、`shareScope`（可见范围与链接分享，密码明文不返回；`partnerIncluded`、`defaultRole` 等仅 ORGANIZATION 有意义，`linkShare` 仅开启链接分享时返回）和 `policies[]`（code/name/description/value/disabledValues/allowedValues；name/description 为中文名与值语义说明，随行必带；未下发的策略不返回，`node_spread_scope` 仅文件夹）。`disabledValues` 为不可设置取值列表（恒返回，无被禁档位时为空数组），每项含 `value`（被禁档位取值，与 value 同一值域）与 `reason`（服务端按请求语言返回的禁用原因文案，仅供展示理解，可为 null），与 allowedValues 互斥；示例：`{"value": "READER_AND_ABOVE", "reason": "企业安全策略要求不可低于可下载角色"}`。`value` 按策略分型：开关型为 ENABLED/DISABLED；member_invite、comment 为 READER_AND_ABOVE/DOWNLOADER_AND_ABOVE/EDITOR_AND_ABOVE/MANAGER_AND_ABOVE；node_spread、online_content_copy 为 DOWNLOADER_AND_ABOVE/EDITOR_AND_ABOVE/MANAGER_AND_ABOVE 或 NOBODY；node_spread_scope 为 ALL_NODES（限制对所有文档生效）/ PREVIEWABLE_ONLY（仅对可预览的文档生效）。NOBODY=该操作对所有人禁止；XXX_AND_ABOVE=不低于该角色才允许。name/description 示例（文案与产品权限设置页一致）：external_share「添加企业外协作者」：是否允许添加企业外的人为协作者（ENABLED=允许，DISABLED=禁止）；node_spread「谁可以下载、创建副本、打印」：允许哪些角色及以上的用户下载、创建副本、打印；NOBODY=所有人禁止下载、创建副本、打印；node_move_forbidden「禁止移动」：是否禁止移动到其他知识库或团队共享文件夹（ENABLED=禁止移动，DISABLED=允许移动）。

发起权限申请先只读执行 `permission apply-info`。正式 `permission apply` 会通知审批人；调用前必须向用户逐项回显并确认资源、申请角色、审批人和理由。Agent 不得默认选择第一位审批人、最高/最低角色或代写申请理由；用户未明确同意完整申请内容时停在确认环节。

`permission set-share-scope` 设置节点分享范围（可见性），三档一次收敛。适用于文档空间节点与钉盘文件/文件夹；钉盘文件/文件夹不支持互联网公开（PUBLIC）档，对其设置 PUBLIC 返回 operation.notSupported。[危险] 操作，必须经用户确认后加 `--yes`。必填 `--node` + `--visibility`（PRIVATE/ORGANIZATION/PUBLIC）。档位决定可用参数：PRIVATE 无需其他参数；ORGANIZATION 用 `--role`/`--partner`/`--can-search`/`--can-recommend`；PUBLIC 用 `--role`/`--password`/`--expire-days`。不适用组合本地拒绝（exit 3）。参数装配为部分更新语义：可选参数不传即不下发、保持原值不变。`--password` 三态：不传=不改变，空串=清除，非空=设置（4位字母数字）。`--expire-days`：0=永久，正整数=N天。查询节点当前分享范围用 `permission get-setting`。互联网公开（含访问密码与有效期）统一走本命令 `--visibility PUBLIC`；`publish set` 已不在 Agent 可选面（见上方「公开状态」段），不要用它开启互联网公开。`publish unset` 与 `--visibility PRIVATE` 终态等价，新代码统一用 `set-share-scope`。需要企业内公开档或组织内搜索/推荐/合作伙伴（外包）开关时同样只能用 `set-share-scope`。

## 快捷方式节点

`+create-shortcut --node <源ID> [--folder <目标ID>|--workspace <知识库ID>]` 创建链接。在线文档节点需要保留版式的独立副本时使用 `+copy`；普通钉盘文件的独立副本必须经用户授权后走 download→upload，因为当前 `+copy` 会拒绝普通文件。源/目标类型不兼容时停止，不把快捷方式当普通文件继续覆盖。

## 错误恢复

1. `unknown flag` 只查当前 leaf Help；`unknown command` 只查一次 Drive Shortcut 清单。
2. 分页、递归或过滤未完成时保留 cursor/truncated/errors，不包装成全量成功。
3. 写入超时或响应丢失先按 nodeId、名称、路径和大小回读，不能盲目重放。
4. 在线文档误入普通下载/覆盖时切 Doc、Sheet 或 AITable；不要用 Drive 重试改变内容。

## 目录树入口

递归目录列表与过滤见[高级目录列表](#高级目录列表)；普通浏览仍优先使用 `dws drive +list`。结果含 `truncated=true` 或目录读取错误时，不得声称已完整列出。
