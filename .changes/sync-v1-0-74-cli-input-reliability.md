---
category: Fixed
---

- **CLI input reliability and diagnostics** — Missing local credentials now report an authentication error (including during document export), misspelled global flags require explicit correction, calendar accepts dates, local date-times (`DWS_TIMEZONE`, default `Asia/Shanghai`), RFC3339, and Unix timestamps, workspace file I/O failures retain the internal error category, MCP and composite commands classify input errors consistently before dispatch, invalid `jq` filters return validation errors with available top-level keys on stderr (suppressed by `--quiet`), and schema cache assembly recovers in-process if the isolated child cannot start or is killed.
