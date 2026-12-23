package unit_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
)

func TestSkillDocsDoNotRecommendRetiredCommands(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}

	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	skillsDir := filepath.Join(root, "skills")
	retiredCommands := []string{
		"chat file upload",
		"conference start",
		"conference get-id",
		"conference member invite",
		"conference share",
		"dingtalk-conference",
	}
	allowedContext := []string{
		"已下线",
		"下线",
		"不支持",
		"不要",
		"无需",
		"当前 CLI 不支持",
		"兼容提示",
		"不可用",
		"钉钉客户端",
	}

	var violations []string
	err := filepath.WalkDir(skillsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if filepath.Ext(path) != ".md" {
			return nil
		}

		content, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		rel, _ := filepath.Rel(root, path)
		for i, line := range strings.Split(string(content), "\n") {
			for _, retired := range retiredCommands {
				if !strings.Contains(line, retired) {
					continue
				}
				if hasAny(line, allowedContext) {
					continue
				}
				violations = append(violations, fmt.Sprintf("%s:%d recommends retired command %q: %s", rel, i+1, retired, strings.TrimSpace(line)))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir() error = %v", err)
	}
	if len(violations) > 0 {
		t.Fatalf("skill docs recommend retired commands:\n%s", strings.Join(violations, "\n"))
	}
}

func TestDevScopeSkillDocumentsExposeScopeCommands(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	scopeDoc := filepath.Join(root, "skills", "multi", "dingtalk-misc", "references", "dev", "scope.md")
	content, err := os.ReadFile(scopeDoc)
	if err != nil {
		t.Fatalf("read %s: %v", scopeDoc, err)
	}
	text := string(content)
	for _, required := range []string{
		"dev app scope get",
		"dev app scope set",
		"全量替换",
		"--precheck-only --yes",
		"--precheck-only=false --yes",
		"本地调用预览",
		"服务端预检",
	} {
		if !strings.Contains(text, required) {
			t.Errorf("scope skill doc missing contract %q", required)
		}
	}
	// --dry-run is a local invocation preview (RemoteReads=false); the doc
	// must not sell it as the server-side precheck of the full-replace write.
	dryRunIndex := strings.Index(text, "--dry-run")
	if dryRunIndex >= 0 && dryRunIndex < strings.Index(text, "服务端预检") &&
		!strings.Contains(text[max(0, dryRunIndex-120):dryRunIndex], "本地") {
		t.Errorf("scope skill doc must label --dry-run as local preview, not server precheck")
	}
	for _, path := range []string{
		filepath.Join(root, "skills", "multi", "dingtalk-misc", "references", "dev", "dev-index.md"),
	} {
		navContent, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		navText := string(navContent)
		if !strings.Contains(navText, "dev app scope get") || !strings.Contains(navText, "dev app scope set") {
			t.Errorf("%s missing scope get/set route", path)
		}
	}
}

func TestEventSkillUsesFlatOutputContract(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	paths := []string{
		filepath.Join(root, "skills", "multi", "dingtalk-event", "SKILL.md"),
		filepath.Join(root, "skills", "multi", "dingtalk-event", "references", "event-im.md"),
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(content)
		for _, required := range []string{
			"[event] ready",
			"--flatten",
			"conversation_id",
			"sender_open_dingtalk_id",
			"reader_open_dingtalk_id",
			"recaller_open_dingtalk_id",
			"reaction_name",
			"operation_type",
			"dws chat message download-media",
			"--open-dingtalk-id",
			"user_im_message_receive_o2o_all",
			"user_im_message_receive_group_all",
			"user_im_group_updated",
			"user_im_group_member_added",
			"user_im_group_member_exited",
			"user_im_group_disbanded",
			"operator_open_dingtalk_id",
			"members",
			"open_dingtalk_id",
		} {
			if !strings.Contains(text, required) {
				t.Errorf("%s missing event contract %q", path, required)
			}
		}
		retiredEventText := strings.ReplaceAll(text, "payload.body.actionData.context", "")
		for _, retired := range []string{
			"payload.body.",
			"尚无稳定业务样本",
			"暂无稳定 payload schema",
		} {
			if strings.Contains(retiredEventText, retired) {
				t.Errorf("%s still documents retired event path %q", path, retired)
			}
		}
	}
}

func TestEventSkillDocumentsReviewedCardCallbackContract(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	paths := []string{
		filepath.Join(root, "skills", "multi", "dingtalk-event", "SKILL.md"),
		filepath.Join(root, "skills", "multi", "dingtalk-event", "references", "event-card.md"),
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(content)
		for _, required := range []string{
			"user_card_action_triggered",
			"payload.body.actionData.context",
			"questions[].id",
			"answers[question_id]",
			"selected",
			"operatorDTO.uid",
			"triggerTimestamp",
		} {
			if !strings.Contains(text, required) {
				t.Errorf("%s missing interactive-card contract %q", path, required)
			}
		}
	}
}

func TestChatCardCallbackRoutesPersonalEventsToEventSkill(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	paths := []string{
		filepath.Join(root, "skills", "multi", "dingtalk-chat", "references", "card", "callback.md"),
		filepath.Join(root, "skills", "multi", "dingtalk-chat", "references", "card", "schema.md"),
		filepath.Join(root, "skills", "multi", "dingtalk-chat", "references", "contracts.md"),
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(content)
		for _, required := range []string{
			"dingtalk-event",
			"dws event consume user_card_action_triggered --flatten -f ndjson",
			"callback URL",
			"验签",
			"回复",
		} {
			if !strings.Contains(text, required) {
				t.Errorf("%s missing card callback boundary %q", path, required)
			}
		}
	}

	callbackPath := paths[0]
	content, err := os.ReadFile(callbackPath)
	if err != nil {
		t.Fatalf("read %s: %v", callbackPath, err)
	}
	for _, forbidden := range []string{
		"不把 `dws event consume` 当作卡片 callback 的替代",
		"用户必须使用按钮交互时，停止并说明当前不支持",
	} {
		if strings.Contains(string(content), forbidden) {
			t.Errorf("%s still rejects the supported personal-event route %q", callbackPath, forbidden)
		}
	}
}

func TestCrossPlatformCoverageEventSkillPinsSubscriptionRetryOrchestrationContract(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	paths := []string{
		filepath.Join(root, "skills", "multi", "dingtalk-event", "SKILL.md"),
		filepath.Join(root, "skills", "multi", "dingtalk-event", "references", "event-im.md"),
		filepath.Join(root, "docs", "event-subprocess-contract.md"),
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(content)
		normalizedText := strings.Join(strings.Fields(text), " ")
		for _, required := range []string{
			"16",
			"--profile",
			"Agent/host",
			"0/2/1",
			"retryable=false",
			"max_additional_attempts=0",
			"retryable=true",
			"max_additional_attempts=2",
			"retryable=unknown",
			"max_additional_attempts=1",
			"retry_after_seconds",
			"next_retry_at",
			"in_flight",
			"cooldown",
			"terminal_hold",
			"subscribe_id",
			"trace_id",
		} {
			if !strings.Contains(text, required) {
				t.Errorf("%s missing subscription retry orchestration contract %q", path, required)
			}
		}
		if path == filepath.Join(root, "docs", "event-subprocess-contract.md") {
			for _, required := range []string{
				"not a CLI-enforced persisted total-attempt cap",
				"performs no in-process automatic retry",
				"does not persist or enforce the Agent/host attempt count",
			} {
				if !strings.Contains(normalizedText, required) {
					t.Errorf("%s overstates CLI retry enforcement; missing %q", path, required)
				}
			}
			continue
		}
		for _, required := range []string{
			"不是 CLI 持久化硬总次数上限",
			"进程内不会自动重试",
			"不持久化或计算跨调用的 Agent/host 尝试次数",
		} {
			if !strings.Contains(normalizedText, required) {
				t.Errorf("%s overstates CLI retry enforcement; missing %q", path, required)
			}
		}
	}
}

func TestCrossPlatformCoverageEventSkillDocumentsSubscriptionGuardOperations(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	paths := []string{
		filepath.Join(root, "skills", "multi", "dingtalk-event", "SKILL.md"),
		filepath.Join(root, "skills", "multi", "dingtalk-event", "references", "event-im.md"),
		filepath.Join(root, "docs", "event-subprocess-contract.md"),
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(content)
		normalizedText := strings.Join(strings.Fields(text), " ")
		for _, required := range []string{
			"~/.dws/events/open/personal_stream/<identity_hash>/personal_subscription_attempts.json",
			"DWS_CONFIG_DIR",
			"personal_subscription_attempts.json",
			"personal_subscription_attempts.lock",
			"0700",
			"0600",
			"24h",
			"1h",
			"terminal_hold",
			"next_retry_at",
		} {
			if !strings.Contains(text, required) {
				t.Errorf("%s missing subscription guard operations %q", path, required)
			}
		}
		if path == filepath.Join(root, "docs", "event-subprocess-contract.md") {
			for _, required := range []string{
				"Delete only",
				"never the lock file",
				"every protection record for that identity",
			} {
				if !strings.Contains(normalizedText, required) {
					t.Errorf("%s missing emergency guard-clear warning %q", path, required)
				}
			}
			continue
		}
		for _, required := range []string{
			"只删除 `personal_subscription_attempts.json`",
			"不要删除 lock 文件",
			"该 identity 的全部保护记录",
		} {
			if !strings.Contains(normalizedText, required) {
				t.Errorf("%s missing emergency guard-clear warning %q", path, required)
			}
		}
	}
}

func TestEventSkillFrontmatterAdvertisesGroupMemberLifecycle(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	paths := []string{
		filepath.Join(root, "skills", "multi", "dingtalk-event", "SKILL.md"),
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		parts := strings.SplitN(string(content), "---", 3)
		if len(parts) != 3 {
			t.Fatalf("%s missing YAML frontmatter", path)
		}
		frontmatter := parts[1]
		for _, required := range []string{
			"个人 IM",
			"宜搭",
			"群成员加入",
			"群成员退出",
			"审批任务创建/完成/转交",
			"审批实例发起/抄送/终止/完成",
			"VoIP 通话邀请",
			"待办创建/更新/删除",
			"互动卡片回调",
		} {
			if !strings.Contains(frontmatter, required) {
				t.Errorf("%s frontmatter missing event discovery trigger %q", path, required)
			}
		}
	}
}

func TestCrossPlatformCoverageYidaSkillRoutes(t *testing.T) {
	root := filepath.Join(repoRoot(t), "skills", "multi")
	const event = "dingtalk-event/SKILL.md"
	const shared = "dingtalk-shared/references/routing.md"
	const scripts = "dingtalk-misc/references/unsupported-scripts.md"
	const operations = "创建或配置宜搭表单、查询已有记录"
	for _, tc := range []struct {
		name, path, entry, want, reject string
	}{
		{"direct discovery", event, "description:", "监听宜搭审批/普通表单变化", "/宜搭/"},
		{"direct listener", event, "| 监听全部宜搭审批/普通表单变化 |", "dws event +listen-yida", "unsupported-scripts.md"},
		{"direct form operations", "dingtalk-event/references/event-yida.md", operations, "unsupported-scripts.md", "+listen-yida"},
		{"shared listener", shared, "| 监听宜搭审批或普通表单的后续变化 |", "dingtalk-event/SKILL.md", "unsupported-scripts.md"},
		{"shared form operations", shared, "| " + operations, "unsupported-scripts.md", "dingtalk-event"},
		{"misc form operations", "dingtalk-misc/SKILL.md", "| " + operations, "unsupported-scripts.md", "+listen-yida"},
		{"script guide listener exception", scripts, "监听宜搭审批或普通表单的后续变化", "dingtalk-event/SKILL.md", "宜搭请求应向用户说明"},
		{"script guide form operations", scripts, operations, "暂无稳定 CLI", "+listen-yida"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content, err := os.ReadFile(filepath.Join(root, tc.path))
			if err != nil {
				t.Fatal(err)
			}
			text := string(content)
			for _, blanket := range []string{"\n| 宜搭 |", "\n| 宜搭 /", "宜搭请求应向用户说明"} {
				if strings.Contains(text, blanket) {
					t.Fatalf("%s contains an unqualified YiDa route %q", tc.path, blanket)
				}
			}
			for _, line := range strings.Split(text, "\n") {
				if !strings.Contains(line, tc.entry) {
					continue
				}
				if !strings.Contains(line, tc.want) || strings.Contains(line, tc.reject) {
					t.Errorf("unexpected route in %s: %s", tc.path, line)
				}
				return
			}
			t.Errorf("%s missing route for %s", tc.path, tc.entry)
		})
	}
}

