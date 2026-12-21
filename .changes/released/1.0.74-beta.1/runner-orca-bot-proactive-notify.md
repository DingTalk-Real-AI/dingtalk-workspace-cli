---
category: Added
---

- **小钉本地 Runner Orca Bot 主动通知** — 为 `dws dev runner connect --channel orca` 新增服务端门控的 Orca Bot 反向主动推送能力：支持监控本机 Bot `Needs you`、任务项完成、定时任务完成/失败/等待及桌面直聊完成事件，通过 `local_runner_notify` 上报并自动登记引用续聊锚点，内置升级防刷屏基线、按会话 FIFO 重试队列、旧节点心跳兼容与 `stage=start` 传输瞬时重试。
