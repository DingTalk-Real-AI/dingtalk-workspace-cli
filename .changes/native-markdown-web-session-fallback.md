---
category: Fixed
---

- Add a native Markdown fallback for Alidocs downloads that fail with `internalError`. The read-only helper uses the existing browser session, verifies the Drive size and MD5 plus the checkpoint SHA-256, removes its temporary browser profile on normal cleanup, and reports cleanup failures instead of silently leaving the session behind.