func TestCrossPlatformCoverageMailSubscriptionSkillRoutes(t *testing.T) {
	root := filepath.Join(repoRoot(t), "skills", "multi")
	const eventSkill = "dingtalk-event/SKILL.md"
	for _, tc := range []struct {
		name, path, entry string
		want              []string
	}{
		{"event discovery", eventSkill, "description:", []string{"新邮件"}},
		{"event reference", eventSkill, "| 订阅新邮件 |", []string{"(references/event-mail.md)"}},
		{"mail handoff", "dingtalk-mail/SKILL.md", "订阅企业邮箱的新邮件通知", []string{"监听新邮件", "(../dingtalk-event/SKILL.md)"}},
		{"subscription command", "dingtalk-event/references/event-mail.md", "dws event consume user_mail_message_created", []string{"--email-uid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content, err := os.ReadFile(filepath.Join(root, tc.path))
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(string(content), "\n") {
				if !strings.Contains(line, tc.entry) {
					continue
				}
				for _, want := range tc.want {
					if !strings.Contains(line, want) {
						t.Errorf("%s route %q missing %q", tc.path, tc.entry, want)
					}
				}
				return
			}
			t.Errorf("%s missing route %q", tc.path, tc.entry)
		})
	}
}

func TestStandaloneEventSkillOwnsAllPersonalEventContracts(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	eventRoot := filepath.Join(root, "skills", "multi", "dingtalk-event")
	skillPath := filepath.Join(eventRoot, "SKILL.md")
	skillContent, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("read %s: %v", skillPath, err)
	}
	for _, required := range []string{
		"../dingtalk-shared/SKILL.md",
		"<!-- dws-intent: event.listen.im -->",
		"<!-- dws-intent: event.listen.oa -->",
		"<!-- dws-intent: event.listen.todo -->",
		"<!-- dws-intent: event.listen.card -->",
		"<!-- dws-intent: event.listen.contact -->",
		"<!-- dws-intent: event.listen.minutes -->",
		"<!-- dws-intent: event.listen.calendar -->",
		"<!-- dws-intent: event.listen.drive -->",
		"<!-- dws-intent: event.listen.meeting.invited -->",
		"16 个 EventKey",
		"76 个公开个人 EventKey",
		"references/event-mail.md",
		"references/event-yida.md",
	} {
		if !strings.Contains(string(skillContent), required) {
			t.Errorf("%s missing standalone event contract %q", skillPath, required)
		}
	}

	wantReferences := []string{
		"event-yida.md",
		"event-aitable.md",
		"event-app.md",
		"event-im-keys.md",
		"event-im-lifecycle.md",
		"event-im-operations.md",
		"event-im-output.md",
		"event-im.md",
		"event-oa.md",
		"event-voip.md",
		"event-todo.md",
		"event-mail.md",
		"event-card.md",
		"event-contact.md",
		"event-minutes.md",
		"event-calendar.md",
		"event-meeting.md",
		"event-drive.md",
	}
	var combined strings.Builder
	combined.Write(skillContent)
	for _, name := range wantReferences {
		path := filepath.Join(eventRoot, "references", name)
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		combined.Write(content)
	}
	refs, err := filepath.Glob(filepath.Join(eventRoot, "references", "event-*.md"))
	if err != nil {
		t.Fatalf("glob event references: %v", err)
	}
	// Application event sending is outside this personal-event contract check.
	var personalRefs []string
	for _, ref := range refs {
		if filepath.Base(ref) != "event-send.md" {
			personalRefs = append(personalRefs, ref)
		}
	}
	if len(personalRefs) != len(wantReferences) {
		t.Errorf("personal event reference count = %d, want %d: %v", len(personalRefs), len(wantReferences), personalRefs)
	}

	allEventKeys := []string{
		"user_im_message_receive_at",
		"user_im_message_receive_o2o",
		"user_im_message_receive_group",
		"user_im_message_receive_user",
		"user_im_message_receive_o2o_all",
		"user_im_message_receive_group_all",
		"user_im_message_read_o2o",
		"user_im_message_read_group",
		"user_im_message_recall_o2o",
		"user_im_message_recall_group",
		"user_im_message_reaction_o2o",
		"user_im_message_reaction_group",
		"user_im_group_updated",
		"user_im_group_member_added",
		"user_im_group_member_exited",
		"user_im_group_disbanded",
		"user_oa_approval_task_created",
		"user_oa_approval_task_finished",
		"user_oa_approval_task_redirected",
		"user_oa_approval_instance_started",
		"user_oa_approval_instance_cc",
		"user_oa_approval_instance_terminated",
		"user_oa_approval_instance_finished",
		"user_voip_call_receive_invite",
		"user_voip_call_ended",
		"user_todo_task_create",
		"user_todo_task_update",
		"user_todo_task_delete",
		"user_mail_message_created",
		"user_card_action_triggered",
		"user_contact_friend_request_received",
		"user_contact_friend_added",
		"user_contact_emp_modify",
		"user_minutes_task_created",
		"user_minutes_summary_generated",
		"user_calendar_event_changed",
		"user_meeting_started",
		"user_meeting_member_joined",
		"user_meeting_ended",
		"user_meeting_invited",
		"user_drive_node_create",
		"user_drive_node_edit",
		"user_drive_node_recycle",
		"user_drive_node_rename",
		"user_drive_node_comment_create",
		"user_drive_node_comment_modify",
		"user_drive_node_comment_delete",
		"user_drive_node_member_add",
		"user_drive_node_member_modify",
		"user_drive_node_member_remove",
		"user_drive_node_share_scope_change",
		"user_aitable_record_created",
		"user_aitable_record_updated",
		"user_aitable_record_deleted",
		"user_aitable_field_created",
		"user_aitable_field_updated",
		"user_aitable_field_deleted",
		"user_aitable_view_created",
		"user_aitable_view_updated",
		"user_aitable_view_deleted",
		"user_aitable_table_created",
		"user_aitable_table_updated",
		"user_aitable_table_deleted",
		"user_aitable_dashboard_created",
		"user_aitable_dashboard_updated",
		"user_aitable_dashboard_deleted",
	}
	for _, definition := range personal.Catalog("yida", true, false) {
		allEventKeys = append(allEventKeys, definition.EventKey)
	}
	for _, eventKey := range allEventKeys {
		if !strings.Contains(combined.String(), eventKey) {
			t.Errorf("standalone event skill missing EventKey %q", eventKey)
		}
	}
}

