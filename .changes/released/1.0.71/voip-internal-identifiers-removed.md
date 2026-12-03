---
category: Removed
---

- **VoIP internal identifiers removed** — the flattened VoIP invite output no
  longer emits `org_id` or `target_uid`. Both were transport-internal identity
  fields; the subscribing user already has their own identity and the callee
  is available as `callee_uid`. Confirmed by author review that no consumer
  of the VoIP event flatten output depends on them.
