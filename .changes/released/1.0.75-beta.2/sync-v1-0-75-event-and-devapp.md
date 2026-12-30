---
category: Fixed
---

- **Event preflight and DevApp robot status handling** — Preserved host-supplied `--token` during AI table event preflight checks, and split `devapp` robot result handling between `SUCCESS` and `APPROVAL_REQUIRED` while reusing `versionId` and failing closed on unsafe Windows quoting.
