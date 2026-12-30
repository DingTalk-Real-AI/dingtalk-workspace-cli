---
category: Fixed
---

- **OA required CalculateField precheck** (#1784) — Skill 发起预检会保留必填计算公式并写入 `blockers`，提示改用钉钉客户端；覆盖表单、明细和套件中的公式。非必填公式仍跳过。`create-instance` 仍只转发请求，服务端 `required error` 仍是创建边界。
