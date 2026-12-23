// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import "strings"

func contextSourceCommandExamples(path string) []string {
	switch path {
	case "ec mkdir":
		return []string{
			"dws ec mkdir --name '文档知识' --source https://alidocs.dingtalk.com/i/nodes/<文档ID>",
			"dws ec mkdir --name '待办与邮件知识' --sources-file ./sources.json",
		}
	case "ec add-resource":
		return []string{
			"dws ec add-resource --context-set <空间ID> --source https://alidocs.dingtalk.com/i/nodes/<文档ID>",
			"dws ec add-resource --context-set <空间ID> --sources-file ./connector-sources.json --dry-run",
		}
	default:
		return []string{
			"dws ec source validate --sources-file ./sources.json --local-only",
			"dws ec source validate --context-set <SC空间ID> --sources-file ./sources.json",
		}
	}
}

func contextSourceCommandExampleText(path string) string {
	return "  " + strings.Join(contextSourceCommandExamples(path), "\n  ")
}

const contextSourceInputDescription = `本地 UTF-8 JSON 来源数组。普通来源填写 sourceType、platform、sourceIds（资源 ID 字符串数组）。
DINGTALK：DOCUMENT=文件节点 dentryUuid；KNOWLEDGE_BASE=优先取 wiki space list 的 workspaceId；DOCUMENT_DIRECTORY=目录节点 dentryUuid，可加 workspaceKey；IM=会话ID；FLASH_NOTE=听记原始 uuid；TODO=正整数 taskId；APPROVAL=processInstanceId；CALENDAR=事件ID与配套 calendarId；MAIL=邮件ID与配套 mailboxId。下方推荐的取值方式不改变已有入参规则。
MAIL 示例：{"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"<邮箱ID>","sourceIds":["<邮件ID>"]}。邮件 ID 直接填数组，不写字符串化 JSON。按文件夹选邮件时改用 folderIds 数组，可加成对 RFC3339 startDateTime/endDateTime。
FEISHU：sourceType=FEISHU_ARCHIVE，resourceDomain=DOCUMENT/WIKI/CHAT/MINUTES/CALENDAR，sourceIds 填该领域资源ID。DOCUMENT 必填 documentType（doc/docx/sheet/bitable/slides/file）；CHAT 可加 chatType（GROUP/P2P）与归档起点 startDateTime，提供起点时必填 chatType；CALENDAR 必须加 calendarId，可改用 startDateTime/endDateTime 范围。
BUSINESS_SYSTEM：DOCUMENT/KNOWLEDGE_BASE 的 sourceIds 填已配置业务资源ID，不能与其他平台混建。
企业或团队 Dataset 的钉钉来源可逐项填写 sourceUid（用于读取该来源的成员原生数字 UID，64 位正整数）。省略时按本人接入。为其他成员接入需要同组织超级管理员权限，群聊支持此方式，单聊请按本人接入。
CLI 自动映射原接口字段，不接受调用者身份、凭据或正文。每项 sourceIds 为1～100项；普通钉钉与业务系统逐ID展开，展开后总来源最多100项，文件最多4MiB。原始资源ID与接入后 sourceScopeId 不同。`

