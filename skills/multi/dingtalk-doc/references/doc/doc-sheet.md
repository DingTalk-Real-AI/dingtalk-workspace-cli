# 文档内嵌电子表格读取

## 寻址方式

文档内嵌表格（sheet 块）不是独立文档节点，而是宿主 adoc 内的 card 块：

- JSONML 形态：`["card",{"cardType":"hetu","workbookId":"<axls nodeId>","sheetId":"<可空>","metadata":{"type":"application/x-alidocs-plugin-zongheng"},"uuid":"<blockId>"}]`
- 识别按插件类型区分：仅 `metadata.type=application/x-alidocs-plugin-zongheng` 的 hetu card 是内嵌表格；白板（draw）、附件（attachment）等插件同样以 hetu card 承载，不识别为表格。
- `workbookId` 是独立寻址标识，等于 axls 工作簿节点 nodeId，可直接作为 `dws sheet` 命令的 `--node` 入参。
- `uuid` 即 blockId，可用于 `--block-id` 定位（已知块走服务端按块定位，不全量扫分页）。
- `doc block list` 默认 element 输出会把可寻址的内嵌表格（zongheng 插件且含 workbookId）识别为 `blockType=sheet` 并带 `element.sheet.workbookId`（见 [doc-block.md](doc-block.md)）；缺 workbookId 的表格卡片与其他 hetu 卡片保持 unknown。`doc read` 默认 markdown 对 card 块输出 `[]`，单元格数据不内联 markdown/jsonml，需按 workbookId 单独拉取。

## 读取方式

首选一体化入口：

```bash
dws doc sheet read --node <DOC_ID> --format json
dws doc sheet read --node <DOC_ID> --block-id <BLOCK_ID> --format json        # 多个内嵌表格时必填
dws doc sheet read --node <DOC_ID> --sheet-id <SHEET_ID_或名称> --range A1:C10 --format json
dws doc sheet read --node <DOC_ID> --range "表名!A1:C10" --format json        # 表名前缀优先于 --sheet-id
dws doc sheet read --node <DOC_ID> --value-render-option raw_value --format json
```

输出为统一信封（`ok/outcome/data`），`data` 回显 `nodeId/blockId/workbookId/sheetId/sheetName`（实际读取目标），并含 `cells` 二维数组（表头+数据行）、`rowIndices/colIndices`、`hasMore/returnedRange/resolvedRange/truncationReasons` 完成度字段。`--range` 带 `表名!` 前缀时前缀优先于 `--sheet-id`（与 `sheet range read` 契约一致），回显与实际读取的工作表一致。缺省读第一个工作表全部非空数据；取值口径与 `dws sheet range read` 一致（`formatted_value` 默认 / `raw_value` / `formula`）。单次最多 30000 单元格，`hasMore=true` 时按 returnedRange 显式续读。空工作表返回合法 `cells:[]`；回包缺 cells 二维数组报 `MCP_TOOL_ERROR`，不伪成功。

手工等价路径（理解寻址用）：

```bash
dws doc block list --node <DOC_ID> --content-format jsonml --format json   # 取 card.workbookId
dws sheet list --node <workbookId> --format json                            # 枚举工作表
dws sheet range read --node <workbookId> --sheet-id <SHEET_ID> --range A1:C4 --format json
```

多工作表经 `sheet list` 枚举；合并单元格结构不随 range read 返回，用 `dws sheet info --node <workbookId> --sheet-id <SHEET_ID> --format json` 读 `mergedRanges`；公式默认读格式化值，`--value-render-option formula` 读公式文本。

## 写侧前置

```bash
dws sheet create-with-data --name "工作簿" --sheets '[{"name":"表名","columns":["列1","列2"],"data":[["a",1]]}]' --format json   # 取得 nodeId
dws doc block insert --node <DOC_ID> --element '{"blockType":"sheet","sheet":{"workbookId":"<nodeId>"}}' --format json
```

`workbookId` 必填；裸 `{"blockType":"sheet"}` 报 `Undefined block element`。insert 响应回显 `blockType=unknown`、`newBlockIds=[]` 为服务端现状，块 id 以 block list 为准。写读闭环：插入后用 `doc sheet read` 读回校验。

## 错误码契约

| 错误码 | 退出码 | 触发条件 | 处置 |
|---|---|---|---|
| `SHEET_NOT_FOUND` | 1 | 文档无内嵌表格块；或 --sheet-id/range 表名前缀指定的工作表不存在；或工作簿无工作表 | 先 block list 确认 sheet 块；sheet list 核对工作表 |
| `INPUT_MISSING_PARAM` | 3 | 多个内嵌表格块未传 --block-id | message 列出候选 blockId/workbookId，统一信封 error.details.candidates 同带候选，指定后重试 |
| `RESOURCE_NOT_FOUND` | 1 | --block-id 指定的块不存在 | block list 核对 blockId |
| `INPUT_INVALID_PARAM` | 3 | --block-id 指定的块不是内嵌表格卡片（白板/附件等其他 hetu 卡片或普通块） | 选 blockType=sheet 的块 |
| `EMBEDDED_SHEET_NOT_ADDRESSABLE` | 1 | 表格卡片缺 workbookId，服务端未给独立寻址标识 | 暂不支持读取；在钉钉文档中打开查看，持续出现联系服务端排查 |
| `MCP_TOOL_ERROR` | 1 | get_cell_infos 回包无效（null/缺 cells/行或单元格类型错误）；或解包后业务判错（success:false/errorCode） | 确认目标可访问后重试；持续出现联系服务端 |
| `AUTH_*` / `NETWORK_*` / `MCP_*` | 沿用 | sheet 通道自身权限/网络/服务错误 | 沿用既有分类处置，不吞错 |

所有不支持场景均返回明确错误码与提示，不静默、不空结果、不伪成功。

## 不支持场景兜底

- 缺 workbookId 的内嵌表格：CLI 无法寻址读取，打开文档人工查看；不要伪造空数据。
- 非表格 card（白板/脑图等）：走对应产品命令（`doc whiteboard` 等），不适用本入口。
- 独立 axls 在线表格（非内嵌）：直接 `dws sheet range read --node <axls nodeId>`。