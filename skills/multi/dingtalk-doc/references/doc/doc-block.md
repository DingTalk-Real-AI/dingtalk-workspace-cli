# 块级编辑 Golden Route

## 普通路径

先读取最小必要范围并取得稳定 block ID：

```bash
dws doc +fetch --node <DOC_ID> --detail with-ids --scope section --start-block-id <KNOWN_BLOCK_ID> --format json
```

再按意图使用统一更新入口：

```bash
dws doc +update --node <DOC_ID> --command block_replace --block-id <BLOCK_ID> --content "新内容"
dws doc +update --node <DOC_ID> --command block_insert_after --after-block-id <BLOCK_ID> --content "补充内容"
dws doc +update --node <DOC_ID> --command block_delete --block-id <BLOCK_ID>
dws doc +update --node <DOC_ID> --command block_delete --block-id <BLOCK_A>,<BLOCK_B>,<BLOCK_C>
```

`block_delete` 的 `--block-id` 支持逗号分隔一次删除多个块。

`block-id` 必须来自真实 `+fetch --detail with-ids`、`+review` 或原子 block 列表返回。确认、写入与验证统一由 `+update` 处理，正常成功不追加整篇回读。

## 标题块例外

新增 heading 必须使用结构化插入，不能把 `# 标题` 作为 Markdown 传给 `block_replace`。例如在首块前新增一级标题：

```bash
dws doc block insert --node <DOC_ID> --heading "发布说明 v1.0" --level 1 --ref-block <FIRST_BLOCK_ID> --where before --format json
```

插入回执有稳定新 block ID 时，用 `dws doc block list --node <DOC_ID> --block-id <NEW_BLOCK_ID> --format json` 定点验证；回执只有插入 index 时，只执行一次 `dws doc block list --node <DOC_ID> --content-format jsonml --format json`，按该 index 验证 `blockType=heading`、`heading.level="heading-1"` 和标题文字。`block list` 没有 `--limit`，禁止 Help/试错；一次完整 JSONML 列表已满足结构验收时立即终止。CLI 写入仍使用数值参数 `--level 1`。修改现有标题才使用 `doc block update --block-id ... --heading ... --level ...`；不要用普通文字替换改变块类型。

## 富结构专家路径

只有需要 shortcut 未公开的 callout、分栏、复杂表格或 JSONML element 参数时：

1. 按需读取 [JSONML schema](format/doc-jsonml-schema.md) 或 [cookbook](format/doc-jsonml-cookbook.md)，不要两者都预加载；用户已明确结构时优先 cookbook 的可执行样例。
2. 读取精确 `doc block` leaf Schema，确认当前 flags。
3. 用原子 block 命令只改目标块；JSONML update 的 uuid 必须等于目标 block ID。

图片和附件不得手写临时 URL 或 OSS 请求，统一走 [`doc-media.md`](doc-media.md) 的 `+media-insert/+media-download`。删除与覆盖的确认以 Runtime gate 为准，示例不得预填 `--yes`。

## 深层嵌套逐层读取

顶层 `block list` 只返回一级块。要读取表格单元格内的段落或自研文档链接等深层嵌套内容，用 `--parent-id` 查询父节点的直接子节点，逐层下钻：

```bash
dws doc block list --node <DOC_ID> --format json
dws doc block list --node <DOC_ID> --parent-id <TABLE_BLOCK_ID> --format json
dws doc block list --node <DOC_ID> --parent-id <TABLE_ROW_BLOCK_ID> --format json
dws doc block list --node <DOC_ID> --parent-id <TABLE_CELL_BLOCK_ID> --format json
```

层级为 table→tableRow→tableCell→段落，每层用上一层返回的块 ID 作为 `--parent-id`：table 的子块是 tableRow，tableRow 的子块才是 tableCell，不能从 table 直接跳到单元格。下钻用默认格式：返回的 hetu 附件节点携带 `id/name/url`，可直接取链接 url；`--content-format jsonml` 不能与 `--parent-id` 同用（服务端不支持该组合，CLI 会在请求前拒绝），jsonml 仅用于不带 `--parent-id` 的顶层查询。该能力依赖服务端 `list_document_blocks` 的 parentId 支持；网关未注册 parentId 时传参会被忽略、仍返回顶层块，此时改用 `+media-list` 发现表格内可下载附件（见 [`doc-media.md`](doc-media.md)）。`+media-list` 返回的 `resourceId` 用于 `+media-download`，与 hetu 链接节点的 `id/url` 是两套标识，不要混用。

## 内嵌电子表格（sheet 块）

内嵌表格在 JSONML 中是 `cardType=hetu` 且插件类型为 zongheng（`metadata.type=application/x-alidocs-plugin-zongheng`）的 card 块，`workbookId` 即独立 axls 工作簿节点 nodeId，`uuid` 即 blockId。白板（draw）、附件（attachment）等插件同样以 hetu card 承载，按插件类型区分，不识别为表格。服务端 element 格式把这类块降级为 `blockType=unknown`（`unknown.rawType=card`）；CLI 在 `doc block list` element 输出出现 unknown/card 块时自动追加一次 jsonml 查询，把可寻址的内嵌表格（zongheng 插件且含 workbookId）识别为 `blockType=sheet` 并给出 `element.sheet.workbookId`（blockId/index 保持服务端原值）。非表格插件 card（白板/附件等）与缺 workbookId 的表格 card 保持 unknown 输出；补充查询失败时保留原输出并 stderr 警告。

```bash
dws doc block list --node <DOC_ID> --format json          # sheet 块显示 blockType=sheet + element.sheet.workbookId
dws doc block list --node <DOC_ID> --content-format jsonml --format json   # 原始 card 属性（cardType/workbookId/uuid）
```

写入 sheet 块必须先有 axls 工作簿：`dws sheet create` / `create-with-data` 取得 nodeId 后，`doc block insert --element '{"blockType":"sheet","sheet":{"workbookId":"<axls nodeId>"}}'`。缺 workbookId 服务端报 `Undefined block element` / `[Sheet.createCangjie] Argument workbookId expected string`；insert 响应回显 `blockType=unknown`、`newBlockIds=[]` 为服务端现状，块 id 以 block list 为准。

单元格读取与错误契约见 [doc-sheet.md](doc-sheet.md)。
