---
category: Added
---

- `chat +messages-send --a2ui-messages` 支持可选 `--reference-open-message-id`，以当前用户身份发送带原生引用的 A2UI 卡片，映射与 `chat message send-a2ui-card` 相同的 `replyTo.referenceOpenMessageId`。显式空白会被拒绝；该参数只用于 A2UI 卡片，普通文本、Markdown 和媒体消息传入时报参数错误。
