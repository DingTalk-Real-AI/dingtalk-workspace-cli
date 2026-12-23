---
category: Fixed
---

- **合并转发中的媒体下载** — 顶层和各层 `forwarded` 的媒体下载参数统一使用最外层可读消息的身份。缺少消息或会话 ID 时，`resourceRefs` 会列出缺失项，避免混用子消息的 ID 导致下载失败。
