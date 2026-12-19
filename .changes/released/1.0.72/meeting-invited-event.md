---
category: Added
---

- **Meeting invitation event** — `dws event +listen-meeting-invited` (equivalent
  to `dws event consume user_meeting_invited --flatten`) receives invitations
  addressed to the current user. The flattened output projects `room_id` for
  MeetingSDK join, `invite_time`, the optional `inviter_nick_name`, and the
  MeetingSDK credential group `sdk_app_id`/`sdk_app_uid`/`sdk_expire_time`/
  `sdk_token`. `sdk_token` is sensitive and emitted by default: pipe stdout
  directly into the joining process instead of logging or forwarding it, and
  treat the whole `sdk_*` group as absent when the server did not sign a
  credential. `corp_id` stays optional because invitations also reach members
  outside the meeting organization and meetings without an organization.
  Invitations exclude calendar-only invites; VoIP call invitations remain
  `user_voip_call_receive_invite`.