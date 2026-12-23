---
category: Added
---

- **Chat message projection and batch decryption** — Batch message fetches now populate media body and status; message read shortcuts expose `messageType`, standalone Markdown titles (including quoted and forwarded messages), text emotion markers, and A2UI `cardSummaryForModel`; conversation list shortcuts restore latest message timestamps; `chat message list-all` auto-decrypts with batch chunking and returns stable `CRYPTO_BATCH_LIMIT_EXCEEDED` error codes and chunking hints when server batch limits are exceeded.
