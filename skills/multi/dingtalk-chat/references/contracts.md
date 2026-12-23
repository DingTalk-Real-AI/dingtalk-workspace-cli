# IM 稳定契约与能力边界

本页只记录需要跨命令复用的 Runtime 契约。下面四个 marker 区块由
`check-multi-im-skill-chain.sh` 对照 Go typed descriptor 逐字校验；修改能力时先改 Runtime、
测试与 descriptor，再同步本页。命令参数仍以精确 leaf Schema 为准。

## 消息结果 `im.message-list.v1`

`+chat-messages`、`+search-msg`、`+messages-mget` 及相关消息读取使用同一兼容版本。
字段可能为空，但不能换名猜测；全量任务必须结合完整性 ledger 判断。

<!-- DWS_MESSAGE_RESULT_CONTRACT_START -->
- `version`: `im.message-list.v1`
- `message_fields`: `messageId`, `conversationId`, `threadId`, `sender`, `senderId`, `senderType`, `messageType`, `markdownTitle`, `messageAiSendFlag`, `cardSummaryForModel`, `contact`, `flowStatus`, `isEmotion`, `emotionType`, `readStatus`, `mediaContent`, `text`, `atOpenDingTalkIds`, `atAll`, `createTime`, `updateTime`, `reactions`, `quotedMessage`, `forwarded`, `resourceRefs`
- `envelope_fields`: `contractVersion`, `messages`, `count`, `resolvedFilters`, `queryRange`, `pagesFetched`, `paginationKnown`, `complete`, `hasMore`, `nextPage`, `stopReason`, `truncated`, `truncatedByPageLimit`, `truncatedByResultLimit`, `failedCount`, `failures`, `partial`, `scope`, `resourceDownloads`
<!-- DWS_MESSAGE_RESULT_CONTRACT_END -->

`+chat-messages`、`+search-msg` 和 `+messages-mget` 返回服务端提供的 `messageType`。有独立 Markdown 标题时返回 `markdownTitle`，引用和转发子消息各自取值。正文仍在 `text`。

`isEmotion`、`emotionType` 按上游消息层原值独立透传。仅在上游缺少对应键时省略该字段，显式 `false`、`null` 和未知类型值均原样保留。
系统图片表情通常返回 `true` / `SYSTEM`，自定义收藏图片表情通常返回 `true` / `CUSTOM`。
上游只返回一个键时仅保留该键。不要从另一字段、正文或图片类型推断表情标记或类型。
同样覆盖引用及合并转发子消息；`+at-me` 和 `+messages-list-pin` 的独立投影也透传这两个字段。

`+messages-mget` 透传查询者视角的 `readStatus`。`mediaContent` 包含识别类型与状态，
只有取得转写或 OCR 文本时才带 `text`。文件根据 `resourceRefs` 的文件标识和下载命令获取，
有文件类型时读取 `fileType`，下载后再将文件交给已有授权的解析入口读取正文。

`--with-message-state` 补查各会话的 Pin 首屏和查询者的收藏首屏。
匹配到时返回 `pinned` 或 `favorited` 为 `true`。对应列表明确耗尽且未命中时返回 `false`。
字段缺失时结合 `messageState` 中的查询状态、分页范围和游标判断，首屏之外或查询失败时状态未知。

`atOpenDingTalkIds` 为查询人可用的 @ 对象 ID，`atAll=true` 表示消息包含 @所有人。
`reactions.details[].replyUsers` 保留昵称列表，`replyUserDetails` 提供 `openDingTalkId` 和可用的 `name`。
`replyUsersScope=sample` 时人员明细来自互动摘要采样，未返回总数时 `counts` 按本次可见人数估算。

当 `complete=false` 时不能称为全量成功。`nextPage` 只能来自真实 lower boundary；
`failedCount/failures`、`partial`、总 `truncated` 和两个原因字段必须原样保留。
当 Runtime 解析并应用自然发送者条件时，`resolvedFilters.senders[]` 保留原查询及选中的
`userId/openDingTalkId`。消息展示名可以与通讯录姓名不同；只能用稳定 `senderId` 与解析结果关联，
不得重新做姓名字符串比较。

当查询声明时间范围或顺序时，`queryRange` 保留规范化的 `startTime`、`endTime`、`order` 与
`semantics=[start,end)`。排序只覆盖本次实际取得的 `messages`；`complete=false` 时不得把它描述为完整范围的全局排序。

