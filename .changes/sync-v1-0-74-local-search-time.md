---
category: Added
---

- **Local date and time-window search ranges** — `chat +search-msg` and `minutes +search` now accept local dates (`YYYY-MM-DD`) and local date-times alongside RFC3339 timestamps, `mail +search-mail` supports `--start` and `--end` flags that convert local time windows into UTC KQL date filters while keeping legacy `--query` KQL intact, and `chat +at-me` adds a `--start` flag mutually exclusive with `--days` to specify a local or RFC3339 search start time.
