# 钉钉服务窗命令参考

命令前缀统一为 `dws service-window`，随 CLI 按账号灰度开放（命中后才会出现在 `dws --help`）。未命中时 `dws service-window` 返回未知命令，先核对当前制品与登录身份的灰度资格。所有调用追加 `--format json`。命令树已发布到 Agent Schema；参数、约束或确认语义不确定时，优先读取精确 compact leaf Schema（`dws schema "service-window article stat" --compact`），仅在 Schema 不可用或与 Cobra 实际行为发生漂移时读取同一叶子的 `--help`。不要直接调用 MCP、HTTP API 或自行猜测工具名。

## 能力范围与前置条件

覆盖钉钉服务窗的四组能力（本期 16 个命令）：

- `article`：文档解析与文章数据统计（指标汇总、触达用户、触达用户数、评论、列表）。
- `tag`：粉丝标签管理（列表、创建、删除、标签成员）与批量打标/取消标签。
- `my`：当前用户本人视角（关注的服务窗、收到的推送、可见文章）。
- `follower`：管理员视角分页查看服务窗关注人，可按标签过滤。

**本期未开放文章创作：`article preview`（预览）、`article draft`（创建草稿）与 `article publish`（正文发布）均已下线**，因为正文素材（图片/视频/附件）的上传能力尚未就绪。用户要求写文章、预览效果或发布时，直接说明本期不提供文章创建与发布入口，不要伪造命令也不要绕道 chat/ding 假装发布。

前置条件：有效的登录身份（`dws auth status` 中 `token_valid=true`）。`article`、`tag`、`follower` 需要企业管理员权限（CRM 应用权限）；`my accounts`、`my messages` 只需登录身份，`my articles` 仍受阅读权限约束。遇到 `PERMISSION_DENIED` 时如实说明当前身份无该权限，换管理员身份或换管理员视角命令，不要反复重试。

Use when：用户要查看文章阅读/点赞/评论数据与评论内容、解析钉钉文档链接，管理粉丝标签、批量打标或按标签筛选关注人，或查自己关注的服务窗/推送/可见文章。

Avoid when：

- 查询企业内部部门、人员通讯录走 `dws contact`。
- 查询群会话、群成员、收发群消息走 `dws chat`；服务窗文章发布不等于群消息或 DING。
- 只发普通通知或审批走各自产品；本能力不含 OA 审批。
- 用户要写文章、预览或发布服务窗文章：本期未开放，如实告知即可，不要用其它产品替代。

## 意图路由

| 用户意图 | 命令 |
|---|---|
| 解析钉钉文档链接 | `dws service-window article resolve-doc` |
| 预览文章 / 保存草稿 / 发布文章 | **本期未开放**，如实告知用户 |
| 文章阅读/点赞/评论汇总 | `dws service-window article stat` |
| 某指标触达的 uid 列表 / 用户数 | `dws service-window article metric-users` / `metric-user-count` |
| 文章评论内容 | `dws service-window article comments` |
| 文章列表（含草稿） | `dws service-window article list` |
| 粉丝标签列表 / 创建 / 删除 | `dws service-window tag list` / `create` / `delete` |
| 标签成员 / 批量打标 / 取消标签 | `dws service-window tag followers` / `add-users` / `remove-users` |
| 我关注的服务窗 / 我收到的推送 / 可见文章 | `dws service-window my accounts` / `messages` / `articles` |
| 管理员查服务窗关注人 | `dws service-window follower list` |

## 执行规则

