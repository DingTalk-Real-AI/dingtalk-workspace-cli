---
category: Removed
---

- **Meeting member joined identity fields** — `user_meeting_member_joined`
  flattened output no longer carries `member.user_id` or `member.corp_id`;
  `member` keeps only the required `join_time` and the optional `nick_name`.
  The server no longer resolves the joining member's staffId in the meeting
  organization, so joins by members outside that organization are delivered
  instead of dropped. Read the meeting organization from the top-level
  `corp_id`.