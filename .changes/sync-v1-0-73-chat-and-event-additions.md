---
category: Added
---

- **新邮件事件订阅** — `dws event consume user_mail_message_created` 支持 `--email`（指定收件地址）与 `--email-uid`（邮箱账号主地址及全部别名），事件目录新增 `mail` 分类。需服务端已注册对应邮件事件。
- **引用回复 @群身份** — `chat +messages-reply` 支持 `--at-open-group-role-ids`，正文写对应 `<@openGroupRoleId>` 占位符；会话业务对象为空时拒绝写入。
- **消息 @ 对象与表情回应人** — 拉消息 Shortcut 返回 `atOpenDingTalkIds`、`atAll`，表情回应补充 `replyUserDetails`（`openDingTalkId` 与可用的 `name`）。