const contextSourceManifestHelp = `

--sources-file 格式（创建、添加、校验共用）：
` + contextSourceInputDescription + `

推荐的来源 ID 取值方式
- 先用 dws ec ls 找到已有目标空间，将其 ID 填入 --context-set。sourceIds 填选中的原始资源，sourceScopeId 留给接入后的状态查询。
- 整库用 dws wiki space list --type orgWikiSpace，优先取 wikiSpaces[].workspaceId，可与同条 spaceUrl 的库标识核对。只导入一篇文档或一个目录时，改选对应节点。
- 文档、在线表格、AI 表格或钉盘文件取文件节点 dentryUuid。dws drive search 的 fileId 和 dws wiki node list 的 nodeId 可与原文链接的节点标识核对。目录取目录节点 ID，可从 dws drive list 区分 fileId 与数字 dentryId。空间 ID、父目录 ID、表内 sheetId/tableId 用于其他操作。
- 群聊优先取 dws chat search 的 groups[].openConversationId。单聊可用 dws chat +recent-conversations 查找本人参与的会话，按回包原样使用 conversationId。
- 听记取 dws minutes list all 的 itemList[].uuid。审批用 dws oa approval list-submitted 的 processInstanceId，待办用 dws todo task list 的 taskId。
- 日程优先使用选源结果中的 calendarId 和 eventId。dws calendar 的 primary 是查询别名，需从同一日程的可信结果补齐真实日历 ID 和事件 ID。
- 邮件可用 dws mail message search 或 dws mail folder list 查找候选。分别核对原始邮件 ID 或文件夹 ID，以及选中邮箱对应的 mailboxId。邮箱列表里的 email、emailUid 只有在确认映射后才用作 mailboxId。
- 飞书按资源域取该平台的原始 ID。业务系统按已配置连接器的选源结果取 ID。本地文件用 ec put 或 ec put-batch。

同一资源返回多个候选 ID 时，优先用原始链接或同产品详情查询确认资源类型和归属，能确认的 ID 原样传递。缺关键字段时说明缺项。--local-only 只检查清单格式。

待办与邮件可以写在同一份 sources.json 中：
[
  {"sourceType":"TODO","platform":"DINGTALK","sourceIds":["123456","234567"]},
  {"sourceType":"MAIL","platform":"DINGTALK","mailboxId":"<邮箱ID>","sourceIds":["<邮件ID1>","<邮件ID2>"]}
]
TODO 的每个 taskId 展开为一项来源；MAIL 的多个邮件保留为同一邮箱的一项选择。
指定来源所属成员的示例：
[{"sourceType":"DOCUMENT","platform":"DINGTALK","sourceIds":["<真实文档ID>"],"sourceUid":123456789}]
用 ec source validate --sources-file ./sources.json --local-only 检查清单结构，接入权限由服务端校验。
回执 requestIndex 按展开后的顺序从0编号；不要把来源项数与邮件/文档总数混为一谈。
旧清单仅兼容读取；同一项不得混用 sourceIds 与旧字段。公开文档/知识库可用
accessMode=PUBLIC_PUBLISHED、publicLink={"url":"<公开HTTPS链接>"}，无需虚构资源ID。
--source 仅接受钉钉 adoc 文档链接；其他来源一律使用 --sources-file。
仅本地文件可先执行 dws ec mkdir --name <空间名>，再用 ec put 上传。
接入受理不等于学习就绪；查询状态的 --source-id 要填回执 sourceScopeId，而不是原始 taskId/邮件ID。
`

const contextConnectorSourceInputDescription = `连接器文档单独写入 JSON 数组，每篇一项：sourceType=EC_CONNECTOR、platform=OPEN_PLATFORM、selection 为字符串映射。先用 dws ec connector ls 获取实例、工具和输入 Schema，再用 dws ec connector call 调用 list_resources 选源。selection 中的 connectorId、instanceId 取目录实例，businessGroupId 取该列表工具的 groupId，expectedCapabilityVersion 取该工具版本的十进制字符串，resourceLocator 取选中文档的原值，name 取选中文档返回的非空 displayName，pickerRefs 为选源时的 selectedPath 数组序列化一次后的字符串（零层填 "[]"）。需要菜单时保留 menuKey。`

const contextConnectorSourceExample = `[
  {"sourceType":"EC_CONNECTOR","platform":"OPEN_PLATFORM","selection":{"connectorId":"yuque","instanceId":"default","businessGroupId":"documents","expectedCapabilityVersion":"10","resourceLocator":"<选中文档返回的 resourceLocator>","name":"<选中文档返回的 displayName>","pickerRefs":"[{\"key\":\"repoId\",\"optionRef\":\"<候选引用>\"}]","menuKey":"PERSONAL"}}
]`

const contextConnectorSourceHelp = `

添加连接器文档
` + contextConnectorSourceInputDescription + `
- 语雀个人知识库示例，使用当次查询取得的实例、版本、候选引用和定位符替换示例值：
` + contextConnectorSourceExample + `
- 用 dws ec ls 找到已有目标空间。用当前登录组织及成员有权使用的连接器和目标空间，身份字段由登录会话提供。
- 可先对添加命令运行 --dry-run 检查清单和路由。去掉 --dry-run 后提交，按 results[].requestIndex 对应清单行（从 0 开始），用 ec item status --context-set <空间ID> --source-id <回执中的 sourceScopeId> 查询学习状态。回执不完整时先用 ec source ls 回读已有来源。
`