## `+messages-send` 身份矩阵

<!-- DWS_IDENTITY_CAPABILITY_CONTRACT_START -->
| identity | targets | content types | natural targets | mention targets | idempotency keys | batch ledger |
|---|---|---|---|---|---:|---:|
| `user` | `group`<br>`direct-user`<br>`direct-open-dingtalk-id` | `text`<br>`markdown`<br>`image-media-id`<br>`file`<br>`audio-as-file`<br>`video-as-file`<br>`profile`<br>`share-chat`<br>`a2ui` | `chat-query`<br>`user-query` | `open-dingtalk-id`<br>`all` | `true` | `false` |
| `bot` | `group`<br>`groups`<br>`direct-users`<br>`direct-open-dingtalk-ids` | `text`<br>`markdown`<br>`image-url`<br>`file` | — | `user-id`<br>`open-dingtalk-id`<br>`all` | `false` | `true` |
| `webhook` | `token-owned-group` | `text`<br>`markdown` | — | `user-id`<br>`mobile`<br>`all` | `false` | `false` |
<!-- DWS_IDENTITY_CAPABILITY_CONTRACT_END -->

Bot 多群用 `--groups` 或 `--groups-file`，Runtime 去重后输出
`im.batch-write.v1` 逐目标 ledger。Bot/Webhook 不支持的内容类型会在写前失败，不能降级为
另一身份或偷偷改成纯文本。

Bot 图片使用 `--image-url`；本地文件只接受单个群或单个 `--users` 接收者，媒体不接受 @。旧文本路线的 openDingTalkIds 支持不扩展到尚未声明该字段的媒体路线。个人名片使用 `--contact-id`，群邀请使用 `--share-chat-id`；A2UI 使用 `--a2ui-messages`，requestId 是链路追踪，不能使用 uuid/idempotency-key 冒充幂等。

## 流式卡片

<!-- DWS_CARD_WORKFLOW_CONTRACT_START -->
- `version`: `im.streaming-card.v1`
- `targets`: `group`, `direct-user`, `direct-open-dingtalk-id`
- `content_types`: `streaming-text`
- `flow_statuses`: `1=processing`, `2=typing`, `3=completed`, `4=executing`, `5=error`
- `callback_supported`: `false`
<!-- DWS_CARD_WORKFLOW_CONTRACT_END -->

发送目标与状态范围由 Runtime 校验。当前不是 Lark Card JSON 编译器，也不消费按钮 callback；
具体创建和更新流程见 `card/` 下的精确 reference。

## 正向能力与负向边界

<!-- DWS_CAPABILITY_BOUNDARY_CONTRACT_START -->
| capability | supported | current route / boundary |
|---|---:|---|
| `thread-write` | `true` | personal +messages-reply --reply-in-thread; original chat thread reply remains available; Bot Thread write unsupported |
| `bot-rich-media` | `true` | bot image-url and single-target local file via +messages-send; native audio/video and arbitrary interactive cards unsupported |
| `card-action-callback` | `false` | streaming text card create/update only |
| `resource-resume` | `false` | atomic whole-file download with explicit retry |
| `group-member-full-pagination` | `true` | +chat-members-list or +group-members |
| `group-owner-selection` | `true` | +chat-create owner flags |
<!-- DWS_CAPABILITY_BOUNDARY_CONTRACT_END -->

`supported=false` 是执行门禁，不是待猜测字段。只有 lower interface、Runtime、测试、Schema 和
此页同时升级后，才能改变对外承诺。

其中 `card-action-callback=false` 只约束 `dingtalk-chat` 的服务端 callback URL、验签和回复
接口；当前用户的互动卡片操作可通过 [`dingtalk-event`](../../dingtalk-event/SKILL.md) 监听：
`dws event consume user_card_action_triggered --flatten -f ndjson`。个人事件监听不改变上述 chat
lower interface 门禁。

话题圈会话仍禁止引用消息回复；向 Thread 追加回复使用 `chat thread reply --conversation-id <openConvThreadId>`。

命名对齐的 alias 与固定置顶动作、个人编辑以及开发后的完整边界，见仓库 `docs/chat-parity/development-report.md`；下游需求见 `docs/chat-parity/im-team-requirements.md`。旧普通和专用入口保留。