func TestMiscSkillDoesNotOwnPersonalEvent(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	miscRoot := filepath.Join(root, "skills", "multi", "dingtalk-misc")
	miscPath := filepath.Join(miscRoot, "SKILL.md")
	content, err := os.ReadFile(miscPath)
	if err != nil {
		t.Fatalf("read %s: %v", miscPath, err)
	}
	parts := strings.SplitN(string(content), "---", 3)
	if len(parts) != 3 {
		t.Fatalf("%s missing YAML frontmatter", miscPath)
	}
	for _, forbidden := range []string{
		"个人 IM 事件",
		"实时监听消息",
		"被@消息",
		"群成员加入",
		"事件驱动 Agent",
		"dws event",
	} {
		if strings.Contains(parts[1], forbidden) {
			t.Errorf("%s frontmatter still claims personal Event trigger %q", miscPath, forbidden)
		}
	}
	for _, required := range []string{
		"dingtalk-event",
		"oa.md",
		"dev/event.md",
	} {
		if !strings.Contains(string(content), required) {
			t.Errorf("%s missing Event ownership handoff %q", miscPath, required)
		}
	}

	retiredNames := []string{
		"event.md",
		"event-im.md",
		"event-im-keys.md",
		"event-im-lifecycle.md",
		"event-im-operations.md",
		"event-im-output.md",
		"event-oa.md",
		"event-voip.md",
	}
	for _, name := range retiredNames {
		path := filepath.Join(miscRoot, "references", name)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("misc retains retired personal Event reference %s", path)
		}
	}
	devEventPath := filepath.Join(miscRoot, "references", "dev", "event.md")
	if _, err := os.Stat(devEventPath); err != nil {
		t.Errorf("DevApp event reference must remain at %s: %v", devEventPath, err)
	}
}

