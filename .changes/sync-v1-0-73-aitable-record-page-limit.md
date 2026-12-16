---
category: Added
---

- `dws aitable +record-query --page-limit N` caps record page requests for a resumable scan, including small-page fallback. The response reports how many requests were used, why the scan stopped, and its continuation cursor when one is available.
