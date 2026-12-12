---
category: Fixed
---

- **Chat quote reply guard errors** (#1716, #1717) — `chat message reply`, `send-by-bot --reply` and Bot quote replies keep the upstream error code, message, trace ID, retryability and `retry_after_seconds` when the topic-group pre-check read fails, state that the reply was not sent, and retry confirmed rate limits (`430104`) on the read-only pre-check a bounded number of times with backoff; an unreadable quoted message is reported separately from a confirmed topic-group rejection.
