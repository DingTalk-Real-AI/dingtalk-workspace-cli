---
category: Fixed
---

- Add an opt-in Windows telemetry startup experiment that contains a sender until its pipe handoff completes. Set `DWS_TELEMETRY_STARTUP_EXPERIMENT=guarded` to compare it with the default sender on machines affected by #1687.
