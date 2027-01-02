---
category: Fixed
---

- **Chat clear on an already-empty conversation** (#1847) — `chat +conversation-clear-messages` now treats DingTalk's `user is not in conversation` response as an idempotent success only after a follow-up message query confirms the resolved conversation is completely empty. The command returns `success: true` and `alreadyEmpty: true`; other failures and unproven list results retain the original error.
