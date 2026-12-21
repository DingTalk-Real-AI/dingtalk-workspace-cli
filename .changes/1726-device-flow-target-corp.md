---
category: Fixed
---

- **auth login --device** (#1726) — 同时使用 `--device` 和 `--profile <corpId>` 时，CLI 现会提示设备授权无法预选组织，并在授权组织与目标组织不一致或无法确认授权组织时拒绝保存本次授权取得的 token，真正的组织预选仍需服务端支持。
