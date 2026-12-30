---
category: Fixed
---

- 指定原 Codex 会话续聊时，若写锁短暂占用，Local Runner 在发送前最多再检查一次原线程。仍被占用时停止续接，不另开会话或重发任务。
