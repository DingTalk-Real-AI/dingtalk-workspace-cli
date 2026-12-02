# 数据分析

> 本场景所有 recipe 均为 full。

**问数输入与回复硬约束（含写表/看板所需计算）**

- 仅在数据来源确认是 AI 表格时使用本问数流程；先确认并定位 Base，来源不明先澄清，不把文档、在线电子表格或普通数据库默认当作 AI 表格。
- 逐字复制用户本轮原问题作为 `-q` 的值，保留链接、时间、条件和输出要求；不得概括、拆句、删减条件或补入年份。只做必要的 shell 转义，shell 转义后解析出的参数必须与原文一致；提交前逐字核对，不把原问题改成自己拟定的分析步骤。
- CLI 去除首尾空白后，`-q` 最多 500 个 Unicode 码点；超限时停止调用，请用户重新提供不超过上限且保留必要条件的问题，不自行截断、删改或拆问。
- 禁止补充工具未给出的因果解释，即使加上“可能”“推测”也不允许。结果同时出现两个现象不代表存在因果关系；例如工具只说“部分设备缺少检修日期”，不能改成“人员不足导致漏检”。用户问原因而工具未给依据时，只说明“结果未提供原因依据”。
- 发送最终回复前逐句对照本轮已完成的工具结果；数字、统计口径和事实含义必须一致，可以删减，不增加原因、修饰或全称判断；找不到依据的句子删除，不以常识补齐。pending 仍只按原 askId 续等，不为改写问句重新提交。

用户原句：“按季度统计设备检修次数，分别列出东区和西区，并保留没有记录的季度。”

```bash
dws aitable ask -d <baseId> -q '按季度统计设备检修次数，分别列出东区和西区，并保留没有记录的季度。' --format json
```

