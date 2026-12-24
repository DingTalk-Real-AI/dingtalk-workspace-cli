---
category: Fixed
---

- **OA approval revert in runtime Schema** (#1406) — `dws oa approval revert-task` and `dws oa approval revert-activities` are now registered in runtime Schema (`oa.revert_task`, write / medium; `oa.get_inst_revert_activities`, read), so Agents that gate writes on Schema `effect` can use approval revert.
