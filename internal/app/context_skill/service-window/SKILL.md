---
name: service-window
description: 钉钉服务窗文章数据与粉丝运营（灰度开放）。用户要查服务窗文章列表、阅读/点赞/评论指标与评论内容、解析钉钉文档链接，管理粉丝标签（列表、创建、删除、标签成员、批量打标/取消标签），按标签或分页查看服务窗关注人，或查自己关注的服务窗、收到的推送、可见文章时使用。本期不提供文章预览、草稿与发布。用户无需提及 service-window。
metadata:
  category: product
  requires:
    bins:
      - dws
---

# 钉钉服务窗（灰度）

服务窗命令按账号灰度开放：先以当前执行身份用 `dws schema service-window --summary --format json` 核对可用性。找不到命令或返回未开放时，核对所用 DWS 制品和当前登录身份的灰度资格，如实说明并停止，不要直连 MCP、HTTP API 或用 chat/ding 替代。

命中后按目标路由，参数、分页、写确认、圈人打标与错误恢复细则见[服务窗命令参考](references/service-window.md)。

| 用户目标 | 入口 |
| --- | --- |
| 查文章列表、按标题或时间找文章 | `dws service-window article list`（`--record-state`、`--created-by-me`、`--start-time`/`--end-time`） |
| 文章阅读/点赞/评论汇总 | `dws service-window article stat --record-id` |
| 指标触达用户列表或人数 | `dws service-window article metric-users` / `metric-user-count --metric VISIT\|LIKE\|COMMENT` |
| 文章评论内容 | `dws service-window article comments --record-id` |
| 解析钉钉文档链接 | `dws service-window article resolve-doc --doc-url` |
| 粉丝标签列表/创建/删除/标签成员 | `dws service-window tag list` / `create` / `delete` / `followers` |
| 批量打标或取消标签 | `dws service-window tag add-users` / `remove-users --tag-key --uids` |
| 我关注的服务窗、收到的推送、可见文章 | `dws service-window my accounts` / `messages` / `articles` |
| 管理员查服务窗关注人 | `dws service-window follower list` |

1. 组织与操作人由登录身份注入：不要向用户索要 `orgId`、`uid`、`operatorUid`，换组织用 `--profile`。`my messages` / `my articles` 用 `--account-id` 可选指定服务窗（真实值取 `my accounts` 返回条目的 `id`，不传聚合全部关注服务窗）；`--sw-account-id` 仅用于管理员侧命令（`article`/`tag`/`follower`）。不要拿 null 或名称顶替。
2. 写操作（`tag create/delete/add-users/remove-users`）先逐项确认参数再加 `--yes`；`tag delete` 不可恢复，必须让用户按标签名确认。
3. 业务命令使用 `--format json`，返回统一 `ServiceResult` 信封；`success=false` 按 `errorCode` 报告并给出下一步，不要盲目重试或换产品绕行。
4. 本期文章创作（`article preview`/`draft`/`publish`）未开放：用户要求写文章、预览或发布时如实说明能力未开放，不要伪造命令，也不要绕道 chat/ding 假装发布。
5. 对外回复不出现 `recordId`、`tagKey`、`swAccountId`、`uid`、`cursor`、`orgId`、Trace ID 等内部标识，用服务窗名、文章标题、标签名、姓名花名、人数等业务名称指代。
