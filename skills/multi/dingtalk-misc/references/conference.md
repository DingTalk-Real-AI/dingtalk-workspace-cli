# 视频会议（conference）

命令前缀统一为 `dws conference`，为顶层公开产品命令，可直接通过 `dws conference --help` 与各叶子命令调用。所有调用追加 `--format json`。命令契约已发布到 Agent Schema；参数、约束或分页语义不确定时，优先读取精确 compact leaf Schema（`dws schema "conference member list" --compact --format json`），仅在 Schema 不可用时读取同一叶子的 `--help`。不要直接调用 MCP、HTTP API 或自行猜测工具名。

## 能力范围与边界

当前提供视频会议参会人名单查询能力（`list_meeting_members`，由钉钉视频会议云端 MCP 服务承载）：

- **查询范围**：支持查询六个月内进行中（`ONGOING`）与已结束的历史会议（`ENDED`）。
- **输入标识**：支持 `--room-code`（会议号）、`--conference-id`（会议实例 ID，可与 `dws event` 会议事件的 `room_id` 串接）或 `--next-token`（分页游标），三者至少提供其一。
- **权限范围**：目标操作人身份由服务端按当前登录态自动注入（会议创建人及实际入过会且未被踢出的参会人可查询），调用方不传 uid；无权限时服务端返回权限错误。
- **去重与返回字段**：统计实际入过会的钉钉账号参会人，同一人多端入会或会中掉线重入自动去重，仅返回参会人的 `openDingTalkId` 与 `nickname`，不返回 `userId`/`uid`。

Use when：用户提供会议号或会议实例 ID，需要查看六个月内进行中或已结束视频会议的参会人名单，或继续分页拉取参会人列表。

Avoid when：

- 预约日程、订会议室、查闲忙或查看日历日程上的受邀人列表 → 走 `dingtalk-calendar`（日程参会人用 `dws calendar +attendee-list`）。
- 读取会议纪要、摘要、逐字稿或发言人总结 → 走 `dingtalk-minutes`。
- 实时监听会议开始、成员入会、会议结束或会议邀请 → 走 `dingtalk-event`（见 `event-meeting.md`）。
- 开启或关闭个人 1v1 VoIP 通话纪要自动开启 → 走 [voip.md](voip.md)（`dws voip minutes auto-start`）。
- 发起实时视频会议或进行会中音视频控制 → 当前 CLI 不提供，请在钉钉客户端操作。

## 意图路由

| 用户意图 | 命令 |
|---|---|
| 按会议号查询参会人名单 | `dws conference member list --room-code 123456789 --format json` |
| 按会议实例 ID 查询参会人名单 | `dws conference member list --conference-id "<CONFERENCE_ID>" --format json` |
| 继续拉取下一页参会人 | `dws conference member list --next-token "<NEXT_TOKEN>" --format json` |

## 执行规则

1. **只读免确认**：`dws conference member list` 为只读操作（`confirmation=not_required`），可直接执行，也支持 `--dry-run` 预览请求参数。
2. **输入规范**：`--room-code` 自动清理空格与连字符（如 `"123 456 789"` / `"123-456-789"`）；`--max-results` 范围 `1~100`，默认 `50`。
3. **游标分页**：读取统一信封中的 `meta.pagination.endpoint_exhausted` 与 `meta.pagination.next_token`。当 `endpoint_exhausted=false` 且存在 `next_token` 时，原样通过 `--next-token` 请求下一页；`endpoint_exhausted=true` 表示已拉取完毕。
4. **字段口径**：`data.meetingStatus` 区分 `ONGOING`（进行中）与 `ENDED`（已结束）；`data.totalCount` 为去重后的实际入会钉钉账号总参会人数；`data.members` 为当前页参会人列表，每项仅包含 `openDingTalkId` 和 `nickname`。空数组是合法成功结果。
5. **异常处理**：收到无权限或会议不存在错误时，如实向用户反馈并核实会议号及当前登录账号（可用 `dws profile list --format json` 确认组织/账号），不猜测或换用其他命令伪造参会人名单。

## 标准流程

```bash
# 1. 按会议号拉取首页参会人
dws conference member list --room-code 123456789 --max-results 50 --format json

# 2. 若 meta.pagination.endpoint_exhausted 为 false，使用返回的 next_token 翻页
dws conference member list --next-token "<NEXT_TOKEN>" --format json
```
