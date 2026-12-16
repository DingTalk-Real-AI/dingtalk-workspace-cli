---
category: Fixed
---

- **DingTalk Tag login** (#1741) — When an auth code request fails, `dingtalk-tag connect` and `dingtalk-tag manage login` preserve the error category and show only known CLI reasons and the `NO_PERMISSION` server code. Business errors include local recovery guidance. Unknown reasons fall back to `request failed`. Server text and trace IDs are omitted. API errors exit with code 1.
