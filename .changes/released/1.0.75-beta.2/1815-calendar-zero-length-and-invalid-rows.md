---
category: Fixed
---

- **Calendar zero-length reminders and invalid event rows** (#1815) — 日历汇总脚本 `calendar_today_agenda.py` 现保留 `start == end` 的生日、周年等零时长提醒（按半开窗口 `[start, end)` 过滤，支持日历本字段别名与冲突校验）；`dws calendar +conflicts` 与 `dws calendar +free-slots` 跳过零时长及倒序日程，避免 0 分钟伪冲突和空闲时段误切分；`list_calendar_events` 复用终态空占位归一化并通过 `result.invalidEventRows` 透传缺 `id` 异常行的原始行号，使严格汇总能准确标记 `complete=false` 并退出 1。
