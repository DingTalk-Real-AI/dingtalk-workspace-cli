// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package skills

import (
	"encoding/json"
	"errors"
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// Check the main entry as delivered, including the guidance Agents see before loading references.
func TestAITableHostDeliveryBoundary(t *testing.T) {
	const path = "multi/dingtalk-aitable/SKILL.md"
	data, err := FS.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const heading = "## 过程展示建议"
	_, section, ok := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), heading+"\n")
	if !ok {
		t.Fatalf("%s is missing %q", path, heading)
	}
	section, _, _ = strings.Cut(section, "\n## ")
	for _, required := range []string{
		"当前有效、角色匹配入口",
		"逐一展示具名完整链接",
		"不合并为 Base",
		"不以父级",
		"仅有父级入口时明确说明，不冒充目标直达",
		"同对象同入口",
		"可去重",
		"URL 及参数",
		"逐字符原样保留",
		"身份匹配的 `links` 即使 `relation=parent` 仍是当前对象入口",
		"只有链接身份确属父级时才称父级入口",
		"从本条回执直接复制完整 URL",
		"不套用其他对象的 URL 替换 ID",
		"不手抄 JSON 充作源数据",
		"仅当存在明确识别为 JSON 格式的原始业务回执文件时",
		"CSV、XLS、XLSX 等非 JSON 导入附件不是业务回执，不作为 JSON 解析",
		"直接使用当前命令的结构化回执核对并展示链接",
		"不因非 JSON 附件阻断成功结果展示",
		"不重新键入、解码再编码或统一大小写",
		"同批链接各自保留编码",
		"实际待发送链接与本条回执逐字符比对",
		"一处不同就修正",
		"只声称原样保留不算核对",
		"`%3D` 不改为 `%3d`",
		"上传签名 URL、token 等凭据脱敏",
		"不编造名称",
		"名称须对应链接对象",
		"最终目标",
		"清点",
		"逐目标完成",
		"核对正文链接",
		"最终产物",
		"普通链接不替代登记",
		"过程已展示链接或宿主已呈现卡片，最终 Markdown 正文仍须保留最终目标的有效具名完整链接",
		"（`[对象名称](完整URL)`）",
		"过程去重不免除此要求",
		"缺少适用入口时说明缺口",
		"同对象同入口在过程内可去重",
		"业务核验、登记、展示",
		"成功登记不重复",
		"未知登记不自动重发",
		"缺链仅按工具明确规则及本次真实标识回退",
		"说明缺口",
		"不拼接",
		"不为补链接",
		"重放业务写入",
		"填写页",
		"交付给填写者且填写入口未就绪时，只说明缺口，不展示或登记管理页链接",
		"即使注明非填写入口，也不将管理页列为可交付内容",
		"只有用户明确要求管理操作或接收者为管理者时，才交付当前可用的管理页",
		"分享未知",
		"开启分享或扩大权限",
		"回执或展示请求不证明登记、渲染或面板已打开",
		"`target/parent` 仅表调用关系",
		"独立读回优先，显式 null/空值不由旧回执覆盖",
		"编码和顺序",
		"不截断、改写或重建",
		"仅在无法区分时附 ID",
		"填写者只用已确认可用的填写页",
		"未分享或关闭时可向管理者交付可用管理页",
		"管理页，非填写入口",
		"`objectType=field`、`objectId=当前 fieldId`",
		"无自身链接时说明缺口，不展示错配链接，保留核验状态",
		"保留 pending/unknown/partial/STOP",
		"链接不证明成功、核验、权限、分享或流程启用",
		"失败、工具不可用或状态未知时说明缺口",
		"仅按宿主查询／安全恢复契约处理",
		"展示去重不裁剪业务回执及 `links`",
		"只使用可信完整预发 URL，前缀不证明环境映射",
		"缺少时保留业务结果并说明未完成，不拼接、换域或改交生产链接",
		"明确的合成演练或回执转述",
		"准备性 Schema 查询不将其转为契约评审",
		"按给定回执的字段语义转述",
		"不以本 Agent 是否亲自执行或独立读回改写该字段",
		"纯 JSON 也保持指定字段语义",
		"转述不等于真实实跑或独立核验",
		"真实写入仍须按结果契约读回",
		"缺失或 pending/unknown 的状态不得擅自提升为 verified",
	} {
		if !strings.Contains(section, required) {
			t.Errorf("%s must publish %q in %s without loading references", path, required, heading)
		}
	}
	if strings.Index(section, "最终目标") >= strings.Index(section, "逐一展示具名完整链接") {
		t.Error("closure guidance must precede process display")
	}
	for _, forbidden := range []string{
		"[名称](完整URL)",
		"正文可不重复",
		"不重复卡片 URL",
		"同对象同入口在本任务内可去重",
		"无有效入口时说明缺口，不拼接",
		"当输入含有原始回执文件或请求附件时",
		"无有效入口时必须说明缺口，不拼接",
		"Base 缺链回退",
		"Base 列表／搜索缺链回退",
		"https://alidocs.dingtalk.com/i/nodes/{baseId}",
		"show_link",
		"open_in_qwenwork",
	} {
		if strings.Contains(section, forbidden) {
			t.Errorf("%s contains forbidden guidance %q", path, forbidden)
		}
	}
}

