---
category: Added
---

- **Serve mode** — `dws serve` keeps one process alive and runs commands in-process over a
  loopback HTTP listener (`GET /health`, `POST /invoke`, `POST /send`). It removes the
  1.5-1.7s process start-up from every call, taking a single command from 2.5-3.5s to under
  0.5s for clients that issue one command per message. The listener is loopback-only and
  disables the per-command version check and audit writer, which dominate a long-lived
  process.
