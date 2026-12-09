---
category: Changed
---

- **VoIP caller openDingTalkId** — `dws event consume
  user_voip_call_receive_invite --flatten` now projects
  `body.callerOpenDingTalkId` as the top-level `caller_open_dingtalk_id`
  field: the caller's openDingTalkId from the subscriber's perspective
  (prefix `D`). The field is omitted when the server does not provide it.
