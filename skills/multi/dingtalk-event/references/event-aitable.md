# AI 表格对象事件

实时监听使用 `event`；查询、创建或修改当前数据使用 `aitable`。复用当前 OAuth 和同一 profile，不跨组织复用订阅 ID。

| 对象 | 创建 | 修改 | 删除 |
| --- | --- | --- | --- |
| 记录 | `user_aitable_record_created` | `user_aitable_record_updated` | `user_aitable_record_deleted` |
| 字段 | `user_aitable_field_created` | `user_aitable_field_updated` | `user_aitable_field_deleted` |
| 视图 | `user_aitable_view_created` | `user_aitable_view_updated` | `user_aitable_view_deleted` |
| 内部表 | `user_aitable_table_created` | `user_aitable_table_updated` | `user_aitable_table_deleted` |
| 仪表盘 | `user_aitable_dashboard_created` | `user_aitable_dashboard_updated` | `user_aitable_dashboard_deleted` |

```bash
dws event list --category aitable --format json
dws event schema user_aitable_record_updated --flatten --format json
dws event consume user_aitable_record_created user_aitable_record_updated user_aitable_record_deleted --preflight-base-id <BASE_ID> --flatten --duration 5m --format ndjson
dws event status --event user_aitable_record_updated --format json
```

15 项为 CLI 官方定义，`enabled` 表示本地接入已实现，不证明目标环境已完成注册、灰度和真实投递。`user_aitable_content_changed` 是未启用的可选摘要。Base 删除/回收、改名、协作者和分享变化仍缺文档侧真实契约，不能另造 aitable 名称。

订阅固定 `ruleType=all`、`filterRule` 为字符串 `"{}"`。不接受 `--user`、`--group`、`--query`、`--filter-json`、`--role-types`，无 `--base-id` 资源订阅参数。当前 Notable 通知明确提供公开 Base ID 时，按 `notification.base_id` 消费后筛选；旧消息的内部 `document_id` 不能代替公开 Base ID。公开 1.0 正文按 `resource.baseId` 筛选。不要把未知 key 的 appEvent 回退当作官方接入。

启动 AI 表格监听必须指定 `--preflight-base-id`。它只选择预检目标，不进入订阅过滤条件，也不自动筛选输出。DWS 使用监听器同一 OAuth 身份调用 `aitable/get_event_capability`，在创建任何订阅前检查；多 key 和复用已有订阅都须预检。此工具仅供 DWS 监听前调用，AI 直连 MCP 或普通数据读写时不要调用；实际监听使用 `dws event consume`。失败或结果不明确时停止，不先创建部分订阅。`--dry-run` 只预览计划，不执行预检，不代表通过。

预检要求执行人与可选委托人均为文档管理员，与 Notable 管理员接收范围一致；只有读取或编辑权限不能监听。非管理员返回不可重试的 `AITABLE_EVENT_MANAGER_REQUIRED`；未知角色返回不可重试的 `AITABLE_EVENT_PERMISSION_ROLE_UNSUPPORTED`，角色依赖故障返回可重试的 `AITABLE_EVENT_PERMISSION_UNAVAILABLE`。服务端还要求 OTable，`AITABLE_EVENT_REQUIRES_OTABLE` 为不可重试拒绝，提供升级指引，不自动升级。DWS 不推断角色或存储类型，只接受目标 Base 匹配且 `supported=true` 的明确成功。

MCP 预检与 Notable `22ab0370` 按管理员列表构造接收人的规则一致；预检不保证缓存接收人列表已刷新或平台已存在匹配订阅。正文权限由 Notable 的接收人及鉴权链路负责，DWS 的格式投影不替代鉴权。本期不开放非管理员监听。

事件投递受服务端事件开关、开放范围和订阅匹配控制。预检验证管理员资格与服务端能力，投递仍取决于目标环境配置。平台拒绝时按返回的 retryable、退避与多事件回滚规则处理。

stdout 仅 NDJSON，stderr 为 ready 和生命周期。多 key 全部 ready 后才处理，启动失败回滚本次新建订阅，干净退出清理新建项；复用 `--subscribe-id` 默认保留。停止使用真实 ready/status 回执中的 ID，`event stop <subscribe_id> --dry-run` 预览后按用户授权 `--yes`。

