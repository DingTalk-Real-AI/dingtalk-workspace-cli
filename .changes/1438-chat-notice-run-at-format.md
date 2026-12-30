---
category: Fixed
---

- **Chat scheduled group notices** (#1438) — `dws chat group notice create --run-at` now converts ISO-8601 or `yyyy-MM-dd HH:mm:ss` input to Beijing time `yyyy-MM-dd HH:mm:ss` before sending `runAtText`, so scheduled notices are no longer rejected by the backend; unparseable values fail as validation errors without calling the service.
