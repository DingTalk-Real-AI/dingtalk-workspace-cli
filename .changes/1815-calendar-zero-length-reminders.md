---
category: Fixed
---

- **Calendar zero-length reminders** (#1815) — 日历 Skill 汇总脚本 `calendar_today_agenda.py` 现保留开始与结束时间相同的生日、周年等零时长提醒（落在查询窗 `[start, end)` 内即计入），不再将其判为无效并把汇总标记为不完整；`dws calendar +conflicts` 不再把零时长提醒报告为 0 分钟冲突，`dws calendar +free-slots` 也不再因零时长提醒把连续空闲时段切成两段。
