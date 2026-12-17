# 新邮件到达事件

`user_mail_message_created` 在邮箱收到新邮件时触发。订阅时**优先使用 `--email-uid`**。需要只监听某一个精确的邮箱收信地址时，使用 `--email`。两个参数只能选一个。

| 参数 | 监听范围 | 命令示例 |
|---|---|---|
| `--email-uid` | **监听一个邮箱账号唯一标识关联的所有收信地址**，包括邮箱主地址和所有别名地址。 | `dws event consume user_mail_message_created --email-uid <emailUid> --flatten -f ndjson` |
| `--email` | **只监听一个精确的邮箱收信地址**。可指定主地址或某个别名地址。 | `dws event consume user_mail_message_created --email alias@example.com --flatten -f ndjson` |

按账号订阅时，先运行 `dws mail mailbox list --format json`，从目标邮箱记录中取 `emailUid`。

## 读取邮件详情

`--flatten` 输出中的 `email` 是这封邮件的实际收件地址，`email_uid` 是主地址和别名共用的邮箱账号 UID，`message_id` 是邮箱内的稳定邮件 ID（`stableMimeId`）。用同一条事件的 `email` 和 `message_id` 查询详情：

```bash
dws mail message get --email <email> --id <message_id> --format json
```