func TestCrossPlatformCoverageDocSkillPinsExactVersionRoutesAndHelpBudget(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	paths := []string{
		filepath.Join(root, "skills", "multi", "dingtalk-doc", "SKILL.md"),
		filepath.Join(root, "skills", "multi", "dingtalk-doc", "references", "doc.md"),
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(content)
		for _, required := range []string{
			"dws doc +version-save --node",
			"dws doc +version-list --node",
			"dws doc +version-revert --node",
		} {
			if !strings.Contains(text, required) {
				t.Errorf("%s missing exact version route %q", path, required)
			}
		}
		if strings.Contains(text, "dws doc +history-") {
			t.Errorf("%s recommends a history compatibility route", path)
		}
	}

	rootSkill, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"Help 不参与选路", "unknown flag", "统一恢复路径", "禁止试探后缀"} {
		if !strings.Contains(string(rootSkill), required) {
			t.Errorf("Doc root Skill missing Help budget rule %q", required)
		}
	}
}

func TestCrossPlatformCoverageDocSkillPinsTemplateSearchRequiredQuery(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	path := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", "..", "skills", "multi", "dingtalk-doc", "SKILL.md"))
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, route := range []string{
		"dws doc +template-list [--source MY\\|PUBLIC]",
		"dws doc +template-search --query <名称或关键词>",
		"dws doc +create-from-template --template-id <唯一ID>",
	} {
		if !strings.Contains(text, route) {
			t.Errorf("Doc Golden Route does not publish mutually exclusive template route %q", route)
		}
	}
	if strings.Contains(text, "`dws doc +template-search` →") {
		t.Fatal("Doc Golden Route still recommends template-search without --query")
	}
	for _, required := range []string{
		"准备 Help 时，本轮仅查一次",
		"--fields use_when,avoid_when,parameters,constraints,confirmation",
		"禁用产品级/`--all`",
		"Help 不参与选路",
		"禁止靠失败探测门禁",
		"已有或临时文件先暂存到 cwd",
	} {
		if !strings.Contains(text, required) {
			t.Errorf("Doc root Skill missing bounded Schema/input protocol %q", required)
		}
	}
}

