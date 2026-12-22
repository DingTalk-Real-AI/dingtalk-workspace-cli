---
category: Fixed
---

- **合并转发中的媒体下载** — 从任意层 `forwarded` 子消息读取 `resourceRefs` 时，转发媒体的下载参数现在都使用最外层可读消息和会话的 ID，避免因无权访问原会话而下载失败。
