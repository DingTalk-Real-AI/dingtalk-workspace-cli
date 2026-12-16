---
category: Added
---

**`dws dev app permission data-scope get`**

- 新增只读命令，查询企业内部应用权限点的授权状态、已保存数据范围与待生效数据范围；调用网关工具 `list_dev_app_data_scopes`。可选 `--scope-value` 精确查一个权限点，不传查全部。
- `dim=user` 的条件原样保留策略 `ids[]`（内部 UID）；`users[]` 只返回查到的 `userId`，值是字符串工号，与 `scope get` 一致。两数组不按下标对应。
