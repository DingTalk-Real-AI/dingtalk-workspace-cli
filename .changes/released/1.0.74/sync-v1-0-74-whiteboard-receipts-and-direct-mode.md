---
category: Changed
---

- **Whiteboard committed write receipts and host direct mode** — Whiteboard write and image insertion commands consume committed write receipts with targeted `--revision` readback, fail closed without automatic replay on unknown or conflicting receipts, retain legacy overwrite compatibility, and support direct create/edit mode without preview or secondary confirmation when explicitly invoked with `DWS_AGENT_PRODUCT=qwenwork`.
