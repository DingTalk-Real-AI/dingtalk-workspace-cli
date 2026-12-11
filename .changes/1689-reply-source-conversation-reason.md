---
category: Fixed
---

- **Chat reply source-conversation preflight** (#1689) — `chat +messages-reply` 发送前的源消息会话核对现在区分“下游未返回会话身份”（reason `source_conversation_missing`）与“会话不一致”（reason `source_conversation_mismatch`），并给出可操作 hint；两种情况仍以 validation（退出码 3）在写入前拦截，错误中不含会话 ID 或消息内容。