1. 身份由平台注入。`orgId`、`uid`、`operatorUid` 由 MCP 平台按登录身份解析，CLI 不暴露也不接受这些参数；需要换组织时用 `--profile` 重新指定身份，不要向用户索要组织 ID。
2. `my messages` / `my articles` 用 `--account-id` 可选指定服务窗，真实值取 `my accounts` 返回条目里的 `id`（不要拿 null 或名称顶替），不传则聚合查询全部关注服务窗；`--sw-account-id` 仅用于管理员侧命令（`article`/`tag`/`follower`，服务窗账号 corpId），不要用于 `my` 组，禁止猜测。
3. 文章创作本期下线：`article preview` / `article draft` / `article publish` 都不在命令树里，用户要求“先预览看看”“先存草稿再发”或“直接发一篇”时，说明本期不提供文章创建与发布入口，不要用其它产品（chat/ding/邮件）替代声称已发布。
4. 本期 `article` 组只有 `resolve-doc` 使用 `--doc-url`（解析钉钉文档链接必需，保留）；其余内容/封面/受众类参数（`--title`、`--content`、`--content-source`、`--cover`、`--push-scope`、`--tag-keys`、`--publish-mode`、`--schedule-time` 等随创作类命令一起下线）：除 `resolve-doc --doc-url` 外不要向用户征询标题、正文、封面、受众或定时时间，也不要尝试拼这些 flag。
5. 写操作全部 `confirmation=user_required`：`tag create/delete/add-users/remove-users` 必须先向用户逐项确认参数，确认后才加 `--yes`。`tag delete` 为 `destructive/high` 且不可恢复，删除前必须让用户用标签名确认。
6. `tag create` 同名标签已存在时返回 `duplicated=true` 与已有 tagKey：直接复用该 tagKey，不要重复创建。用户只给标签名称时，先 `tag list` 查到对应 tagKey，再按 tagKey 打标/查成员/删除；同名多条时必须让用户选。打标/取消标签的 `--uids` 为逗号分隔的用户 uid，服务端按数值数组接收，单次建议不超过 500 个；返回 `addedUids` / `skippedUids`（取消标签语义下 `addedUids` 表示成功取消）。
7. 分页：`article list` / `metric-users` / `comments` / `tag followers` / `my messages` / `my articles` 用 `--offset`（从 0 起）+ `--size`（默认 10，上限 200）；`follower list` 是游标分页，首次不传 `--cursor`，翻页传返回的 `nextCursor`，`--page-size` 默认 10，`--skip-count` 时 `total=-1`。`article list` 还支持 `--record-state PUBLISHED|DRAFT`（缺省已发布）、`--created-by-me`、`--start-time`/`--end-time`（RFC3339）；「我上周发的文章」这类问题用这些过滤，不要拉全量再人工筛。用户只给文章标题时，先 `article list` 找到 recordId，再去做 stat/comments。
8. 只读命令无需 `--yes`；`--dry-run` 只回显本地装配后的 `{tool, arguments, executed:false}`，不发起远端调用，不得把预览当真实执行。
9. 返回统一 `ServiceResult` 信封（`success`/`errorCode`/`errorMsg`/`result`），业务值为服务端原值，不要改写或推断 `recordId`、`tagKey`、`swAccountId`、uid 等标识（这些标识只在内部定位和传参用，对用户如何表述见下文〈对外表述〉）。空列表、0 是正常业务状态（如当前用户未关注任何服务窗），如实告知，不要重试或换产品绕行。
10. `success=false` 按 `errorCode` 报告：`PERMISSION_DENIED` 说明非管理员或无 CRM 权限；`ILLEGAL_SERVICE_WINDOW_ACCOUNT` 说明服务窗账号无法解析（`my` 组为 `--account-id`，管理员侧为 `--sw-account-id`），先用 `my accounts` 核对；`ARTICLE_NOT_FOUND` 说明 recordId 无效，先 `article list` 核对；`ILLEGAL_PARAM` 需修正枚举或分页参数。

## 对外表述（不透传内部标识）

`recordId`、`tagKey`、`swAccountId`/corpId、`uid`/`staffId`、`cursor`/`nextCursor`、`orgId`、Trace ID 都是服务窗内部标识：只在命令行参数和内部续操作中使用，**不要出现在给客户的回复里**。

- 指代对象一律用业务名称：服务窗用名称（`my accounts` 的 `name`），文章用标题+发布时间，标签用标签名，人用姓名/花名（`follower list` 的 `name`/`alias`），规模用人数/条数。
- 让用户做选择时给业务清单，不给 id 清单：❌“swAccountId=2203833957 / 2261741698 选哪个”；✅“找到 3 个服务窗：五常街道服务平台、福利休闲吧、XX，查哪一个？”
- 内部 id 自己保留跨轮使用即可，不必向用户复述；上下文丢了就按名称/标题/日期重新定位（`my accounts`、`article list`、`tag list`），**不要要求用户提供 recordId/tagKey/uid**。
- 成功回执只讲业务结果：✅“已按阅读数据圈到 1,234 人，「aaa」标签新增 1,231 人、跳过 3 人。”；❌“recordId=9001, tagKey=abc”。
- 圈人与打标只报批次与数量：不要贴 uid 列表、cursor 或 tagKey。
- 错误回执给业务解释 + 下一步（如“当前账号没有服务窗管理权限，需管理员开通 CRM 应用权限”）；`errorCode` 与 Trace ID 只在用户要排查或明确索取时提供。
- 例外：用户自己给出 id（如“删掉 tagKey abc-uuid”）或明确要求导出内部标识时，原样使用并回显，同时说明这是内部标识、不适合对外分发。
- 回复前自查：最终答案里不应出现 `recordId`、`tagKey`、`swAccountId`、`uid`、`cursor`、`orgId` 等字样或一串 uuid；出现就换成业务名称再发（用户主动给出的除外）。

## 用户要求写文章 / 预览 / 发布时