当前 Notable `DwsEventMessage` 没有业务协议版本。flatten 输出 `type/event_id/timestamp/subscribe_id/biz_id/event_time/notification`；notification 的 `projection=notable_dws_notice` 是 CLI 投影标记，`detail_status=partial`，不是服务端 1.0。源消息提供公开 baseId 时输出 `base_id`（dentryUUID），可据此关联 Base、在消费后筛选或继续调用 MCP；不要求源消息保留 docId。仅兼容旧消息时输出 `document_id`（内部 docId 字符串，**不能当 MCP baseId**），两者互斥；已提供但无效的 baseId 不回退为 docId。保留 object_id、对象类型、动作和适用的 table_id，记录版本仅在源消息提供时保留。仪表盘无 table_id。

创建、更新事件通过 `notification.after` 输出源消息中的变更后值，`value_format=notable_core`：记录为 `fieldValues`（fieldId → 源值）和/或 `rank`；纯位置变化允许仅有 rank，不补造 fieldValues。表/字段/视图/仪表盘为对应的业务元数据属性。值保持 JSON 类型、数字精度、收到的 null 和空集合，不转为字符串；源 `fieldValues=null` 原样保留，不据此推断整条记录被清空。字段配置、人员单元格等仍使用源 Core 格式，不能直接当 MCP 写入参数或公开人员身份。未携带属性不表示清空，更新事件也不保证整行或整个对象的完整快照；发送端已省略的值无法由客户端恢复。

删除事件只保留文档、表及对象标识和事件元数据，省略 `after`、`value_format`，即使源消息含旧值也不输出。正常创建/更新缺少或带有无效新值时输出 `projection_error=invalid_notable_after_values`，不得当作成功通知；不查当前态补造事件值。事件不要求变更前值，`reasons` 不再把缺旧值列为降级原因。

默认模式也重建正文并清除 headers，仅输出允许的业务属性，省略 operatorUid、orgId、接收人和对象审计字段。`detail_status=partial` 的具体身份缺口见 reasons，不表示 DWS 额外省略已收到的新值；有 base_id 时不再标记 public_base_id_unavailable。base_id 只取服务端消息明确提供的值，不做 docId 映射猜测。预检只确认目标 Base 的支持结论，不能据此把 all 订阅中其他文档的事件标成预检 Base。仅有旧 document_id 时须另行取得公开 Base ID 后才能调用 MCP。

此前公开 1.0 草案仍使用独立严格分支：flatten 包含 `schema_version/tenant/resource/actor/source/detail/data` 等字段。仅这类完整正文适用下面的 ValueSlot/版本规则；不能把当前 Notable 通知强行补齐为草案。仪表盘目前只支持上述通知分支。`event schema` 描述事件输出，顶层 `dws schema` 描述命令。

`schema_version` 是字符串 `"1.0"`，公开 ID、源版本同样保持字符串。`source.version` 给出 delta/core 源版本范围；不把收到通知后的 MCP 当前查询当历史 before/after。`biz_id` 重投不变，消费方仍需持久幂等，bus 的进程内去重不能替代它。

`ValueSlot` 使用 `{state:"present",value:...}` 表示已知值，真实 null 与空集合分别为 `value:null` 与 `value:[]`；`unavailable/redacted/not_applicable` 省略 value。新增 before、删除 after 为 not_applicable。修改 `snapshotScope=changed_properties`，仅包含实际变化属性；记录单元格变化有 `cells` 和实际 `changedFieldIds`，纯位置变化使用 `position` 且 changedFieldIds 为空。未携带属性不表示清空。

必须检查 `detail.level/status/reasons`；`complete` 仅对当前声明范围有效。权限投影或历史缺失不能还原、补猜或合并成空值。主体用公开 userId/appId；无法确认时为 unknown。

默认与 flatten 都校验版本、必填项和同义字段一致性。未知版本、缺字段或冲突只输出安全元数据和 `projection_error`，不得处理为正常业务，也不因只看到 stderr 才判断异常。禁止将无效正文转到 raw 重放。显式原始调试入口可能含敏感数据，不用于正常消费。
