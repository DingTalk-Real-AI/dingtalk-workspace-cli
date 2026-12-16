---
category: Fixed
---

- **DingTalk Tag login** (#1741) — `dingtalk-tag connect` and `dingtalk-tag manage login` now show the error category, reason identifier, and local guidance when the server rejects an auth code request. Only server codes and trace IDs matching restricted formats are shown. API errors exit with code 1.
