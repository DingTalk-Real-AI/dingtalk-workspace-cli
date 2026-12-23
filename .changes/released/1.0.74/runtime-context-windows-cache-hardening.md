---
category: Fixed
---

- **Windows host-agent cache reliability and UMID overlap** — Hardens host-agent ancestry collection (monotonic start-time PID-reuse guard, 16-level walk with 6-level normalized cap, and Windows transparent console/PTY wrapper allowlist), adds bounded Windows sharing-conflict retries, atomic temp-file writes, hot-key overwrite deduplication and LRU `ModTime` refresh without extending the 24h TTL, reuses the UMID wait window for in-flight host-agent collection, and removes the Windows first-`LoadLibrary` `SKILLTRACE_CONFIG` initialization race.