func TestCrossPlatformCoverageDocSkillReferenceLoadingBudget(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	paths := []string{
		filepath.Join(root, "skills", "multi", "dingtalk-doc", "SKILL.md"),
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(content)
		for _, required := range []string{
			"禁止读取 reference",
			"最多读取一个",
			"复杂 JSONML",
			"append/overwrite",
		} {
			if !strings.Contains(text, required) {
				t.Errorf("%s missing bounded Reference rule %q", path, required)
			}
		}
		if strings.Contains(text, "只在任务命中时读取一个精确 reference") {
			t.Errorf("%s restores task-match-driven Reference loading", path)
		}
	}
}

func TestMinutesPermissionAddRequiresExplicitPolicy(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	paths := []string{
		filepath.Join(root, "skills", "multi", "dingtalk-minutes", "references", "minutes.md"),
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(content)
		for _, required := range []string{
			"`permission add` 的 `--policy` 是必填参数，没有默认值",
			"命令中仍必须显式传入 `--policy 4`",
		} {
			if !strings.Contains(text, required) {
				t.Errorf("%s missing permission add policy contract %q", path, required)
			}
		}
		if strings.Contains(text, "`permission add` 默认使用 `--policy 4`") {
			t.Errorf("%s still documents a nonexistent permission add policy default", path)
		}
	}
}

func TestAITablePsqlSkillDocumentsReadOnlyDiscoveryFlow(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
	paths := []string{
		filepath.Join(root, "skills", "multi", "dingtalk-aitable", "SKILL.md"),
		filepath.Join(root, "skills", "multi", "dingtalk-aitable", "references", "aitable.md"),
		filepath.Join(root, "skills", "multi", "dingtalk-aitable", "references", "aitable", "aitable-psql.md"),
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(content)
		for _, required := range []string{"psql", "PostgreSQL", "只读"} {
			if !strings.Contains(text, required) {
				t.Errorf("%s missing PostgreSQL query contract %q", path, required)
			}
		}
	}
}

func hasAny(s string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}
