---
category: Fixed
---

- **Windows telemetry workers** (#1687) — on startup, terminate this executable's `--_dws-telemetry-worker=1` processes that have outlived the 6s sender lifetime, including ones suspended before the Go runtime starts.
