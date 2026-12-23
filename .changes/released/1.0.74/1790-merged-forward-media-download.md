---
category: Fixed
---

- **Chat merged-forward media download** (#1790) — 合并转发聊天记录中的图片现使用外层可读消息作为下载授权上下文，接收方不必进入原始会话即可下载；若服务端仍拒绝，会返回明确的合并转发下载错误。