`article preview` / `article draft` / `article publish` 本期全部下线，命令树只有只读的文章数据查询与标签写操作：

1. **先说明限制**：本期不提供文章预览、草稿保存与发布入口，只能查已有文章的数据与评论、管理粉丝标签。
2. **不要虚构参数**：不要征询标题、正文、封面、受众或定时时间，也不要用 `article preview` 之类的命令试探。
3. **不要绕道冒充**：不得用 chat/ding/邮件等其它产品替代，也不要声称“已发布/已推送”。
4. **给可行替代**：如用户关心效果，说明等素材上传能力就绪后恢复；期间可提供阅读/点赞/评论数据查询与按指标圈人打标。

## 圈人打标动线（按指标圈人 → 打标）

用户说“把看过/点赞/评论过某篇文章的人打上某标签”时，按这个顺序走：

1. **定位文章**：用户只给标题/日期时先用 `article list` 找 recordId（用 `--start-time`/`--end-time`、`--created-by-me` 缩范围）；多篇命中先让用户选。
2. **选指标取人**：`article metric-users --record-id <id> --metric VISIT|LIKE|COMMENT`，用 `--offset` + `--size`（≤200）翻页到 `hasMore=false`。先看返回的 `total` 判断规模，再决定要不要分批。只要“评论过的人”就用 `--metric COMMENT`，不必拉评论内容。口径：VISIT 是阅读去重人数，没有“阅读时长”维度，用户提时长时说明只能用 VISIT 近似。
3. **准备标签**：`tag list` 找同名 tagKey；没有就 `tag create --name <标签名>`（同名已存在返回 `duplicated=true` 与已有 tagKey，直接复用）。
4. **批量打标**：`tag add-users --tag-key <key> --uids <a,b,c>`，单次建议不超 500 个 uid；超过就按批次连续调用，并汇总每次的 `addedUids`/`skippedUids`（CLI 会自动去重保序）。“取消该标签”用 `tag remove-users`，语义相同。
5. **校验与后续触达**：`tag followers --tag-key <key>` 核对人数；后续定向触达依赖发布能力，`article publish` 本期未开放，打标完成后如实说明，不要承诺推送。

打标链路全是写操作（`tag create` 为 `write/low`，`tag add-users`/`remove-users` 为 `write/medium`，`tag delete` 为 `destructive/high`）：未获用户确认前不要加 `--yes`；删除前必须用标签名确认。

## 能力边界（本期不提供，不要承诺）

- **文章创作类命令本期全部下线**：`article preview` / `article draft` / `article publish` 未开放，命令树只有只读的 `article resolve-doc/stat/metric-users/metric-user-count/comments/list`；正文素材（图片/视频/附件）上传能力就绪后才恢复，届时再开放标题/正文/封面与受众参数。
- **未读数**没有接口：`article stat` 只给已读 UV/PV（`visitUv`/`visitPv`）；需要“未读”只能用关注人数粗算并说明口径。
- **指标只有 VISIT/LIKE/COMMENT**：访问时长（如“看了超 30 秒的用户”）、转发行为都没有对应 metric；`article stat` 返回的 `unsupportedMetrics` 会列出服务端撑不起的指标。被问到时如实说不支持，可用 VISIT 全量替代但必须讲清口径不同。
- **“我”侧只有关注服务窗、收到的推送、可见文章**：不支持按日期段查“我自己的留言/留言回复/点赞”；`article comments` 是文章维度全量评论，不是本人行为。
- **文章链接**：文章列表/可见文章返回 recordId、标题、摘要、封面与发布时间；若返回 `url`（文章详情页链接）可直接发给用户，未返回时告知需在服务窗后台/客户端查看，不要拼造 URL。
- **服务窗管理员卡片通知**（官方功能号推送）不在本能力内。

## 标准流程

```bash
# 1. 查标签与关注的服务窗
dws service-window tag list --format json
dws service-window my accounts --format json

# 2. 回读文章数据
dws service-window article list --record-state PUBLISHED --format json
dws service-window article stat --record-id 123 --format json

# 3. 按标签运营（写操作需用户确认后加 --yes）
dws service-window tag add-users --tag-key <tagKey> --uids 1001,1002 --yes --format json
dws service-window tag followers --tag-key <tagKey> --format json
dws service-window follower list --page-size 20 --skip-count --format json
```

## 安全与确认

- 读命令 `effect=read`、`risk=low`；`tag create` 为 `write/low`，`tag add-users/remove-users` 为 `write/medium`，`tag delete` 为 `destructive/high`。本期没有文章创作类写命令。
- 所有写操作均在获得用户确认后才加 `--yes`；`--dry-run` 只回显本地装配后的请求，不发起远端调用。