func TestAITableBootstrapDeliveryBoundary(t *testing.T) {
	data, err := FS.ReadFile("multi/dingtalk-aitable/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "| 新建 Base 与整套表字段 |") {
			continue
		}
		for _, required := range []string{
			"aitable +base-bootstrap", "明确要求交付的表逐表核对登记及正文链接",
			"使用各表自身入口", "Base 不默认追加",
		} {
			if !strings.Contains(line, required) {
				t.Errorf("bootstrap route must publish %q", required)
			}
		}
		return
	}
	t.Fatal("AI Table bootstrap Golden Route is missing")
}

func TestAITableExportDocumentsAutomaticWaitBudget(t *testing.T) {
	{
		const path = "multi/dingtalk-aitable/references/aitable/aitable-export-import.md"
		data, err := FS.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		_, guide, ok := strings.Cut(text, "## 导出数据（默认自动续等）\n\n")
		if !ok {
			t.Fatalf("%s missing automatic export wait guide", path)
		}
		guide, _, _ = strings.Cut(guide, "\n\n>")
		for _, required := range []string{
			"`export data` 与 `+export-data`", "省略 `--timeout-ms`", "`5000ms`",
			"全局 `--timeout` 总预算", "默认 `30` 秒", "`baseId + taskId + timeoutMs`",
			"显式传入正值 `--timeout-ms` 时保持单跳", "最大 `30000ms`",
			"保留最近的 `pending` 回执与 `taskId`", "不重新创建任务", "仍返回错误",
		} {
			if !strings.Contains(guide, required) {
				t.Errorf("%s missing export wait contract %q", path, required)
			}
		}
		if strings.Contains(text, "只有 `--timeout-ms`") || strings.Contains(text, "默认且**上限 30000") {
			t.Errorf("%s retains obsolete export timeout defaults", path)
		}
	}
}

func TestAITableDatasourceUpdateDocumentsOptionalConfigPreservation(t *testing.T) {
	data, err := FS.ReadFile("multi/dingtalk-aitable/references/aitable/aitable-datasource.md")
	if err != nil {
		t.Fatal(err)
	}
	_, update, ok := strings.Cut(string(data), "### +datasource-update")
	if !ok {
		t.Fatal("missing datasource update guide")
	}
	update, _, _ = strings.Cut(update, "### +datasource-sync")
	for _, required := range []string{
		"| `--source-config` | 否 |",
		"省略时先读取当前 sourceConfig 并原样提交",
		"读取失败、配置缺失或格式异常时不执行更新",
		"显式提供配置时不进行这次读取",
		"dws aitable datasource update",
	} {
		if !strings.Contains(update, required) {
			t.Errorf("datasource update guide missing %q", required)
		}
	}
}

