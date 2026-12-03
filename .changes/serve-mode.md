---
category: Added
---

- **Serve mode** — `dws serve` lets trusted local applications reuse one process for
  repeated commands over a loopback HTTP listener (`GET /health`, `POST /invoke`,
  `POST /send`). Serve requests skip per-command version checks and local audit logging.
