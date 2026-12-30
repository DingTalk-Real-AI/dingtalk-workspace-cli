---
category: Fixed
---

- `chat +messages-reply` and other source-message checks now report `source_conversation_missing` or `source_conversation_mismatch` as the error reason, so a missing downstream conversation id can be told apart from a real mismatch (#1689).