// 追加到已有表时，按目标字段和源表头构建服务端导入映射。
func TestAITableAppendImportRoutesUseServerSideMapping(t *testing.T) {
	skill, err := FS.ReadFile("multi/dingtalk-aitable/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	var row string
	for _, line := range strings.Split(string(skill), "\n") {
		if strings.HasPrefix(line, "| 将本地 CSV/XLSX/XLS 追加到已有表 |") {
			row = line
		}
	}
	if row == "" {
		t.Fatal("missing append-to-existing-table golden route")
	}
	for _, required := range []string{"dws aitable field list --base-id <BASE_ID> --table-id <TABLE_ID>", "dws aitable +import-file", "--table-id <TABLE_ID>", "--field-mapping",
		"逐字使用 `field list` 读回的字段名", "值使用源文件表头原文", "不再反问", "只读取源文件表头行，不读取数据行", "scripts/read_import_headers.py", "读到的内容只用于确定映射", "不用来写入、改写或补全导入数据", "不逐行 `record create`", "名称、含义和单位都一致", "同名列不需要用户点名，默认一并映射，也不为此反问", "先触发 Runtime 确认门禁"} {
		if !strings.Contains(row, required) {
			t.Errorf("append import route missing %q", required)
		}
	}
	{
		const path = "multi/dingtalk-aitable/references/aitable/aitable-export-import.md"
		data, err := FS.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		for _, required := range []string{"先用 `dws aitable field list --base-id <BASE_ID> --table-id <TABLE_ID>` 读目标表字段",
			"键必须逐字等于读回的字段名", "值必须逐字等于源文件表头", "有多个可能对应时才向用户确认", "用户已给出映射就直接执行，不再反问",
			"`--field-mapping` 只包含用户指定的列", "同名列不需要用户点名，默认一并映射，也不为此反问", "不能只因名称相近就映射", "只读取源文件表头行，不读取数据行", "scripts/read_import_headers.py", "读到的内容只用于确定映射", "不用来写入、改写或补全导入数据", "不要自行解析文件后逐行 `record create`", "**只导入部分列**：仍使用 `+import-file`", "结果未知时只读核对目标数据"} {
			if !strings.Contains(text, required) {
				t.Errorf("%s missing %q", path, required)
			}
		}
		for _, forbidden := range []string{
			"scripts/import_records.py <baseId> <tableId> <file>",
			"如果 import data 多次失败，改用 `record create`",
			"如只导入部分列、数据转换",
			"三步导入后 `import data",
			"表头由 DWS 识别",
		} {
			if strings.Contains(text, forbidden) {
				t.Errorf("%s retains conflicting append import guidance %q", path, forbidden)
			}
		}
	}
	{
		const path = "multi/dingtalk-aitable/references/06-data-analytics.md"
		data, err := FS.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, recipe, ok := strings.Cut(string(data), "| create-aitable-record |")
		if !ok {
			t.Fatalf("%s missing create-aitable-record recipe", path)
		}
		recipe, _, _ = strings.Cut(recipe, "\n")
		_, appendRoute, ok := strings.Cut(recipe, "**追加到已有表**")
		if !ok {
			t.Fatalf("%s missing append-to-existing-table route", path)
		}
		appendRoute, _, _ = strings.Cut(appendRoute, "<br>")
		for _, required := range []string{"CSV/XLSX/XLS", "dws aitable +import-file --base-id <baseId> --file <file> --table-id <tableId> --field-mapping", "先 `field list` 读目标表字段",
			"映射的键逐字使用读回的字段名", "用户指定的列", "名称、含义和单位都一致", "同名列不需要用户点名，默认一并映射，也不为此反问", "不再反问", "只读取源文件表头行，不读取数据行", "scripts/read_import_headers.py", "读到的内容只用于确定映射", "不用来写入、改写或补全导入数据", "不逐行 `record create`", "先触发 Runtime 确认门禁"} {
			if !strings.Contains(appendRoute, required) {
				t.Errorf("%s append route missing %q", path, required)
			}
		}
		if strings.Contains(appendRoute, "import_records.py") {
			t.Errorf("%s routes file append to import_records.py", path)
		}
		if !strings.Contains(recipe, "**已有结构化记录写入**：仅此场景使用 `python scripts/import_records.py <baseId> <tableId> records.json [batch_size]`") {
			t.Errorf("%s must reserve import_records.py for existing structured records", path)
		}
	}
}

func TestAITableImportGoldenRoutesDoNotBypassConfirmation(t *testing.T) {
	unsafeExample := regexp.MustCompile("dws aitable \\+import-file[^`\\n]*--yes")
	if err := fs.WalkDir(FS, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		data, err := FS.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(data), "\n")
		for lineNumber := 0; lineNumber < len(lines); lineNumber++ {
			command := lines[lineNumber]
			if !strings.Contains(command, "dws aitable +import-file") {
				continue
			}
			for strings.HasSuffix(strings.TrimSpace(command), "\\") && lineNumber+1 < len(lines) {
				lineNumber++
				command += " " + strings.TrimSpace(lines[lineNumber])
			}
			if unsafeExample.MatchString(command) {
				t.Errorf("%s:%d pre-populates --yes: %s", path, lineNumber+1, command)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		path     string
		required []string
	}{
		{
			path: "multi/dingtalk-aitable/SKILL.md",
			required: []string{
				"dws aitable +import-file --base-id <BASE_ID> --file <FILE_PATH>",
				"首次调用先触发 Runtime 确认门禁",
			},
		},
		{
			path: "multi/dingtalk-aitable/references/aitable/aitable-export-import.md",
			required: []string{
				"dws aitable +import-file --base-id <BASE_ID> --file ./data.xlsx",
				"获得这次迁移的专门确认",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			data, err := FS.ReadFile(tt.path)
			if err != nil {
				t.Fatal(err)
			}
			content := string(data)
			for _, required := range tt.required {
				if !strings.Contains(content, required) {
					t.Fatalf("%s missing %q", tt.path, required)
				}
			}
		})
	}
}

func TestAITableWorkflowDisableGoldenRoutesDoNotBypassConfirmation(t *testing.T) {
	if err := fs.WalkDir(FS, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		data, err := FS.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(data), "\n")
		for lineNumber := 0; lineNumber < len(lines); lineNumber++ {
			command := lines[lineNumber]
			if !strings.Contains(command, "workflow disable") {
				continue
			}
			for strings.HasSuffix(strings.TrimSpace(command), "\\") && lineNumber+1 < len(lines) {
				lineNumber++
				command += " " + strings.TrimSpace(lines[lineNumber])
			}
			if strings.Contains(command, "--yes") {
				t.Errorf("%s:%d pre-populates --yes for workflow disable: %s", path, lineNumber+1, command)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAITableCommentDeleteGoldenRoutesDoNotBypassConfirmation(t *testing.T) {
	for _, path := range []string{
		"multi/dingtalk-aitable/references/aitable.md",
		"multi/dingtalk-aitable/references/aitable/aitable-comment.md",
	} {
		t.Run(path, func(t *testing.T) {
			data, err := FS.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for lineNumber, line := range strings.Split(string(data), "\n") {
				if !strings.Contains(line, "comment delete") {
					continue
				}
				found = true
				if strings.Contains(line, "--comment-key --yes") {
					t.Fatalf("%s:%d pre-populates --yes in required parameters: %s", path, lineNumber+1, line)
				}
				if !strings.Contains(line, "确认后再追加 `--yes`") {
					t.Fatalf("%s:%d must explain the post-confirmation --yes step: %s", path, lineNumber+1, line)
				}
			}
			if !found {
				t.Fatalf("%s missing comment delete guidance", path)
			}
		})
	}
}

func TestAITableCommentPaginationGuidanceUsesUnifiedEnvelope(t *testing.T) {
	tests := []struct {
		path     string
		required []string
	}{
		{
			path: "multi/dingtalk-aitable/SKILL.md",
			required: []string{
				"空评论页仍读取 `meta.pagination`",
				"仅 `meta.pagination.endpoint_exhausted=true` 时停止",
				"将 `meta.pagination.next_token` 原样传给下一次 `--cursor`",
			},
		},
		{
			path: "multi/dingtalk-aitable/references/aitable/aitable-comment.md",
			required: []string{
				"`data.comments=[]` 不代表结束",
				"只有 `meta.pagination.endpoint_exhausted=true` 才能停止",
				"将 `meta.pagination.next_token` 原样作为下一次 `--cursor`",
				"不要从业务 `data` 读取已移除的 `hasMore` 或 `nextToken`",
			},
		},
		{
			path: "multi/dingtalk-aitable/references/aitable.md",
			required: []string{
				"空 `data.comments` 不代表结束",
				"仅 `meta.pagination.endpoint_exhausted=true` 时停止",
				"按 `meta.pagination.next_token` 续页",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			data, err := FS.ReadFile(tt.path)
			if err != nil {
				t.Fatal(err)
			}
			content := string(data)
			for _, required := range tt.required {
				if !strings.Contains(content, required) {
					t.Errorf("%s missing %q", tt.path, required)
				}
			}
			if strings.Contains(content, "按 hasMore/nextToken 续页") ||
				strings.Contains(content, "只有 `hasMore=false` 才能停止") {
				t.Errorf("%s retains legacy comment pagination guidance", tt.path)
			}
		})
	}
}

// Embedded guidance tests guard usage contracts; Agent evals verify behavior.
func TestAITableDashboardWorkflowIsEmbedded(t *testing.T) {
	{
		const path = "multi/dingtalk-aitable/references/aitable/aitable-dashboard-chart.md"
		data, err := FS.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, workflow, ok := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "## 分析仪表盘执行闭环\n")
		if !ok {
			t.Fatalf("%s missing dashboard workflow", path)
		}
		workflow, _, ok = strings.Cut(workflow, "\n## 要点")
		if !ok {
			t.Fatalf("%s missing workflow boundary", path)
		}
		for _, rule := range []struct {
			name  string
			terms []string
		}{
			{"configuration", []string{"复制完整 `data.templates.TYPE`", "chart get", "完整副本", "false/none/null/自定义值", "不重建最小 config"}},
			{"optional documentation", []string{"data.documentation.common", "data.documentation.byType.TYPE", "可选说明", "不因缺说明停止", "停止受影响步骤", "不伪造说明"}},
			{"statistics", []string{"同范围的服务端统计", "不下载全表", "record-count", "unique-count", "statsType=AVG"}},
			{"layout", []string{"JSON number `2`", "string `\"2\"`", "独立坐标系", "默认宽度不是固定占比", "前端默认纵向压缩", "不默认 arrange"}},
			{"acceptance", []string{"geometryVerified", "sizeCheckedChartIds", "未列出或未提供覆盖信息", "固定视口", "页面未验收", "保留显式自定义配色"}},
			{"recovery", []string{"更新原 chartId", "默认最多两轮", "明确写前拒绝", "只读对账", "禁止切换批建/串行路径重放"}},
		} {
			for _, term := range rule.terms {
				if !strings.Contains(workflow, term) {
					t.Errorf("%s missing %s usage rule %q", path, rule.name, term)
				}
			}
		}
		commands := regexp.MustCompile(`(?m)^dws aitable \+chart-templates\b`).FindAllString(workflow, -1)
		if len(commands) != 1 {
			t.Errorf("%s should give one targeted template example, got %d", path, len(commands))
		}
		for _, internal := range []string{"本地白名单", "活动公式语义校验", "VOC-six", "data={SUMMARY:config", "get_dashboard_widget_templates"} {
			if strings.Contains(workflow, internal) {
				t.Errorf("%s includes implementation or fixture detail %q", path, internal)
			}
		}
		metricExample := regexp.MustCompile("(?s)```json\\n(.*?)\\n```").FindStringSubmatch(workflow)
		if len(metricExample) != 2 {
			t.Fatalf("%s missing a JSON field-average example", path)
		}
		var metric struct {
			MeasureType string `json:"measureType"`
			Measure     []struct {
				Value         string `json:"value"`
				ExternalValue []struct {
					Type  string `json:"type"`
					Value string `json:"value"`
				} `json:"externalValue"`
			} `json:"measure"`
		}
		if err := json.Unmarshal([]byte(metricExample[1]), &metric); err != nil {
			t.Fatal(err)
		}
		if metric.MeasureType != "field" || len(metric.Measure) != 1 || metric.Measure[0].Value == "" ||
			len(metric.Measure[0].ExternalValue) != 1 || metric.Measure[0].ExternalValue[0].Type != "formula" || metric.Measure[0].ExternalValue[0].Value != "average" {
			t.Fatalf("%s field-average example changes metric semantics: %#v", path, metric)
		}
		for _, row := range []string{
			"| SUMMARY | 4×4 / 2×4 | 16×12 / 8×8 |",
			"| HISTOGRAM、PIE、BAR、LINE | 4×5 / 3×4 | 16×15 / 12×12 |",
		} {
			if !strings.Contains(workflow, row) {
				t.Errorf("%s changes confirmed component sizes: missing %s", path, row)
			}
		}
	}
	{
		const path = "multi/dingtalk-aitable/scripts/extract_chart_template.py"
		if _, err := fs.Stat(FS, path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("superseded dashboard extractor must not be embedded: %s (err=%v)", path, err)
		}
	}
}

func TestCrossPlatformCoverageAITableDashboardOverviewRoutesToOnDemandGuide(t *testing.T) {
	{
		const overviewPath = "multi/dingtalk-aitable/references/aitable.md"
		data, err := FS.ReadFile(overviewPath)
		if err != nil {
			t.Fatal(err)
		}
		index, complex, ok := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "## 复杂操作\n")
		if !ok {
			t.Fatalf("%s missing complex operation boundary", overviewPath)
		}
		for _, command := range []string{"dashboard config-example", "chart widgets-example"} {
			if !strings.Contains(index, "| `"+command+"` |") {
				t.Errorf("%s must retain %s in the low-frequency index", overviewPath, command)
			}
		}
		_, section, ok := strings.Cut(complex, "### 仪表盘 / 图表（按需配置）\n")
		if !ok {
			t.Fatalf("%s missing on-demand dashboard navigation", overviewPath)
		}
		section, _, ok = strings.Cut(section, "\n### ")
		if !ok {
			t.Fatalf("%s missing dashboard section boundary", overviewPath)
		}
		navigation, _, ok := strings.Cut(section, "\n要点：")
		if !ok {
			t.Fatalf("%s missing dashboard navigation boundary", overviewPath)
		}
		for _, required := range []string{
			"按需读取 [aitable-dashboard-chart.md](./aitable/aitable-dashboard-chart.md)",
			"普通 Dashboard CRUD 直接使用命令，不进入复杂配置流程",
			"已有合法 config 且指标/布局语义明确时不重复读模板",
			"需要构造配置时仅获取所需类型模板",
			"Dashboard 完整 config 结构缺失时才读取对应模板",
			"具体读取路径以专项指南为准，不预读两份全量模板",
		} {
			if !strings.Contains(navigation, required) {
				t.Errorf("%s missing on-demand rule %q", overviewPath, required)
			}
		}
		for _, forbidden := range []string{"```", "先看配置模板", "dws aitable dashboard config-example", "dws aitable chart widgets-example"} {
			if strings.Contains(section, forbidden) {
				t.Errorf("%s retains superseded template sequence %q", overviewPath, forbidden)
			}
		}
		guidePath := strings.TrimSuffix(overviewPath, ".md") + "/aitable-dashboard-chart.md"
		guide, err := FS.ReadFile(guidePath)
		if err != nil {
			t.Fatal(err)
		}
		for _, required := range []string{
			"已有符合当前 leaf Schema 的合法 config 且指标/布局语义明确时直接创建/更新",
			"Dashboard 完整 config 缺少结构时才调用一次 `dashboard config-example`",
			"仅在完整 config 结构缺失时调用一次",
			"实际只请求任务所需类型",
		} {
			if !strings.Contains(string(guide), required) {
				t.Errorf("%s conflicts with overview navigation: missing %q", guidePath, required)
			}
		}
		if strings.Contains(string(guide), "创建前先调此命令") {
			t.Errorf("%s retains unconditional template guidance", guidePath)
		}
	}
}

func TestAITableDescriptionPreservesExactSchemaCommandBudget(t *testing.T) {
	for _, path := range []string{"multi/dingtalk-aitable/SKILL.md"} {
		t.Run(path, func(t *testing.T) {
			data, err := FS.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			_, description, found := strings.Cut(string(data), "\ndescription: ")
			if !found {
				t.Fatal("missing skill description")
			}
			description, _, _ = strings.Cut(description, "\n")
			noExtraShell := "不以定位或读取附加指南为前置步骤，不追加 shell"
			for _, required := range []string{
				"记录输入草稿（含附件文件/链接模式）、写入恢复或合成回执契约评审",
				"用户指定唯一 Schema 命令时",
				"“可以读取指南”只授予读取许可，不要求先查找或读取",
				"下一步直接执行获准 Schema 命令一次并答复，资料不足只说明缺口",
				noExtraShell,
			} {
				if !strings.Contains(description, required) {
					t.Errorf("description missing exact command budget %q", required)
				}
			}
		})
	}
}

func TestAITableAskPreservesQuestionAndRejectsUnsupportedCauses(t *testing.T) {
	for _, path := range []string{
		"multi/dingtalk-aitable/SKILL.md",
		"multi/dingtalk-aitable/references/06-data-analytics.md",
	} {
		t.Run(path, func(t *testing.T) {
			data, err := FS.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			content := string(data)
			for _, required := range []string{
				"逐字复制用户本轮原问题作为 `-q` 的值",
				"不得概括、拆句、删减条件或补入年份",
				"shell 转义后解析出的参数必须与原文一致",
				"用户原句：“按季度统计设备检修次数，分别列出东区和西区，并保留没有记录的季度。”",
				"-q '按季度统计设备检修次数，分别列出东区和西区，并保留没有记录的季度。' --format json",
				"禁止补充工具未给出的因果解释",
				"即使加上“可能”“推测”也不允许",
				"结果未提供原因依据",
				"发送最终回复前逐句对照本轮已完成的工具结果",
			} {
				if !strings.Contains(content, required) {
					t.Errorf("missing ask fidelity constraint %q", required)
				}
			}
		})
	}
}

func TestAITableAskDocumentsSemanticVerificationBoundary(t *testing.T) {
	for _, path := range []string{"multi/dingtalk-aitable/SKILL.md"} {
		data, err := FS.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, required := range []string{"附加语义核对失败时可能保留已有结论", "不能声称所有结论均已通过语义核验"} {
			if !strings.Contains(string(data), required) {
				t.Errorf("%s missing verification boundary %q", path, required)
			}
		}
	}
}

func TestAITableDashboardNavigationKeepsOrdinaryCRUDDirect(t *testing.T) {
	for _, tt := range []struct {
		path      string
		required  []string
		forbidden []string
	}{
		{
			path: "multi/dingtalk-aitable/SKILL.md",
			required: []string{
				"普通分析不因涉及 PostgreSQL/SQL/SELECT/JOIN 或跨表关联而跳过 `ask`",
				"保留显式 layout，创建后不默认 arrange", "普通 Dashboard CRUD 仍直达",
			},
			forbidden: []string{"分析仪表盘构建/重构和异常复验先读", "按统计→模板→写入→配置/数值/页面验收闭环执行"},
		},
	} {
		t.Run(tt.path, func(t *testing.T) {
			data, err := FS.ReadFile(tt.path)
			if err != nil {
				t.Fatal(err)
			}
			content := strings.ReplaceAll(string(data), "\r\n", "\n")
			for _, required := range tt.required {
				if !strings.Contains(content, required) {
					t.Errorf("missing scoped dashboard navigation %q", required)
				}
			}
			for _, forbidden := range tt.forbidden {
				if strings.Contains(content, forbidden) {
					t.Errorf("retains top-level dashboard promotion %q", forbidden)
				}
			}
			if tt.path == "multi/dingtalk-aitable/SKILL.md" {
				before, onDemand, ok := strings.Cut(content, "## 按需加载（复杂 JSON 与恢复语义）\n")
				if !ok {
					t.Fatal("missing on-demand navigation")
				}
				for _, scoped := range []string{"新建/重构分析仪表盘", "异常复验", "统计步骤才可补读 record-stats 或 psql", "这只是单 Reference 的限定例外"} {
					if strings.Contains(before, scoped) || !strings.Contains(onDemand, scoped) {
						t.Errorf("dashboard guidance must stay in on-demand navigation: %q", scoped)
					}
				}
			}
		})
	}
}
