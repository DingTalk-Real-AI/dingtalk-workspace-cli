---
category: Fixed
---

- 拉消息 Shortcut 补齐 `senderId`、`senderType`、`contact`、`flowStatus` 等消息字段（含引用与转发消息）。
- 话题回复读取保留回复归属并按消息去重。
- AI 表格修复错误回执、字段可读性提示与创建后的等待行为。
- 聊天发送本地附件缺失时在调用前返回校验错误（退出码 3，原为普通错误），并修正本地文件相关 Skill 配方。