| Recipe | 行动指南（固定路线） |
|--------|-------------------|
| read-aitable | 1. 已确认的 `baseId`/`tableId` 直接复用；未知时用 `aitable base search --query "<表格名>"` 唯一定位<br>2. **按意图区分分析与非分析**：<br>　　• 自然语言问数（含写表/看板所需计算、单表统计和复杂分析）第一步执行 `dws aitable ask -d <baseId> -q '<原问题>' --format json`；默认 Markdown 仅供人工展示。JSON `outcome=pending` 或 `data.status=pending` 时只按 `meta.operation.next_command` 用同一 `askId` 续等并保持 JSON，不重新提问、不降级；缺少续等命令则保留 pending 并说明缺口。pending 退出码 0 仅表示受理非完成。全局 `--timeout` 默认 30 秒，长问题/续等可显式 `--timeout 90`，不承诺服务端固定返回时限<br>　　• 仅明确要求执行已写 SQL/指定底层命令时可直达；普通分析只有 ask 明确失败且非认证/权限拒绝时才说明原因、按原意图降级：单表直接聚合用 `record stats` / `record group-stats`，复杂服务端分析用 psql。任一入口认证/权限失败均停止并修复认证/权限，不跨入口规避；超时或状态未知不作为明确失败<br>　　• 选用 psql 时读 `aitable-psql.md`，固定同一 DWS 入口，按 `psql -l` → `psql -t` → 使用返回的 `Name` 执行 `LIMIT 3` 最小查询 → 正式只读 SQL；输出 PostgreSQL 表格文本，不加 `--format json`<br>　　• 非分析的原始记录筛选、排序、Top N、预览或字段投影 → `aitable record query --limit 30 [--filters ...] [--sort ...]`；已获用户明确许可的完整逐行明细或逐条业务操作 → `aitable field get` 取必要 `fieldId`，再服务端过滤的 `aitable record query --all --page-limit 0 --field-ids ...`；均不必 ask，也不触发 psql 降级门禁<br>　　• 完整导出 → `aitable export data`<br>3. 使用 record query 时检查 `hasMore/complete/partial`；使用 psql 时检查返回行数与截断提示；不得把任何原始记录用于本地心算/等价分析。下游记录操作仍取真实 `recordId`，未返回时按已确认唯一键定向查询，不用名称或行号代替<br>4. 仅依据已完成的服务端结果总结，不补算数字或推断 |
| generate-data-report | 1. 确认 baseId 后，自然语言分析（含写表/看板计算）第一步执行 `dws aitable ask -d <baseId> -q '<原问题>' --format json`；默认 Markdown 仅供人工展示。JSON `outcome=pending` 或 `data.status=pending` 时只按 `meta.operation.next_command` 用同一 `askId` 续等并保持 JSON，不重新问、不降级；缺少续等命令保留 pending 并说明缺口。pending 退出码 0 仅受理非完成；全局 `--timeout` 默认 30 秒，长问题/续等可显式 `--timeout 90`，不承诺服务端固定返回时限<br>2. 仅明确执行已写 SQL/指定底层命令可直达；普通分析只有 ask 明确失败且非认证/权限拒绝才说明原因并按原意图降级：单表直接聚合用 stats/group-stats，复杂服务端分析用 psql；psql 的发现、最小查询、只读和文本格式边界同 read-aitable。超时或状态未知不作为明确失败；任一入口认证/权限失败均停止并修复认证/权限，绝不跨入口规避；psql 失败不降级为全量记录读取或本地分析<br>3. 结论和数字引用已完成的服务端结果；需补充或复核的自然语言问题仍先 ask，不自行拆 SQL 跳过入口。禁止 `record query --all` 后以 Python、jq、JavaScript、电子表格或 Agent context 心算/计算；本地工具仅可格式化、展示或绘图，不合并计算结果。下游记录更新/标注仍获取真实 recordId<br>4. 随后 `doc create --name "<报告名>" --content "<分析报告>"`，不以 pending 结果宣称报告分析完成 |
| create-aitable-record | **追加到已有表**（CSV/XLSX/XLS）→ `dws aitable +import-file --base-id <baseId> --file <file> --table-id <tableId> --field-mapping '{"目标字段名":"源列名"}'`；先 `field list` 读目标表字段，映射的键逐字使用读回的字段名、值使用源文件表头原文；映射只包含用户指定的列，以及名称、含义和单位都一致的同名列（同名列不需要用户点名，默认一并映射，也不为此反问，用户明确说只导入某几列时才排除），其余源列不导入、目标字段留空；用户已给出映射时直接执行，不再反问；源表头不确定时，用`python3 <本 Skill 目录>/scripts/read_import_headers.py <文件>`（按本 Skill 的实际路径替换）（多 Sheet 时用 `--sheet <工作表>` 指定，并在导入时用 `--src-sheet-name` 传入同一名称）；只读取源文件表头行，不读取数据行；该脚本只支持 CSV/XLSX 的首行表头；其他格式、表头不在首行或无法仅取表头时停止并请用户提供源表头，读到的内容只用于确定映射，不用来写入、改写或补全导入数据，也不逐行 `record create`；先触发 Runtime 确认门禁，结果未知时只读核对目标数据、不重放<br>**已有结构化记录写入**：仅此场景使用 `python scripts/import_records.py <baseId> <tableId> records.json [batch_size]`（记录已按目标 fieldId 和类型组织；不作为文件追加导入的替代路线）<br>单条/少量：1. `aitable base search --query "<表格名>"` → 取 `baseId`/`tableId`<br>2. `aitable field get --base-id <baseId> --table-id <tableId>` → 取 `fieldId` 与类型<br>3. `aitable record create --base-id <baseId> --table-id <tableId> --records '[{"cells":{"<fieldId>":"值"}}]'` |
| update-aitable-record | 1. `aitable base search --query "<表格名>"` → 取 `baseId`/`tableId`<br>2. `aitable record query --base-id <baseId> --table-id <tableId>` → 取 `recordId`，**先展示让用户确认**<br>3. `aitable record update --base-id <baseId> --table-id <tableId> --records '[{"recordId":"<recordId>","cells":{...}}]'` |
| search-aitable-template | 1. `aitable template search --query "<关键词>"` → 取 `templateId`<br>2. 用户选定<br>3. `aitable base create --name "<表格名>" --template-id <templateId>` → 取 `baseId` |
