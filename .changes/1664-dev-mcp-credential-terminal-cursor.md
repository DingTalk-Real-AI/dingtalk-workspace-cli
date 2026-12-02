---
category: Fixed
---

- `dws dev mcp credential list` now preserves credentials on the final page when the server returns `hasMore: false` with a non-string cursor (#1664).
- Developer list commands such as `dws dev mcp service list` now return a usable string `next_token` when the server sends an integer cursor for the next page (#1664).
