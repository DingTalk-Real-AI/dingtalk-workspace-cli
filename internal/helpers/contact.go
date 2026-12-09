package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contract"
)

// ──────────────────────────────────────────────────────────
// dws contact — 通讯录
// ──────────────────────────────────────────────────────────

func parseCSVValues(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		var values []string
		if err := json.Unmarshal([]byte(raw), &values); err == nil {
			return cleanStringValues(values)
		}
		raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "["), "]"))
	}
	parts := strings.Split(raw, ",")
	return cleanStringValues(parts)
}

func cleanStringValues(parts []string) []string {
	values := make([]string, 0, len(parts))
	for _, p := range parts {
		v := strings.Trim(strings.TrimSpace(p), `"'`)
		if v != "" {
			values = append(values, v)
		}
	}
	return values
}

// contactUserIDFlagKeys 汇总 contact user get 支持的所有 flag 名（含 camelCase 派生与全小写写法），
// 在 RunE 中统一引用，避免每个调用点重复维护别名列表。
// camelCase 版本 --userId / --userIds 由 RegisterCamelCaseAliases 自动派生，--userid 为手写全小写别名。
var contactUserIDFlagKeys = []string{"ids", "user-id", "user-ids", "userId", "userIds", "userid"}

// contactRootDeptLikeTokens 是用户/模型常写错的"根部门占位符"。钉钉根部门 deptId 恒为 1。
// 在 contactParseInt64WithAliases 与 list-members 的 CSV 解析里命中这类值时，给出就近提示，避免调用方再去猜。
var contactRootDeptLikeTokens = map[string]struct{}{
	"self": {}, "me": {}, "root": {}, "0": {},
}

// contactFirstSetFlagName 返回 names 中第一个被用户显式传入的 flag 名（Changed=true）。
// 用于让报错文案显示用户实际输入的 flag 名，而不是主 flag 名，避免
// 出现 "用户传 --ids me 却被报 flag --id 不合法" 的错位。
func contactFirstSetFlagName(cmd *cobra.Command, names ...string) string {
	for _, n := range names {
		if f := cmd.Flag(n); f != nil && f.Changed {
			return n
		}
	}
	if len(names) > 0 {
		return names[0]
	}
	return ""
}

func contactAnyFlagChanged(cmd *cobra.Command, names ...string) bool {
	for _, n := range names {
		if f := cmd.Flag(n); f != nil && f.Changed {
			return true
		}
	}
	return false
}

func contactGetBoolWithAliases(cmd *cobra.Command, names ...string) (bool, bool) {
	for _, name := range names {
		if flag := cmd.Flag(name); flag != nil && flag.Changed {
			value, err := cmd.Flags().GetBool(name)
			return value, err == nil
		}
	}
	return false, false
}

func contactOptionalString(cmd *cobra.Command, primary string, aliases ...string) (string, bool) {
	names := append([]string{primary}, aliases...)
	if !contactAnyFlagChanged(cmd, names...) {
		return "", false
	}
	return strings.TrimSpace(flagOrFallback(cmd, primary, aliases...)), true
}

func contactOptionalDepartments(cmd *cobra.Command) ([]map[string]any, bool, error) {
	if !cmd.Flags().Changed("depts") {
		return nil, false, nil
	}
	raw := strings.TrimSpace(mustGetFlag(cmd, "depts"))
	if raw == "" {
		return nil, false, nil
	}
	var departments []map[string]any
	if err := json.Unmarshal([]byte(raw), &departments); err != nil {
		return nil, false, fmt.Errorf("--depts JSON 解析失败: %w\n  hint: 正确格式: [{\"deptId\":1}]", err)
	}
	return departments, true, nil
}

// contactParseInt64WithAliases 先在主 flag 与全部别名中找出用户实际传入的值（空则报 missing），
// 再走根部门占位符警告 + int64 解析，避免用户传别名时 RunE 读不到。
// 报错文案中使用用户实际输入的 flag 名（比如用户传 --ids me，错误里显示 --ids 而不是主 flag --id），
// 防止用户/LLM 被"我明明没传这个 flag 为啥报它"的错位文案带偏。
func contactParseInt64WithAliases(cmd *cobra.Command, primary string, aliases ...string) (int64, error) {
	if err := validateRequiredFlagWithAliases(cmd, primary, aliases...); err != nil {
		return 0, err
	}
	raw := strings.TrimSpace(flagOrFallback(cmd, primary, aliases...))
	setName := contactFirstSetFlagName(cmd, append([]string{primary}, aliases...)...)
	if _, ok := contactRootDeptLikeTokens[strings.ToLower(raw)]; ok {
		return 0, fmt.Errorf(
			"flag --%s 必须是整数；钉钉根部门 deptId=1，请使用 --%s 1", setName, setName)
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("flag --%s must be an integer: %w", setName, err)
	}
	return v, nil
}

// contactParseInt64Slice 将逗号分隔的整数字符串解析为 []int64，用于角色 ID / 部门 ID 列表。
func contactParseInt64Slice(raw string) ([]int64, error) {
	parts := parseCSVValues(raw)
	if len(parts) == 0 {
		return nil, errors.New("至少需要一个有效整数值")
	}
	out := make([]int64, 0, len(parts))
	for _, p := range parts {
		v, err := strconv.ParseInt(p, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%q 不是有效整数: %w", p, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// contactParseInt64SliceWithAliases 从主 flag 或别名中读取逗号分隔整数列表。
func contactParseInt64SliceWithAliases(cmd *cobra.Command, primary string, aliases ...string) ([]int64, error) {
	if err := validateRequiredFlagWithAliases(cmd, primary, aliases...); err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(flagOrFallback(cmd, primary, aliases...))
	out, err := contactParseInt64Slice(raw)
	if err != nil {
		return nil, fmt.Errorf("--%s %w", contactFirstSetFlagName(cmd, append([]string{primary}, aliases...)...), err)
	}
	return out, nil
}

// contactParseBoolWithAliases 从主 flag 或别名中读取布尔值。
func contactParseBoolWithAliases(cmd *cobra.Command, primary string, aliases ...string) (bool, error) {
	if err := validateRequiredFlagWithAliases(cmd, primary, aliases...); err != nil {
		return false, err
	}
	raw := strings.TrimSpace(flagOrFallback(cmd, primary, aliases...))
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("--%s 必须是 boolean: %w", contactFirstSetFlagName(cmd, append([]string{primary}, aliases...)...), err)
	}
	return v, nil
}

func newContactDeptCreateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "创建部门",
		Long: `在当前企业下创建部门。--create-dept-group 必须显式传 true 或 false。
不传 --parent 时使用企业根部门。该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。`,
		Example: `  dws contact dept create --name "新产品部" --create-dept-group=true
  dws contact dept create --name "研发一组" --parent 12345 --create-dept-group=false`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "name", "dept-name", "deptName"); err != nil {
				return err
			}
			name := strings.TrimSpace(flagOrFallback(cmd, "name", "dept-name", "deptName"))
			if name == "" {
				return fmt.Errorf("--%s 不能为空", contactFirstSetFlagName(cmd, "name", "dept-name", "deptName"))
			}
			createGroup, supplied := contactGetBoolWithAliases(cmd, "create-dept-group", "createDeptGroup")
			if !supplied {
				return fmt.Errorf("--create-dept-group 是必填参数，请显式指定 true 或 false")
			}
			toolArgs := map[string]any{
				"deptName":        name,
				"createDeptGroup": createGroup,
			}
			if contactAnyFlagChanged(cmd, "parent", "super-dept-id", "super-dept", "superDeptId") {
				parentID, err := contactParseInt64WithAliases(cmd, "parent", "super-dept-id", "super-dept", "superDeptId")
				if err != nil {
					return err
				}
				toolArgs["superDeptId"] = parentID
			}
			return callMCPToolContext(CommandContext(cmd), "department_create", toolArgs)
		},
	}
	cmd.Flags().String("name", "", "部门名称 (必填)")
	cmd.Flags().String("dept-name", "", "--name 的别名")
	_ = cmd.Flags().MarkHidden("dept-name")
	cmd.Flags().String("parent", "", "父部门 ID（可选，不传默认根部门）")
	cmd.Flags().String("super-dept-id", "", "--parent 的别名")
	cmd.Flags().String("super-dept", "", "--parent 的别名")
	_ = cmd.Flags().MarkHidden("super-dept-id")
	_ = cmd.Flags().MarkHidden("super-dept")
	cmd.Flags().Bool("create-dept-group", false, "是否创建部门群 (必填，需显式传 true 或 false)")
	cli.AnnotateRuntimeRequiredFlags(cmd, "name", "create-dept-group")
	return cmd
}

func newContactLabelCreateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "创建角色或角色组",
		Long: `创建通讯录角色（标签）或角色组，通过 --type 显式确认创建类型。

--type role  创建角色：必须通过 --parent-id 指定所属角色组 ID（可用 label list 查询）。
--type group 创建角色组：无需 --parent-id，服务端固定挂在根层级（parentId=-1）。
parentId 不接受 0；-1 仅表示根层级角色组，创建角色时必须传真实角色组 ID。

该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。`,
		Example: `  dws contact label create --name "管理员" --type role --parent-id 12345
  dws contact label create --name "管理层" --type group`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "name", "label-name", "labelName"); err != nil {
				return err
			}
			name := strings.TrimSpace(flagOrFallback(cmd, "name", "label-name", "labelName"))
			if name == "" {
				return fmt.Errorf("--%s 不能为空", contactFirstSetFlagName(cmd, "name", "label-name", "labelName"))
			}
			if err := validateRequiredFlagWithAliases(cmd, "type", "create-type", "label-type", "createType", "labelType"); err != nil {
				return err
			}
			createType := strings.TrimSpace(flagOrFallback(cmd, "type", "create-type", "label-type", "createType", "labelType"))
			switch createType {
			case "role", "group":
			default:
				return fmt.Errorf("--type 仅支持 role（角色）或 group（角色组），当前值 %q", createType)
			}
			parentIDSupplied := contactAnyFlagChanged(cmd, "parent-id", "parentId", "parent", "label-parent-id", "labelParentId")
			var parentID int64
			if createType == "role" {
				if !parentIDSupplied {
					return fmt.Errorf("创建角色（--type role）必须通过 --parent-id 指定所属角色组 ID；若要创建角色组请改用 --type group")
				}
				parentIDRaw := strings.TrimSpace(flagOrFallback(cmd, "parent-id", "parentId", "parent", "label-parent-id", "labelParentId"))
				var err error
				parentID, err = strconv.ParseInt(parentIDRaw, 10, 64)
				if err != nil {
					return fmt.Errorf("--%s must be an integer: %w", contactFirstSetFlagName(cmd, "parent-id", "parentId", "parent", "label-parent-id", "labelParentId"), err)
				}
				if parentID <= 0 {
					return fmt.Errorf("--parent-id 必须是有效的角色组 ID（正整数）；创建角色组请改用 --type group（无需 --parent-id）")
				}
			} else if parentIDSupplied {
				return fmt.Errorf("创建角色组（--type group）无需 --parent-id，服务端固定挂在根层级；若要在指定组下创建角色请改用 --type role")
			}
			if createType == "group" {
				parentID = -1
			}
			return callMCPToolContext(CommandContext(cmd), "add_label", map[string]any{
				"parentId": parentID,
				"labelModel": map[string]any{
					"name": name,
				},
			})
		},
	}
	cmd.Flags().String("name", "", "角色或角色组名称 (必填)")
	cmd.Flags().String("label-name", "", "--name 的别名")
	_ = cmd.Flags().MarkHidden("label-name")
	cmd.Flags().String("type", "", "创建类型 (必填)：role 角色（需 --parent-id 指定所属角色组），group 角色组（挂在根层级）")
	cmd.Flags().String("create-type", "", "--type 的别名")
	cmd.Flags().String("label-type", "", "--type 的别名")
	_ = cmd.Flags().MarkHidden("create-type")
	_ = cmd.Flags().MarkHidden("label-type")
	cmd.Flags().String("parent-id", "", "所属角色组 ID（--type role 时必填，正整数）")
	cmd.Flags().String("parentId", "", "--parent-id 的别名")
	cmd.Flags().String("parent", "", "--parent-id 的别名")
	cmd.Flags().String("label-parent-id", "", "--parent-id 的别名")
	cmd.Flags().String("labelParentId", "", "--parent-id 的别名")
	_ = cmd.Flags().MarkHidden("parentId")
	_ = cmd.Flags().MarkHidden("parent")
	_ = cmd.Flags().MarkHidden("label-parent-id")
	_ = cmd.Flags().MarkHidden("labelParentId")
	cli.AnnotateRuntimeRequiredFlags(cmd, "name", "type")
	return cmd
}

func newContactLabelUpdateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update",
		Aliases: []string{"modify", "edit"},
		Short:   "修改角色名称",
		Long:    `修改指定角色（标签）的名称。该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。`,
		Example: `  dws contact label update --id 12345 --name "新名称"`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			labelID, err := contactParseInt64WithAliases(cmd, "id", "label-id", "labelId", "role-id")
			if err != nil {
				return err
			}
			if err := validateRequiredFlagWithAliases(cmd, "name", "label-name", "labelName"); err != nil {
				return err
			}
			name := strings.TrimSpace(flagOrFallback(cmd, "name", "label-name", "labelName"))
			if name == "" {
				return fmt.Errorf("--%s 不能为空", contactFirstSetFlagName(cmd, "name", "label-name", "labelName"))
			}
			return callMCPToolContext(CommandContext(cmd), "update_label", map[string]any{
				"labelId": labelID,
				"label": map[string]any{
					"name": name,
				},
			})
		},
	}
	cmd.Flags().String("id", "", "角色 ID (必填)")
	cmd.Flags().String("label-id", "", "--id 的别名")
	cmd.Flags().String("role-id", "", "--id 的别名")
	_ = cmd.Flags().MarkHidden("label-id")
	_ = cmd.Flags().MarkHidden("role-id")
	cmd.Flags().String("name", "", "角色新名称 (必填)")
	cmd.Flags().String("label-name", "", "--name 的别名")
	_ = cmd.Flags().MarkHidden("label-name")
	cli.AnnotateRuntimeRequiredFlags(cmd, "id", "name")
	return cmd
}

func newContactLabelDeleteCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "delete",
		Aliases: []string{"remove", "rm"},
		Short:   "删除角色或角色组",
		Long: `根据 ID 删除通讯录中的角色（标签）或角色组。删除角色组时会同时删除组下所有角色。
该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。`,
		Example: `  dws contact label delete --id 12345`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			id, err := contactParseInt64WithAliases(cmd, "id", "label-id", "labelId", "role-id")
			if err != nil {
				return err
			}
			return callMCPToolContext(CommandContext(cmd), "delete_label", map[string]any{
				"id": id,
			})
		},
	}
	cmd.Flags().String("id", "", "要删除的角色或角色组 ID (必填)")
	cmd.Flags().String("label-id", "", "--id 的别名")
	cmd.Flags().String("role-id", "", "--id 的别名")
	_ = cmd.Flags().MarkHidden("label-id")
	_ = cmd.Flags().MarkHidden("role-id")
	cli.AnnotateRuntimeRequiredFlags(cmd, "id")
	return cmd
}

func newContactLabelAddMembersCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add-members",
		Short: "给成员添加角色",
		Long: `为指定成员批量添加角色（标签）。--id 为角色 ID，支持逗号分隔多个角色。
该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。`,
		Example: `  dws contact label add-members --id 12345 --users user1,user2`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			labelIDs, err := contactParseInt64SliceWithAliases(cmd, "id", "label-id", "labelId", "role-id")
			if err != nil {
				return err
			}
			if err := validateRequiredFlagWithAliases(cmd, "users", "user-ids", "userIds", "staff-ids", "staffIds"); err != nil {
				return err
			}
			staffIDs := parseCSVValues(flagOrFallback(cmd, "users", "user-ids", "userIds", "staff-ids", "staffIds"))
			if len(staffIDs) == 0 {
				return fmt.Errorf("--users 至少需要一个成员 ID")
			}
			return callMCPToolContext(CommandContext(cmd), "add_label_members", map[string]any{
				"labelIds": labelIDs,
				"staffIds": staffIDs,
			})
		},
	}
	cmd.Flags().String("id", "", "角色 ID 列表，逗号分隔 (必填)")
	cmd.Flags().String("label-id", "", "--id 的别名")
	cmd.Flags().String("role-id", "", "--id 的别名")
	_ = cmd.Flags().MarkHidden("label-id")
	_ = cmd.Flags().MarkHidden("role-id")
	cmd.Flags().String("users", "", "成员 userId 列表，逗号分隔 (必填)")
	cmd.Flags().String("user-ids", "", "--users 的别名")
	cmd.Flags().String("userIds", "", "--users 的别名")
	cmd.Flags().String("staff-ids", "", "--users 的别名")
	cmd.Flags().String("staffIds", "", "--users 的别名")
	_ = cmd.Flags().MarkHidden("user-ids")
	_ = cmd.Flags().MarkHidden("userIds")
	_ = cmd.Flags().MarkHidden("staff-ids")
	_ = cmd.Flags().MarkHidden("staffIds")
	cli.AnnotateRuntimeRequiredFlags(cmd, "id", "users")
	return cmd
}

func newContactLabelRemoveMembersCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "remove-members",
		Aliases: []string{"delete-members"},
		Short:   "移除成员角色",
		Long: `从指定成员身上批量移除角色（标签）。--id 为角色 ID，支持逗号分隔多个角色。
该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。`,
		Example: `  dws contact label remove-members --id 12345 --users user1,user2`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			labelIDs, err := contactParseInt64SliceWithAliases(cmd, "id", "label-id", "labelId", "role-id")
			if err != nil {
				return err
			}
			if err := validateRequiredFlagWithAliases(cmd, "users", "user-ids", "userIds", "staff-ids", "staffIds"); err != nil {
				return err
			}
			staffIDs := parseCSVValues(flagOrFallback(cmd, "users", "user-ids", "userIds", "staff-ids", "staffIds"))
			if len(staffIDs) == 0 {
				return fmt.Errorf("--users 至少需要一个成员 ID")
			}
			return callMCPToolContext(CommandContext(cmd), "remove_label_members", map[string]any{
				"labelIds": labelIDs,
				"staffIds": staffIDs,
			})
		},
	}
	cmd.Flags().String("id", "", "角色 ID 列表，逗号分隔 (必填)")
	cmd.Flags().String("label-id", "", "--id 的别名")
	cmd.Flags().String("role-id", "", "--id 的别名")
	_ = cmd.Flags().MarkHidden("label-id")
	_ = cmd.Flags().MarkHidden("role-id")
	cmd.Flags().String("users", "", "成员 userId 列表，逗号分隔 (必填)")
	cmd.Flags().String("user-ids", "", "--users 的别名")
	cmd.Flags().String("userIds", "", "--users 的别名")
	cmd.Flags().String("staff-ids", "", "--users 的别名")
	cmd.Flags().String("staffIds", "", "--users 的别名")
	_ = cmd.Flags().MarkHidden("user-ids")
	_ = cmd.Flags().MarkHidden("userIds")
	_ = cmd.Flags().MarkHidden("staff-ids")
	_ = cmd.Flags().MarkHidden("staffIds")
	cli.AnnotateRuntimeRequiredFlags(cmd, "id", "users")
	return cmd
}

func newContactLabelUpdateMemberScopeCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update-member-scope",
		Aliases: []string{"set-member-scope"},
		Short:   "修改角色管理范围",
		Long: `修改指定成员在某个角色下的管理范围（部门列表）。
该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。`,
		Example: `  dws contact label update-member-scope --user user1 --id 12345 --depts 1,2`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "user", "staff-id", "staffId", "user-id", "userId"); err != nil {
				return err
			}
			staffID := strings.TrimSpace(flagOrFallback(cmd, "user", "staff-id", "staffId", "user-id", "userId"))
			if staffID == "" {
				return fmt.Errorf("--%s 不能为空", contactFirstSetFlagName(cmd, "user", "staff-id", "staffId", "user-id", "userId"))
			}
			labelID, err := contactParseInt64WithAliases(cmd, "id", "label-id", "labelId", "role-id")
			if err != nil {
				return err
			}
			deptIDs, err := contactParseInt64SliceWithAliases(cmd, "depts", "dept-ids", "deptIds")
			if err != nil {
				return err
			}
			return callMCPToolContext(CommandContext(cmd), "update_label_member_scope", map[string]any{
				"staffId": staffID,
				"labelId": labelID,
				"deptIds": deptIDs,
			})
		},
	}
	cmd.Flags().String("user", "", "成员 staffId / userId (必填)")
	cmd.Flags().String("staff-id", "", "--user 的别名")
	cmd.Flags().String("staffId", "", "--user 的别名")
	cmd.Flags().String("user-id", "", "--user 的别名")
	cmd.Flags().String("userId", "", "--user 的别名")
	_ = cmd.Flags().MarkHidden("staff-id")
	_ = cmd.Flags().MarkHidden("staffId")
	_ = cmd.Flags().MarkHidden("user-id")
	_ = cmd.Flags().MarkHidden("userId")
	cmd.Flags().String("id", "", "角色 ID (必填)")
	cmd.Flags().String("label-id", "", "--id 的别名")
	cmd.Flags().String("role-id", "", "--id 的别名")
	_ = cmd.Flags().MarkHidden("label-id")
	_ = cmd.Flags().MarkHidden("role-id")
	cmd.Flags().String("depts", "", "可管理部门 ID 列表，逗号分隔 (必填)")
	cmd.Flags().String("dept-ids", "", "--depts 的别名")
	cmd.Flags().String("deptIds", "", "--depts 的别名")
	_ = cmd.Flags().MarkHidden("dept-ids")
	_ = cmd.Flags().MarkHidden("deptIds")
	cli.AnnotateRuntimeRequiredFlags(cmd, "user", "id", "depts")
	return cmd
}

func newContactExtFieldListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "列出企业自定义成员字段",
		Long: `列出企业内所有自定义成员字段（包括系统预置字段和企业自定义字段）及其属性。
认证信息（corpId、optUserId）由系统自动注入，无需手动传入。`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return callMCPToolContext(CommandContext(cmd), "get_org_ext_fields", map[string]any{})
		},
	}
	return cmd
}

func newContactExtFieldCreateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "创建自定义字段",
		Long: `在通讯录中创建新的自定义成员字段。
该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。`,
		Example: `  dws contact ext-field create --name "职级"`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "name", "field-name", "fieldName"); err != nil {
				return err
			}
			name := strings.TrimSpace(flagOrFallback(cmd, "name", "field-name", "fieldName"))
			if name == "" {
				return fmt.Errorf("--%s 不能为空", contactFirstSetFlagName(cmd, "name", "field-name", "fieldName"))
			}
			return callMCPToolContext(CommandContext(cmd), "add_org_ext_attrs", map[string]any{
				"orgEmpAttrModels": []map[string]any{
					{"name": name, "orgSelfTag": int64(1), "newAdd": true},
				},
			})
		},
	}
	cmd.Flags().String("name", "", "自定义字段显示名称 (必填)")
	cmd.Flags().String("field-name", "", "--name 的别名")
	_ = cmd.Flags().MarkHidden("field-name")
	cli.AnnotateRuntimeRequiredFlags(cmd, "name")
	return cmd
}

func newContactExtFieldUpdateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update",
		Aliases: []string{"modify", "edit"},
		Short:   "更新自定义字段设置",
		Long: `更新指定自定义字段的属性设置，如 clientDisplay（是否在 profile 展示）、isSearch（是否支持搜索）等。
该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。`,
		Example: `  dws contact ext-field update --code "rank" --client-display true --is-search false`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "code", "field-code", "fieldCode"); err != nil {
				return err
			}
			code := strings.TrimSpace(flagOrFallback(cmd, "code", "field-code", "fieldCode"))
			if code == "" {
				return fmt.Errorf("--%s 不能为空", contactFirstSetFlagName(cmd, "code", "field-code", "fieldCode"))
			}
			orgSelfTagRaw := strings.TrimSpace(flagOrFallback(cmd, "org-self-tag", "field-type", "fieldType"))
			var orgSelfTag int64
			if orgSelfTagRaw != "" {
				var err error
				orgSelfTag, err = strconv.ParseInt(orgSelfTagRaw, 10, 64)
				if err != nil {
					return fmt.Errorf("--%s 必须是整数: %w", contactFirstSetFlagName(cmd, "org-self-tag", "field-type", "fieldType"), err)
				}
			} else {
				orgSelfTag = 1
			}
			clientDisplay, err := contactParseBoolWithAliases(cmd, "client-display", "clientDisplay")
			if err != nil {
				return err
			}
			isSearch, err := contactParseBoolWithAliases(cmd, "is-search", "isSearch")
			if err != nil {
				return err
			}
			return callMCPToolContext(CommandContext(cmd), "update_org_ext_attrs", map[string]any{
				"orgEmpAttrModels": []map[string]any{
					{"code": code, "orgSelfTag": orgSelfTag, "clientDisplay": clientDisplay, "isSearch": isSearch},
				},
			})
		},
	}
	cmd.Flags().String("code", "", "自定义字段编码 (必填)")
	cmd.Flags().String("field-code", "", "--code 的别名")
	cmd.Flags().String("fieldCode", "", "--code 的别名")
	_ = cmd.Flags().MarkHidden("field-code")
	_ = cmd.Flags().MarkHidden("fieldCode")
	cmd.Flags().String("org-self-tag", "1", "字段类型：1 企业个性化字段，0 默认扩展字段")
	cmd.Flags().String("field-type", "", "--org-self-tag 的别名")
	cmd.Flags().String("fieldType", "", "--org-self-tag 的别名")
	_ = cmd.Flags().MarkHidden("field-type")
	_ = cmd.Flags().MarkHidden("fieldType")
	cmd.Flags().String("client-display", "", "是否在客户端展示：true / false (必填)")
	cmd.Flags().String("clientDisplay", "", "--client-display 的别名")
	_ = cmd.Flags().MarkHidden("clientDisplay")
	cmd.Flags().String("is-search", "", "是否支持搜索：true / false (必填)")
	cmd.Flags().String("isSearch", "", "--is-search 的别名")
	_ = cmd.Flags().MarkHidden("isSearch")
	cli.AnnotateRuntimeRequiredFlags(cmd, "code", "client-display", "is-search")
	return cmd
}

func newContactExtFieldDeleteCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "delete",
		Aliases: []string{"remove", "rm"},
		Short:   "删除自定义字段",
		Long:    `删除指定的自定义成员字段。该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。`,
		Example: `  dws contact ext-field delete --code "rank"`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "code", "field-code", "fieldCode"); err != nil {
				return err
			}
			code := strings.TrimSpace(flagOrFallback(cmd, "code", "field-code", "fieldCode"))
			if code == "" {
				return fmt.Errorf("--%s 不能为空", contactFirstSetFlagName(cmd, "code", "field-code", "fieldCode"))
			}
			orgSelfTagRaw := strings.TrimSpace(flagOrFallback(cmd, "org-self-tag", "field-type", "fieldType"))
			var orgSelfTag int64
			if orgSelfTagRaw != "" {
				var err error
				orgSelfTag, err = strconv.ParseInt(orgSelfTagRaw, 10, 64)
				if err != nil {
					return fmt.Errorf("--%s 必须是整数: %w", contactFirstSetFlagName(cmd, "org-self-tag", "field-type", "fieldType"), err)
				}
			} else {
				orgSelfTag = 1
			}
			return callMCPToolContext(CommandContext(cmd), "remove_org_ext_attrs", map[string]any{
				"orgEmpAttrModels": []map[string]any{
					{"code": code, "orgSelfTag": orgSelfTag, "toDelete": true},
				},
			})
		},
	}
	cmd.Flags().String("code", "", "自定义字段编码 (必填)")
	cmd.Flags().String("field-code", "", "--code 的别名")
	cmd.Flags().String("fieldCode", "", "--code 的别名")
	_ = cmd.Flags().MarkHidden("field-code")
	_ = cmd.Flags().MarkHidden("fieldCode")
	cmd.Flags().String("org-self-tag", "1", "字段类型：1 企业个性化字段，0 默认扩展字段")
	cmd.Flags().String("field-type", "", "--org-self-tag 的别名")
	cmd.Flags().String("fieldType", "", "--org-self-tag 的别名")
	_ = cmd.Flags().MarkHidden("field-type")
	_ = cmd.Flags().MarkHidden("fieldType")
	cli.AnnotateRuntimeRequiredFlags(cmd, "code")
	return cmd
}

func newContactDeptUpdateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update",
		Aliases: []string{"modify", "edit"},
		Short:   "更新部门信息",
		Long:    "更新部门名称，并可选择调整父部门。该写操作执行前需要确认，自动化场景在用户明确授权后传 --yes。",
		Example: `  dws contact dept update --dept 12345 --name "新部门名"
  dws contact dept update --dept 12345 --name "新名称" --parent 67890`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			deptID, err := contactParseInt64WithAliases(cmd, "dept", "id", "ids", "dept-id", "dept-ids", "deptId", "deptIds")
			if err != nil {
				return err
			}
			if err := validateRequiredFlagWithAliases(cmd, "name", "dept-name", "deptName"); err != nil {
				return err
			}
			name := strings.TrimSpace(flagOrFallback(cmd, "name", "dept-name", "deptName"))
			if name == "" {
				return fmt.Errorf("--%s 不能为空", contactFirstSetFlagName(cmd, "name", "dept-name", "deptName"))
			}
			toolArgs := map[string]any{"deptId": deptID, "deptName": name}
			if contactAnyFlagChanged(cmd, "parent", "super-dept-id", "super-dept", "superDeptId") {
				parentID, err := contactParseInt64WithAliases(cmd, "parent", "super-dept-id", "super-dept", "superDeptId")
				if err != nil {
					return err
				}
				toolArgs["superDeptId"] = parentID
			}
			return callMCPToolContext(CommandContext(cmd), "department_update", toolArgs)
		},
	}
	cmd.Flags().String("dept", "", "部门 ID (必填)")
	cmd.Flags().String("name", "", "新部门名称 (必填)")
	cmd.Flags().String("dept-name", "", "--name 的别名")
	_ = cmd.Flags().MarkHidden("dept-name")
	cmd.Flags().String("parent", "", "新父部门 ID（可选）")
	cmd.Flags().String("super-dept-id", "", "--parent 的别名")
	cmd.Flags().String("super-dept", "", "--parent 的别名")
	_ = cmd.Flags().MarkHidden("super-dept-id")
	_ = cmd.Flags().MarkHidden("super-dept")
	cli.AnnotateRuntimeRequiredFlags(cmd, "dept", "name")
	return cmd
}

func newContactUserUpdateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update",
		Aliases: []string{"modify", "edit"},
		Short:   "修改员工信息",
		Long:    "修改员工的企业内姓名、所属部门或直属主管。至少提供一个修改项，执行前需要确认。",
		Example: `  dws contact user update --user-id user001 --org-user-name "张三三"
  dws contact user update --user-id user001 --depts '[{"deptId":1}]'`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "user-id", "id", "userid", "userId"); err != nil {
				return err
			}
			userID := strings.TrimSpace(flagOrFallback(cmd, "user-id", "id", "userid", "userId"))
			if userID == "" {
				return fmt.Errorf("--user-id 不能为空")
			}
			toolArgs := map[string]any{"userId": userID}
			changed := false
			if value, supplied := contactOptionalString(cmd, "org-user-name", "orgUserName"); supplied && value != "" {
				toolArgs["orgUserName"] = value
				changed = true
			}
			departments, supplied, err := contactOptionalDepartments(cmd)
			if err != nil {
				return err
			}
			if supplied {
				toolArgs["depts"] = departments
				changed = true
			}
			if value, supplied := contactOptionalString(cmd, "master-user-id", "masterUserId"); supplied && value != "" {
				toolArgs["masterUserId"] = value
				changed = true
			}
			if !changed {
				return fmt.Errorf("至少需要一个修改项：--org-user-name、--depts 或 --master-user-id")
			}
			return callMCPToolContext(CommandContext(cmd), "employee_update", toolArgs)
		},
	}
	cmd.Flags().String("user-id", "", "要修改的员工 userId (必填)")
	cmd.Flags().String("id", "", "--user-id 的别名")
	cmd.Flags().String("userid", "", "--user-id 的别名")
	_ = cmd.Flags().MarkHidden("id")
	_ = cmd.Flags().MarkHidden("userid")
	cmd.Flags().String("org-user-name", "", "员工在企业内的名称（可选）")
	cmd.Flags().String("depts", "", "员工所属部门列表 JSON 数组（可选），格式: [{\"deptId\":1}]")
	cmd.Flags().String("master-user-id", "", "直属主管 userId（可选）")
	cli.AnnotateRuntimeRequiredFlags(cmd, "user-id")
	cli.AnnotateRuntimeConstraints(cmd, cli.RuntimeSchemaConstraints{
		RequireOneOf: [][]string{{"org-user-name", "depts", "master-user-id"}},
	})
	return cmd
}

func newContactUserUpdateSelfCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update-self",
		Aliases: []string{"update-me", "update-self-profile", "edit-self", "modify-self"},
		Short:   "更新当前用户自己的 profile 信息",
		Long:    "更新当前用户的昵称或头像。头像需先上传到钉盘取得 fileId；执行前需要确认。",
		Example: `  dws contact user update-self --nick "新昵称"
  dws contact user update-self --avatar-file-id "file-id"`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			toolArgs := map[string]any{}
			if value, supplied := contactOptionalString(cmd, "nick"); supplied && value != "" {
				toolArgs["nick"] = value
			}
			if value, supplied := contactOptionalString(cmd, "avatar-file-id", "avatarFileId"); supplied && value != "" {
				toolArgs["avatarFileId"] = value
			}
			if len(toolArgs) == 0 {
				return fmt.Errorf("至少需要一个修改项：--nick 或 --avatar-file-id")
			}
			return callMCPToolContext(CommandContext(cmd), "self_user_profile_update", toolArgs)
		},
	}
	cmd.Flags().String("nick", "", "新昵称（可选）")
	cmd.Flags().String("avatar-file-id", "", "新头像在钉盘的 fileId（可选）")
	cli.AnnotateRuntimeConstraints(cmd, cli.RuntimeSchemaConstraints{
		RequireOneOf: [][]string{{"nick", "avatar-file-id"}},
	})
	return cmd
}

func newContactUserUpdateOwnnessCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update-ownness",
		Aliases: []string{"set-ownness"},
		Short:   "更新用户个人状态",
		Long:    "更新指定用户的个人状态文本（展示在个人资料与聊天会话中，如「居家办公中」）。执行前需要确认，自动化场景在用户明确授权后传 --yes。",
		Example: `  dws contact user update-ownness --user-id user001 --ownness-text "居家办公中"`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "user-id", "id", "userid", "userId"); err != nil {
				return err
			}
			userID := strings.TrimSpace(flagOrFallback(cmd, "user-id", "id", "userid", "userId"))
			if userID == "" {
				return fmt.Errorf("--user-id 不能为空")
			}
			if err := validateRequiredFlagWithAliases(cmd, "ownness-text", "ownnessText"); err != nil {
				return err
			}
			ownnessText := strings.TrimSpace(flagOrFallback(cmd, "ownness-text", "ownnessText"))
			if ownnessText == "" {
				return fmt.Errorf("--ownness-text 不能为空")
			}
			return callMCPToolContext(CommandContext(cmd), "user_ownness_update", map[string]any{
				"userId":      userID,
				"ownnessText": ownnessText,
			})
		},
	}
	cmd.Flags().String("user-id", "", "要更新个人状态的用户 userId (必填)")
	cmd.Flags().String("id", "", "--user-id 的别名")
	cmd.Flags().String("userid", "", "--user-id 的别名")
	_ = cmd.Flags().MarkHidden("id")
	_ = cmd.Flags().MarkHidden("userid")
	cmd.Flags().String("ownness-text", "", "个人状态文本 (必填)，如 \"居家办公中\"")
	cli.AnnotateRuntimeRequiredFlags(cmd, "user-id", "ownness-text")
	return cmd
}

func newContactAccountUpdateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update",
		Aliases: []string{"modify", "edit"},
		Short:   "更新企业账号用户信息",
		Long:    "更新企业账号的员工姓名、部门、直属主管、昵称或头像。至少提供一个修改项，执行前需要确认。",
		Example: `  dws contact account update --user-id user001 --org-user-name "张三"
  dws contact account update --user-id user001 --nick "新昵称" --avatar-file-id "file-id"`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "user-id", "id", "userid", "userId"); err != nil {
				return err
			}
			userID := strings.TrimSpace(flagOrFallback(cmd, "user-id", "id", "userid", "userId"))
			if userID == "" {
				return fmt.Errorf("--user-id 不能为空")
			}
			toolArgs := map[string]any{"userId": userID}
			if value, supplied := contactOptionalString(cmd, "org-user-name", "orgUserName"); supplied && value != "" {
				toolArgs["orgUserName"] = value
			}
			departments, supplied, err := contactOptionalDepartments(cmd)
			if err != nil {
				return err
			}
			if supplied {
				toolArgs["depts"] = departments
			}
			if value, supplied := contactOptionalString(cmd, "master-user-id", "masterUserId"); supplied && value != "" {
				toolArgs["masterUserId"] = value
			}
			if value, supplied := contactOptionalString(cmd, "nick"); supplied && value != "" {
				toolArgs["nick"] = value
			}
			if value, supplied := contactOptionalString(cmd, "avatar-file-id", "avatarFileId"); supplied && value != "" {
				toolArgs["avatarFileId"] = value
			}
			if len(toolArgs) == 1 {
				return fmt.Errorf("至少需要一个修改项：--org-user-name、--depts、--master-user-id、--nick 或 --avatar-file-id")
			}
			return callMCPToolContext(CommandContext(cmd), "exclusive_account_user_update", toolArgs)
		},
	}
	cmd.Flags().String("user-id", "", "被修改企业账号的 userId (必填)")
	cmd.Flags().String("id", "", "--user-id 的别名")
	cmd.Flags().String("userid", "", "--user-id 的别名")
	_ = cmd.Flags().MarkHidden("id")
	_ = cmd.Flags().MarkHidden("userid")
	cmd.Flags().String("org-user-name", "", "企业账号在企业内的员工姓名（可选）")
	cmd.Flags().String("depts", "", "部门列表 JSON 数组（可选），格式: [{\"deptId\":1}]")
	cmd.Flags().String("master-user-id", "", "直属主管 userId（可选）")
	cmd.Flags().String("nick", "", "企业账号自身昵称（可选）")
	cmd.Flags().String("avatar-file-id", "", "企业账号头像在钉盘的 fileId（可选）")
	cli.AnnotateRuntimeRequiredFlags(cmd, "user-id")
	cli.AnnotateRuntimeConstraints(cmd, cli.RuntimeSchemaConstraints{
		RequireOneOf: [][]string{{"org-user-name", "depts", "master-user-id", "nick", "avatar-file-id"}},
	})
	return cmd
}

// ── 企业申请/邀请与账号状态辅助解析 ──────────────────────────

// contactParseStatusWithAliases 解析必填的整型状态 flag 并校验枚举取值。
// allowedDesc 用于报错文案（如 "1（未处理）/ 2（已同意）"）。
func contactParseStatusWithAliases(cmd *cobra.Command, primary, allowedDesc string, allowedValues ...int64) (int64, error) {
	if err := validateRequiredFlagWithAliases(cmd, primary); err != nil {
		return 0, err
	}
	raw := strings.TrimSpace(flagOrFallback(cmd, primary))
	setName := contactFirstSetFlagName(cmd, primary)
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("--%s 必须是整数: %w", setName, err)
	}
	for _, allowed := range allowedValues {
		if v == allowed {
			return v, nil
		}
	}
	return 0, fmt.Errorf("--%s 取值必须是 %s，当前值 %d", setName, allowedDesc, v)
}

// contactParsePageSizeWithAliases 解析每页条数 flag（默认值在注册时给出），校验 1..max 区间。
func contactParsePageSizeWithAliases(cmd *cobra.Command, primary string, max int64, aliases ...string) (int64, error) {
	raw := strings.TrimSpace(flagOrFallback(cmd, primary, aliases...))
	setName := contactFirstSetFlagName(cmd, append([]string{primary}, aliases...)...)
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("--%s 必须是整数: %w", setName, err)
	}
	if v < 1 || v > max {
		return 0, fmt.Errorf("--%s 取值范围 1-%d，当前值 %d", setName, max, v)
	}
	return v, nil
}

// contactParseOptionalInt64WithAliases 解析可选整型 flag；未传或传空返回 (0, false)。
func contactParseOptionalInt64WithAliases(cmd *cobra.Command, primary string, aliases ...string) (int64, bool, error) {
	if !contactAnyFlagChanged(cmd, append([]string{primary}, aliases...)...) {
		return 0, false, nil
	}
	raw := strings.TrimSpace(flagOrFallback(cmd, primary, aliases...))
	if raw == "" {
		return 0, false, nil
	}
	setName := contactFirstSetFlagName(cmd, append([]string{primary}, aliases...)...)
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("--%s 必须是整数: %w", setName, err)
	}
	return v, true, nil
}

// contactOptionalBoolFlag 读取可选布尔 flag（String 注册，值 true/false）；
// 未传或传空返回 nil，传入但解析失败时报错。
func contactOptionalBoolFlag(cmd *cobra.Command, name string) (*bool, error) {
	if !cmd.Flags().Changed(name) {
		return nil, nil
	}
	raw := strings.TrimSpace(mustGetFlag(cmd, name))
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return nil, fmt.Errorf("--%s 必须是 boolean（true/false）: %w", name, err)
	}
	return &v, nil
}

// contactRequireNoAuditFlag 读取 --no-audit 布尔 flag（必须显式传值），
// 返回对应 auditType：true→0（免审核），false→1（需管理员审核）。
func contactRequireNoAuditFlag(cmd *cobra.Command) (int64, error) {
	if !cmd.Flags().Changed("no-audit") {
		return 0, fmt.Errorf("必须显式传 --no-audit true/false：true=免审核（申请自动通过），false=需管理员审核")
	}
	noAudit, err := cmd.Flags().GetBool("no-audit")
	if err != nil {
		return 0, fmt.Errorf("--no-audit 解析失败: %w", err)
	}
	if noAudit {
		return 0, nil
	}
	return 1, nil
}

// contactParseOrgApplyID 解析成员申请记录 ID（来自 org apply-list 返回的 id 字段）。
func contactParseOrgApplyID(cmd *cobra.Command, primary string, aliases ...string) (int64, error) {
	if err := validateRequiredFlagWithAliases(cmd, primary, aliases...); err != nil {
		return 0, err
	}
	raw := strings.TrimSpace(flagOrFallback(cmd, primary, aliases...))
	setName := contactFirstSetFlagName(cmd, append([]string{primary}, aliases...)...)
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("--%s 必须是整数（申请记录 ID 来自 dws contact org apply-list 的 id 字段）: %w", setName, err)
	}
	return v, nil
}

// contactNoAuditArgs 是 org/dept invite-audit 的 Args 校验：正常拒绝位置参数，
// 但将 pflag 布尔 flag 不吞并的后置值（--no-audit true / --no-audit false）
// 归并回 flag 值，避免用户/LLM 的常见写法被当作位置参数拒绝。
func contactNoAuditArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 1 && cmd.Flags().Changed("no-audit") {
		switch strings.ToLower(strings.TrimSpace(args[0])) {
		case "true", "false":
			_ = cmd.Flags().Set("no-audit", args[0])
			args = nil
		}
	}
	if len(args) > 0 {
		return fmt.Errorf("unknown command %q（--no-audit 为布尔 flag：裸传 --no-audit 即 true，显式取值用 --no-audit=false）", args[0])
	}
	return nil
}

// newContactExclusiveAccountSetStatusCommand 构造 exclusive-account disable/enable 命令。
// 两者共用 exclusive_account_set_status MCP 工具，目标状态由 statusValue 固定。
func newContactExclusiveAccountSetStatusCommand(verb, verbLabel, statusValue string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   verb,
		Short: verbLabel + "企业账号",
		Long:  verbLabel + "当前企业的专属登录账号（停用后该账号无法登录钉钉，启用后恢复登录）。需要企业管理员权限，执行前需要确认。",
		Example: `  dws contact exclusive-account ` + verb + ` --staff-id user001

  # 查询 userId: dws contact user search --keyword "姓名"`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "staff-id", "user-id", "userid", "staffId"); err != nil {
				return err
			}
			staffID := strings.TrimSpace(flagOrFallback(cmd, "staff-id", "user-id", "userid", "staffId"))
			if staffID == "" {
				return fmt.Errorf("--%s 不能为空", contactFirstSetFlagName(cmd, "staff-id", "user-id", "userid", "staffId"))
			}
			return callMCPToolContext(CommandContext(cmd), "exclusive_account_set_status", map[string]any{
				// MCP 工具运行时入参字段名为 uesrId（平台 inputMappings 的历史笔误，
				// 已发布版本不可改名），CLI 传参必须与其保持一致，勿"修正"为 userId。
				"uesrId": staffID,
				"status": statusValue,
			})
		},
	}
	cmd.Flags().String("staff-id", "", "企业账号的员工 userid (必填)")
	cmd.Flags().String("user-id", "", "--staff-id 的别名")
	cmd.Flags().String("userid", "", "--staff-id 的别名")
	_ = cmd.Flags().MarkHidden("user-id")
	_ = cmd.Flags().MarkHidden("userid")
	cli.AnnotateRuntimeRequiredFlags(cmd, "staff-id")
	return cmd
}

// newContactOrgInviteSwitchCommand 构造 contact org invite-switch 命令。
func newContactOrgInviteSwitchCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "invite-switch",
		Short: "设置加入企业申请开关",
		Long: `设置用户申请加入企业的开关：总开关 --open（是否允许用户申请加入企业），以及三个子开关
--search-invite（搜索团队名称申请）、--apply-code-invite（填写团队号申请）、--link-invite（链接和二维码申请）。
子开关不传表示保持当前值不变。返回更新后的企业邀请信息。需要超级管理员权限，执行前需要确认。

【相关命令】
  - 只查看当前开关状态（不修改）→ contact org invite-info`,
		Example: `  dws contact org invite-switch --open true
  dws contact org invite-switch --open true --search-invite false --link-invite true`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			open, err := contactParseBoolWithAliases(cmd, "open")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{"open": open}
			if v, err := contactOptionalBoolFlag(cmd, "search-invite"); err != nil {
				return err
			} else if v != nil {
				toolArgs["searchInviteSwitch"] = *v
			}
			if v, err := contactOptionalBoolFlag(cmd, "apply-code-invite"); err != nil {
				return err
			} else if v != nil {
				toolArgs["orgApplyCodeInviteSwitch"] = *v
			}
			if v, err := contactOptionalBoolFlag(cmd, "link-invite"); err != nil {
				return err
			} else if v != nil {
				toolArgs["linkInviteSwitch"] = *v
			}
			return callMCPToolContext(CommandContext(cmd), "set_org_invite_switch", toolArgs)
		},
	}
	cmd.Flags().String("open", "", "申请加入企业总开关：true=允许用户申请加入企业 (必填)")
	cmd.Flags().String("search-invite", "", "搜索团队名称申请加入开关：true/false（可选，不传保持不变）")
	cmd.Flags().String("apply-code-invite", "", "填写团队号申请加入开关：true/false（可选，不传保持不变）")
	cmd.Flags().String("link-invite", "", "链接和二维码申请加入开关：true/false（可选，不传保持不变）")
	cli.AnnotateRuntimeRequiredFlags(cmd, "open")
	return cmd
}

// newContactOrgInviteAuditCommand 构造 contact org invite-audit 命令（企业级免审核）。
func newContactOrgInviteAuditCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "invite-audit",
		Short: "设置加入企业申请免审核（企业级）",
		Long: `设置【企业级】申请加入企业的审核策略：--no-audit 开启免审核（auditType=0，申请自动通过、无需管理员审核），
--no-audit=false 恢复需管理员审核（auditType=1）。执行前需要确认。

【相关命令】
  - 只设置某个部门的免审核 → contact dept invite-audit --dept <deptId> --no-audit
  - 查看当前审核类型      → contact org invite-info`,
		Example: `  dws contact org invite-audit --no-audit            # 开启免审核（申请自动通过）
  dws contact org invite-audit --no-audit=false      # 恢复需管理员审核`,
		Args: contactNoAuditArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auditType, err := contactRequireNoAuditFlag(cmd)
			if err != nil {
				return err
			}
			return callMCPToolContext(CommandContext(cmd), "set_org_apply_audit", map[string]any{"auditType": auditType})
		},
	}
	cmd.Flags().Bool("no-audit", false, "裸传 --no-audit 即开启免审核（auditType=0，申请自动通过），--no-audit=false 恢复需管理员审核（auditType=1）(必填)")
	cli.AnnotateRuntimeRequiredFlags(cmd, "no-audit")
	return cmd
}

// newContactDeptInviteAuditCommand 构造 contact dept invite-audit 命令（部门级免审核）。
func newContactDeptInviteAuditCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "invite-audit",
		Short: "设置加入部门申请免审核（部门级）",
		Long: `设置指定部门的申请加入免审核策略：--no-audit 开启免审核（auditType=0，非组织内成员申请加入该部门时自动通过），
--no-audit=false 恢复需管理员审核（auditType=1）。执行前需要确认。

免审核开启时可传 --emp-apply-join-dept 控制【组织内成员】能否直接申请加入该部门
（true=允许，false=不允许；仅免审核开启时生效，不传默认 false）。

【相关命令】
  - 企业级免审核 → contact org invite-audit --no-audit`,
		Example: `  dws contact dept invite-audit --dept 12345 --no-audit
  dws contact dept invite-audit --dept 12345 --no-audit --emp-apply-join-dept true`,
		Args: contactNoAuditArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			deptID, err := contactParseInt64WithAliases(cmd, "dept", "dept-id", "deptId", "id")
			if err != nil {
				return err
			}
			auditType, err := contactRequireNoAuditFlag(cmd)
			if err != nil {
				return err
			}
			toolArgs := map[string]any{"deptId": deptID, "auditType": auditType}
			if v, err := contactOptionalBoolFlag(cmd, "emp-apply-join-dept"); err != nil {
				return err
			} else if v != nil {
				toolArgs["empApplyJoinDept"] = *v
			}
			return callMCPToolContext(CommandContext(cmd), "set_dept_apply_audit", toolArgs)
		},
	}
	cmd.Flags().String("dept", "", "部门 ID (必填)；根部门传 1")
	cmd.Flags().String("dept-id", "", "--dept 的别名")
	_ = cmd.Flags().MarkHidden("dept-id")
	cmd.Flags().Bool("no-audit", false, "裸传 --no-audit 即开启免审核（auditType=0，申请自动通过），--no-audit=false 恢复需管理员审核（auditType=1）(必填)")
	cmd.Flags().String("emp-apply-join-dept", "", "免审核开启时是否允许组织内成员申请加入该部门：true/false（可选，默认 false）")
	cli.AnnotateRuntimeRequiredFlags(cmd, "dept", "no-audit")
	return cmd
}

// contactOrgPaginationMeta 把 contact 企业邀请/申请列表响应中的分页字段
// 投影到统一 meta.pagination。源字段位于 body["result"] 下的 hasMore 与
// nextCursor（数值类型）；空响应或没有分页字段时返回 nil。
// hasMore=false 时 nextCursor 是终端游标，不暴露为 next_token。
func contactOrgPaginationMeta(result map[string]any) (*output.Meta, error) {
	if result == nil {
		return nil, nil
	}
	rawHasMore, hasFlag := result["hasMore"]
	hasMore, hasMoreBool := rawHasMore.(bool)
	if hasFlag && !hasMoreBool {
		return nil, fmt.Errorf("pagination hasMore must be a JSON boolean")
	}
	if hasFlag && !hasMore {
		// 已耗尽：钉钉可能仍回显一个 terminal cursor，但布尔是权威信号，
		// 不能把不可续页的游标暴露为 next_token。
		pg, _ := output.NewPagination(true, "")
		return &output.Meta{Pagination: pg}, nil
	}

	rawCursor, hasCursor := result["nextCursor"]
	cursor := ""
	if hasCursor {
		switch v := rawCursor.(type) {
		case string:
			cursor = strings.TrimSpace(v)
		case json.Number:
			n, err := strconv.ParseInt(v.String(), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("pagination nextCursor must be an integer, got %q", v.String())
			}
			cursor = strconv.FormatInt(n, 10)
		default:
			return nil, fmt.Errorf("pagination nextCursor must be a JSON string or integer, got %T", rawCursor)
		}
	}
	if !hasFlag && !hasCursor {
		return nil, nil
	}
	if hasMore && cursor == "" {
		return nil, fmt.Errorf("pagination hasMore=true is missing nextCursor")
	}
	// 此时 cursor 非空且 hasMore=true，NewPagination 不会失败。
	pg, _ := output.NewPagination(false, cursor)
	return &output.Meta{Pagination: pg}, nil
}

// contactOrgDataWithoutPagination 从 result 对象中剥离源分页控制字段，
// 保证业务 data 不再泄漏 hasMore/nextCursor。
func contactOrgDataWithoutPagination(result map[string]any) map[string]any {
	if result == nil {
		return nil
	}
	data := make(map[string]any, len(result))
	for key, value := range result {
		if key == "hasMore" || key == "nextCursor" {
			continue
		}
		data[key] = value
	}
	return data
}

// contactOrgListResult 调用 MCP 列表工具并投影分页元数据到统一输出。
// 非 dry-run 路径复用 callMCPToolReturnTextOnServer 完成错误分类，再在此做
// 统一分页投影；dry-run 路径仅预览真实工具名与参数，不实际调用 Server。
func contactOrgListResult(ctx context.Context, toolName string, args map[string]any) (output.CommandResult, error) {
	if Caller(ctx).DryRun() {
		return output.Success(map[string]any{
			"dry_run":   true,
			"executed":  false,
			"tool":      toolName,
			"arguments": args,
		}, output.WithDryRun()), nil
	}

	serverID := resolveProductID(ctx)
	text, err := callMCPToolReturnTextOnServer(ctx, serverID, toolName, args)
	if err != nil {
		return nil, err
	}

	var body map[string]any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil || body == nil {
		return nil, &CLIError{Code: CodeMCPToolError, Message: "服务端返回非 JSON 文本或 null"}
	}

	var resultData map[string]any
	if rawResult, hasResult := body["result"]; hasResult {
		m, ok := rawResult.(map[string]any)
		if !ok {
			return nil, &CLIError{
				Code:       CodeMCPToolError,
				Message:    fmt.Sprintf("服务端返回的 result 必须是对象，实际为 %T", rawResult),
				Suggestion: "请检查 MCP 工具出参配置或联系服务提供方修正响应结构。",
			}
		}
		resultData = m
	}
	meta, err := contactOrgPaginationMeta(resultData)
	if err != nil {
		return output.Failure(&output.ErrorInfo{
			Type: "api", Subtype: "pagination_inconsistent", Message: err.Error(),
			Hint: "保留原始响应并停止翻页；不要把当前页当作完整结果。",
		}), nil
	}
	body["result"] = contactOrgDataWithoutPagination(resultData)
	opts := []output.ResultOption{}
	if meta != nil {
		opts = append(opts, output.WithMeta(meta))
	}
	return output.Success(body, opts...), nil
}

// newContactOrgInviteListCommand 构造 contact org invite-list 命令。
func newContactOrgInviteListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "invite-list",
		Short: "查询企业邀请记录列表",
		Long: `分页查询企业已发出的成员邀请记录（管理员邀请加入企业的记录），按创建时间倒序。
--status 筛选：1=未处理（默认），2=已同意，3=已忽略或失效。
主管理员/创建者/超级管理员可查看所有邀请记录，子管理员仅能查看自己邀请的成员。`,
		Example: `  dws contact org invite-list
  dws contact org invite-list --status 2 --size 50
  dws contact org invite-list --cursor 20   # 翻页：cursor 传上一页返回的 nextCursor`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			status, err := contactParseStatusWithAliases(cmd, "status", "1（未处理）/ 2（已同意）/ 3（已忽略）", 1, 2, 3)
			if err != nil {
				return err
			}
			size, err := contactParsePageSizeWithAliases(cmd, "size", 100)
			if err != nil {
				return err
			}
			toolArgs := map[string]any{"status": status, "size": size}
			if cursor, ok, err := contactParseOptionalInt64WithAliases(cmd, "cursor"); err != nil {
				return err
			} else if ok {
				toolArgs["cursor"] = cursor
			}
			result, err := contactOrgListResult(CommandContext(cmd), "list_team_invite", toolArgs)
			if err != nil {
				return err
			}
			if err := output.StoreResult(CommandContext(cmd), result); err != nil {
				_, emitErr := output.EmitResult(cmd, result)
				return emitErr
			}
			return nil
		},
	}
	cmd.Flags().String("status", "1", "邀请状态：1=未处理，2=已同意，3=已忽略或失效（默认 1）")
	cmd.Flags().String("size", "20", "每页条数，1-100（默认 20）")
	cmd.Flags().String("cursor", "", "分页游标；首页不传，翻页时传上一页返回的 nextCursor（可选）")
	return cmd
}

// newContactOrgApplyListCommand 构造 contact org apply-list 命令。
func newContactOrgApplyListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apply-list",
		Short: "查询加入企业申请列表",
		Long: `分页查询用户主动申请加入企业的记录，供管理员审批处理。
--status 筛选：0=全部，1=未处理（默认），2=已通过，3=已拒绝，4=已屏蔽。
返回申请 ID（id）、申请人姓名（content）、申请说明、状态、申请时间、申请加入的部门、邀请人/操作人信息；
hasMore=true 时用 nextCursor 翻页。

注意：查询后未读申请会被标记为已读。
后续审批：contact org apply-approve / apply-reject / apply-block / apply-remove（均传本命令返回的 id）。`,
		Example: `  dws contact org apply-list
  dws contact org apply-list --status 0 --size 50
  dws contact org apply-list --cursor 20   # 翻页：cursor 传上一页返回的 nextCursor`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			status, err := contactParseStatusWithAliases(cmd, "status", "0（全部）/ 1（未处理）/ 2（已通过）/ 3（已拒绝）/ 4（已屏蔽）", 0, 1, 2, 3, 4)
			if err != nil {
				return err
			}
			size, err := contactParsePageSizeWithAliases(cmd, "size", 100)
			if err != nil {
				return err
			}
			toolArgs := map[string]any{"status": status, "size": size}
			if cursor, ok, err := contactParseOptionalInt64WithAliases(cmd, "cursor"); err != nil {
				return err
			} else if ok {
				toolArgs["cursor"] = cursor
			}
			result, err := contactOrgListResult(CommandContext(cmd), "query_org_apply_list", toolArgs)
			if err != nil {
				return err
			}
			if err := output.StoreResult(CommandContext(cmd), result); err != nil {
				_, emitErr := output.EmitResult(cmd, result)
				return emitErr
			}
			return nil
		},
	}
	cmd.Flags().String("status", "1", "申请状态：0=全部，1=未处理，2=已通过，3=已拒绝，4=已屏蔽（默认 1）")
	cmd.Flags().String("size", "20", "每页条数，1-100（默认 20）")
	cmd.Flags().String("cursor", "", "分页游标；首页不传，翻页时传上一页返回的 nextCursor（可选）")
	return cmd
}

// contactOrgApplyDecisionSpec 描述 apply-approve / apply-reject / apply-block / apply-remove
// 四个成员申请审批命令的差异，共用 newContactOrgApplyDecisionCommand 构造。
type contactOrgApplyDecisionSpec struct {
	use        string   // 子命令名
	verbLabel  string   // 中文动词（同意/拒绝/屏蔽/删除）
	toolName   string   // MCP 工具名
	risk       string   // Safety 风险级别
	withReason bool     // 是否需要 --reason
	aliases    []string // 子命令别名
}

// newContactOrgApplyDecisionCommand 构造成员申请审批命令（approve/reject/block/remove）。
func newContactOrgApplyDecisionCommand(spec contactOrgApplyDecisionSpec) *cobra.Command {
	long := spec.verbLabel + "指定的「申请加入企业」记录，申请记录 ID 来自 contact org apply-list 返回的 id 字段。执行前需要确认。"
	if spec.withReason {
		long += "\n--reason 为" + spec.verbLabel + "原因，会记录在申请处理记录中 (必填)。"
	}
	example := fmt.Sprintf("  dws contact org %s --id 12345", spec.use)
	if spec.withReason {
		example += ` --reason "不符合入职条件"`
	}
	example += "\n\n  # 查询申请 ID: dws contact org apply-list"
	cmd := &cobra.Command{
		Use:     spec.use,
		Aliases: spec.aliases,
		Short:   spec.verbLabel + "加入企业申请",
		Long:    long,
		Example: example,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			applyID, err := contactParseOrgApplyID(cmd, "id", "apply-id", "applyId")
			if err != nil {
				return err
			}
			toolArgs := map[string]any{"id": applyID}
			if spec.withReason {
				if err := validateRequiredFlagWithAliases(cmd, "reason"); err != nil {
					return err
				}
				reason := strings.TrimSpace(flagOrFallback(cmd, "reason"))
				if reason == "" {
					return fmt.Errorf("--reason 不能为空")
				}
				toolArgs["reason"] = reason
			}
			return callMCPToolContext(CommandContext(cmd), spec.toolName, toolArgs)
		},
	}
	cmd.Flags().String("id", "", "申请记录 ID (必填)，来自 contact org apply-list 的 id 字段")
	cmd.Flags().String("apply-id", "", "--id 的别名")
	_ = cmd.Flags().MarkHidden("apply-id")
	required := []string{"id"}
	if spec.withReason {
		cmd.Flags().String("reason", "", spec.verbLabel+"原因 (必填)")
		required = append(required, "reason")
	}
	cli.AnnotateRuntimeRequiredFlags(cmd, required...)
	return cmd
}

func newContactCommand() *cobra.Command {
	// Product-level Agent routing Decl (migrated from selection/contact.json
	// products.contact). Catalog assembly stamps provenance contract_final.
	contract.RegisterProductDecl(contract.ProductDecl{
		ID: "contact",
		HelpReferences: contract.HelpReferences{
			RelatedSkills: []string{"dingtalk-contact"},
			Documentation: []contract.HelpDocumentation{
				contract.SkillDocumentation("通讯录深度指南", "dingtalk-contact", "references/contact.md"),
			},
		},
		Selection: contract.ProductSelectionDecl{
			AgentSummary: "查询通讯录与花名册，并管理企业、部门、员工及企业账号",
			UseWhen: []string{
				"按姓名/手机号/userId/部门条件做通讯录精确查询，或明确执行企业与员工入企管理",
			},
			AvoidWhen: []string{
				"职责/上级等语义找人优先 aisearch person；不要用 contact 发消息；写操作前确认当前企业和目标信息",
			},
		},
	})
	root := newGroupCommand(&cobra.Command{
		Use:   "contact",
		Short: "通讯录 / 用户 / 部门 / 角色 / 人员关系",
		Long: `查询钉钉通讯录：用户搜索、手机号查找、部门搜索、子部门 / 成员列表、人员关系；用户花名册档案信息（学历、家庭、银行卡、合同等）与离职员工信息。

通讯录功能：
  - contact user get-self/search/search-mobile/get-by-dingtalk-id/get: 通讯录用户查询
  - contact user invite/update/update-self/update-ownness: 邀请与更新员工
  - contact dept search/get-info/list-children/list-members/create/update: 部门查询与管理
  - contact label create/list/get/list-members: 角色创建与查询
  - contact relation list-my-followings: 特别关注人查询

企业管理功能：
  - contact org create: 创建企业
  - contact account create/update: 创建与更新企业专属账号

基础人事功能（HR 花名册）：
  - contact user profile fields/get: 员工花名册档案查询（学历、家庭、银行卡等）
  - contact user dismission search: 离职员工列表查询`,
		RunE: groupRunE,
	})

	userCmd := newGroupCommand(&cobra.Command{
		Use:   "user",
		Short: "人员管理",
		Long: `人员管理：通讯录用户查询、修改员工信息、邀请员工加入企业、用户档案（花名册）查询、离职员工查询。

【何时用哪个命令】
  - 查询用户的部门、主管、管理员权限         → contact user get
  - 已知钉钉号（dingtalkId）获取 userId       → contact user get-by-dingtalk-id
  - 已知开放钉钉号ID（openDingTalkId）获取 userId → contact user get-by-open-dingtalk-id
  - 修改员工信息（姓名 / 部门 / 直属主管）   → contact user update
  - 更新当前用户自己的 profile（昵称 / 头像） → contact user update-self
  - 更新用户个人状态（如「居家办公中」）     → contact user update-ownness
  - 邀请员工加入企业                         → contact user invite
  - 查询用户的学历、家庭、银行卡、合同等档案 → contact user profile get
  - 查询离职员工列表                         → contact user dismission search`,
		RunE: groupRunE,
	})

	contactUserGetSelfCmd := &cobra.Command{
		Use:     "get-self",
		Aliases: []string{"self", "me", "whoami", "current"},
		Short:   "获取当前用户信息（我是谁 / 本人）",
		Long:    "获取当前登录用户的 userId 与基本信息。\n\n触发词：我是谁 / 我的信息 / 我的 userId / 当前用户 / 本人 / self / me / whoami / current。\n别名：self / me / whoami / current 均等价于 get-self。\n无需参数；禁止用 `dws contact user get --ids me/self` 代替（会返回空数据的假成功）。",
		Example: `  dws contact user get-self
  dws contact user self       # 别名（等价）
  dws contact user me         # 别名（等价）`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return callMCPToolContext(CommandContext(cmd), "get_current_user_profile", nil)
		},
	}
	DeclareLeafMetadata(contactUserGetSelfCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_current_user_profile",
				CanonicalPath:  "contact.get_current_user_profile",
				CLIPath:        "contact user get-self",
				PrimaryCLIPath: "contact user get-self",
			},
			Description: "获取当前登录用户资料与 userId",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "get_current_user_profile"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取当前登录用户资料与 userId",
				UseWhen:      []string{"用户问我是谁/我的 userId/当前账号信息"},
				AvoidWhen:    []string{"查他人详情用 contact user get 或先搜索"},
				Examples:     []string{"dws contact user get-self --format json"},
			},
		},
	})

	relationCmd := newGroupCommand(&cobra.Command{Use: "relation",
		Short: "人员关系查询",
		Long:  `查询钉钉人员关系：特别关注人。`,
		RunE:  groupRunE})

	contactRelationListMyFollowingsCmd := &cobra.Command{
		Use:     "list-my-followings",
		Short:   "获取当前用户的特别关注列表",
		Example: `  dws contact relation list-my-followings`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return callMCPToolContext(CommandContext(cmd), "list_my_followings", nil)
		},
	}
	DeclareLeafMetadata(contactRelationListMyFollowingsCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "list_my_followings",
				CanonicalPath:  "contact.list_my_followings",
				CLIPath:        "contact relation list-my-followings",
				PrimaryCLIPath: "contact relation list-my-followings",
			},
			Description: "获取当前用户的特别关注列表",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "list_my_followings"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取当前用户的特别关注列表",
				UseWhen:      []string{"需要查看当前用户特别关注或星标联系人时"},
				AvoidWhen:    []string{"需要搜索企业通讯录或查询任意员工详情时不要使用；这里只返回当前用户的特别关注列表。"},
				Examples:     []string{"dws contact relation list-my-followings --format json"},
			},
		},
	})

	contactUserSearchCmd := &cobra.Command{
		Use:     "search",
		Short:   "按关键词搜索用户",
		Example: `  dws contact user search --query "张三"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// 兼容 --query / --keyword / --name 三种写法（--name 为隐藏别名，对齐 dept search）。
			if err := validateRequiredFlagWithAliases(cmd, "query", "keyword", "name"); err != nil {
				return err
			}
			kw := flagOrFallback(cmd, "query", "keyword", "name")
			return callMCPToolContext(CommandContext(cmd), "search_contact_by_key_word", map[string]any{
				"keyword": kw,
			})
		},
	}
	DeclareLeafMetadata(contactUserSearchCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "search_contact_by_key_word",
				CanonicalPath:  "contact.search_contact_by_key_word",
				CLIPath:        "contact user search",
				PrimaryCLIPath: "contact user search",
			},
			Description: "按关键词搜索好友和同事，提取 userId/openDingTalkId",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "search_contact_by_key_word"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按关键词搜索好友和同事，提取 userId/openDingTalkId",
				UseWhen:      []string{"按姓名等关键词在通讯录里精确搜人，并需要 userId 或 openDingTalkId"},
				AvoidWhen: []string{
					"职责/上级/技能等语义找人优先 aisearch person",
					"已有 userId 查详情用 contact user get",
					"查自己用 contact user get-self",
				},
				Examples: []string{"dws contact user search --query \"张三\" --format json"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "query", Property: "keyword"},
			},
		},
	})

	contactUserSearchMobileCmd := &cobra.Command{
		Use:     "search-mobile",
		Short:   "按手机号搜索用户",
		Example: `  dws contact user search-mobile --mobile 13800138000`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "mobile"); err != nil {
				return err
			}
			return callMCPToolContext(CommandContext(cmd), "search_user_by_mobile", map[string]any{
				"mobile": mustGetFlag(cmd, "mobile"),
			})
		},
	}
	DeclareLeafMetadata(contactUserSearchMobileCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "search_user_by_mobile",
				CanonicalPath:  "contact.search_user_by_mobile",
				CLIPath:        "contact user search-mobile",
				PrimaryCLIPath: "contact user search-mobile",
			},
			Description: "按手机号搜索用户",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "search_user_by_mobile"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按手机号搜索用户",
				UseWhen:      []string{"已知手机号，需要精确搜索用户时"},
				AvoidWhen:    []string{"已有用户 ID 或需要批量用户详情时改用批量详情命令；该命令仅按手机号定位用户。"},
				Examples:     []string{"dws contact user search-mobile --mobile 13800138000 --format json"},
			},
		},
	})

	contactUserGetByDingtalkIdCmd := &cobra.Command{
		Use:     "get-by-dingtalk-id",
		Aliases: []string{"search-dingtalk"},
		Short:   "按钉钉号获取用户ID",
		Long: `根据钉钉号（dingtalkId）查询组织内员工，返回其 userId。

钉钉号是员工在钉钉内的唯一短标识（如 zhangsan），与手机号、userId 不同。`,
		Example: `  dws contact user get-by-dingtalk-id --id zhangsan
  dws contact user search-dingtalk --id zhangsan  # 别名`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "id", "dingtalk-id", "dingtalkId"); err != nil {
				return err
			}
			dingtalkId := strings.TrimSpace(flagOrFallback(cmd, "id", "dingtalk-id", "dingtalkId"))
			if dingtalkId == "" {
				return apperrors.NewValidation(fmt.Sprintf("--%s 不能为空", contactFirstSetFlagName(cmd, "id", "dingtalk-id", "dingtalkId")))
			}
			return callMCPToolContext(CommandContext(cmd), "get_user_id_by_dingtalk_id", map[string]any{
				"dingtalk_id": dingtalkId,
			})
		},
	}
	DeclareLeafMetadata(contactUserGetByDingtalkIdCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_user_id_by_dingtalk_id",
				CanonicalPath:  "contact.get_user_id_by_dingtalk_id",
				CLIPath:        "contact user get-by-dingtalk-id",
				PrimaryCLIPath: "contact user get-by-dingtalk-id",
			},
			Description: "根据钉钉号获取用户 userId",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "get_user_id_by_dingtalk_id"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "根据钉钉号获取用户 userId",
				UseWhen:      []string{"已知员工钉钉号（dingtalkId），需要获取其 userId 时"},
				AvoidWhen: []string{
					"按姓名/手机号找人请用 contact user search / search-mobile",
					"已有 userId 需要详情请用 contact user get",
				},
				Examples: []string{"dws contact user get-by-dingtalk-id --id zhangsan --format json"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "dingtalk_id", Required: boolPtr(true)},
				{Name: "dingtalk-id", Property: "dingtalk_id", Required: boolPtr(false)},
				{Name: "dingtalkId", Property: "dingtalk_id", Required: boolPtr(false)},
			},
		},
	})

	contactUserGetByOpenDingtalkIdCmd := &cobra.Command{
		Use:     "get-by-open-dingtalk-id",
		Aliases: []string{"get-user-by-open-dingtalk-id"},
		Short:   "按开放钉钉号ID获取用户ID",
		Long: `根据开放钉钉号ID（openDingTalkId）查询当前组织内员工，返回其 userId。

openDingTalkId 是开放平台场景下、用于标识两个 uid 关系的开放钉钉号ID，
通常出现在好友事件（如 user_contact_friend_request_received、
user_contact_friend_added）等业务消息体中。

注意：openDingTalkId 与钉钉号（dingtalkId，如 zhangsan）不是同一概念。
已知普通钉钉号时请使用 contact user get-by-dingtalk-id。`,
		Example: `  dws contact user get-by-open-dingtalk-id --id open-dt-xxx
  dws contact user get-user-by-open-dingtalk-id --id open-dt-xxx  # 别名`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "id", "open-dingtalk-id", "openDingtalkId"); err != nil {
				return err
			}
			openDingtalkId := strings.TrimSpace(flagOrFallback(cmd, "id", "open-dingtalk-id", "openDingtalkId"))
			if openDingtalkId == "" {
				return apperrors.NewValidation(fmt.Sprintf("--%s 不能为空", contactFirstSetFlagName(cmd, "id", "open-dingtalk-id", "openDingtalkId")))
			}
			return callMCPToolContext(CommandContext(cmd), "get_user_id_by_open_dingtalk_id", map[string]any{
				"open_dingtalk_id": openDingtalkId,
			})
		},
	}
	DeclareLeafMetadata(contactUserGetByOpenDingtalkIdCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_user_id_by_open_dingtalk_id",
				CanonicalPath:  "contact.get_user_id_by_open_dingtalk_id",
				CLIPath:        "contact user get-by-open-dingtalk-id",
				PrimaryCLIPath: "contact user get-by-open-dingtalk-id",
			},
			Description: "根据开放钉钉号ID获取用户 userId",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "get_user_id_by_open_dingtalk_id"},
			},
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"openDingTalkId 反查 userId 结果","properties":{"user_id":{"type":"string","description":"员工 userId"},"success":{"type":"boolean","description":"是否查询成功"},"errorCode":{"type":"number","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "根据开放钉钉号ID获取用户 userId",
				UseWhen:      []string{"已知员工开放钉钉号ID（openDingTalkId，常见于好友事件消息体），需要获取其 userId 时"},
				AvoidWhen: []string{
					"已知普通钉钉号（dingtalkId）请用 contact user get-by-dingtalk-id",
					"按姓名/手机号找人请用 contact user search / search-mobile",
					"已有 userId 需要详情请用 contact user get",
				},
				Examples: []string{"dws contact user get-by-open-dingtalk-id --id open-dt-xxx --format json"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "open_dingtalk_id", Required: boolPtr(true)},
				{Name: "open-dingtalk-id", Property: "open_dingtalk_id", Required: boolPtr(false)},
				{Name: "openDingtalkId", Property: "open_dingtalk_id", Required: boolPtr(false)},
			},
		},
	})

	contactUserGetOpenDingtalkIdCmd := &cobra.Command{
		Use:     "get-open-dingtalk-id",
		Aliases: []string{"get-open-id"},
		Short:   "按手机号或钉钉号获取 openDingTalkId",
		Long: `根据手机号或钉钉号（dingtalkId）查询组织内用户，返回匹配用户的 openDingTalkId（开放钉钉号ID，与查询操作人成对）和昵称列表。

输入自动识别：11 位纯数字按手机号匹配，其他按钉钉号匹配。
该能力仅对灰度名单内的企业开放，未开通企业的调用会被明确拒绝（ability_not_full_open），
且受频次限制（单用户每日上限、企业每日上限）。`,
		Example: `  dws contact user get-open-dingtalk-id --keyword 13800138000
  dws contact user get-open-id --keyword zhangsan  # 别名`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "keyword"); err != nil {
				return err
			}
			keyword := strings.TrimSpace(mustGetFlag(cmd, "keyword"))
			if keyword == "" {
				return apperrors.NewValidation("--keyword 不能为空")
			}
			toolArgs := map[string]any{"keyword": keyword}
			if Caller(CommandContext(cmd)).DryRun() {
				return output.StoreResult(CommandContext(cmd), output.Success(map[string]any{
					"dry_run": true, "executed": false,
					"tool": "get_open_dingtalk_id", "arguments": toolArgs,
				}, output.WithDryRun()))
			}
			text, err := callMCPToolReturnText(CommandContext(cmd), "get_open_dingtalk_id", toolArgs)
			if err != nil {
				return err
			}
			var body map[string]any
			if err := unmarshalJSONUseNumber(text, &body); err != nil || body == nil {
				return &CLIError{Code: CodeMCPToolError, Message: "服务端返回非 JSON 对象或 null"}
			}
			return output.StoreResult(CommandContext(cmd), output.Success(body))
		},
	}
	DeclareLeafMetadata(contactUserGetOpenDingtalkIdCmd, LeafSpec{
		OutputRollout: output.RolloutUnifiedActive,
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_open_dingtalk_id",
				CanonicalPath:  "contact.get_open_dingtalk_id",
				CLIPath:        "contact user get-open-dingtalk-id",
				PrimaryCLIPath: "contact user get-open-dingtalk-id",
				Aliases:        []string{"contact user get-open-id"},
			},
			Description: "按手机号或钉钉号获取用户 openDingTalkId",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "get_open_dingtalk_id"},
			},
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"查询业务结果或未执行的请求预览","oneOf":[{"type":"object","description":"按手机号/钉钉号查询 openDingTalkId 结果","properties":{"result":{"type":"object","description":"查询结果，包含匹配的用户列表","properties":{"userList":{"type":"array","description":"匹配的用户列表","items":{"type":"object","properties":{"openDingTalkId":{"type":"string","description":"开放钉钉号ID（与查询操作人成对）"},"nick":{"type":"string","description":"用户昵称"},"exclusive":{"type":"boolean","description":"是否专属（企业）账号"},"exclusiveOrgName":{"type":"string","description":"专属账号所属企业名，非专属账号不返回该字段"},"isFriend":{"type":"boolean","description":"与操作人是否为好友"}}}}}},"success":{"type":"boolean","description":"是否查询成功"},"errorCode":{"type":"string","description":"错误码，如 ability_not_full_open（企业未开通灰度）、CONCURRENT_ERROR（超出频控）"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true,"not":{"required":["dry_run"]}},{"type":"object","description":"仅预览查询请求，不返回用户查询结果","properties":{"dry_run":{"type":"boolean","const":true,"description":"仅预览，未执行远程查询"},"executed":{"type":"boolean","const":false,"description":"远程请求未执行"},"tool":{"type":"string","const":"get_open_dingtalk_id","description":"待调用的查询工具"},"arguments":{"type":"object","description":"待提交的查询参数","properties":{"keyword":{"type":"string","minLength":1,"description":"手机号或钉钉号"}},"required":["keyword"],"additionalProperties":false}},"required":["dry_run","executed","tool","arguments"],"additionalProperties":false}]}`),
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按手机号或钉钉号获取用户 openDingTalkId",
				UseWhen:      []string{"已知手机号或钉钉号（dingtalkId），需要获取其 openDingTalkId（加好友、好友事件等开放平台场景的身份键）时；输入自动识别：11 位数字按手机号，其他按钉钉号"},
				AvoidWhen: []string{
					"按姓名找人请用 contact user search",
					"已有 openDingTalkId 需要反查 userId 请用 contact user get-by-open-dingtalk-id",
					"已有 userId 需要详情请用 contact user get",
				},
				Examples: []string{"dws contact user get-open-dingtalk-id --keyword 13800138000 --format json"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "keyword", Property: "keyword", Required: boolPtr(true)},
			},
		},
	})

	contactUserGetCmd := &cobra.Command{
		Use:   "get",
		Short: "批量获取用户详情（组织管理信息）",
		Long: `批量获取用户详情，返回用户的组织管理信息（来自通讯录领域）。

返回字段：
  - isAdmin: 是否为管理员
  - orgEmployeeModel.orgUserId / orgUserName: 用户 ID / 姓名
  - orgEmployeeModel.orgName / orgId: 所属组织名称 / ID
  - orgEmployeeModel.orgMasterUserId / orgMasterDisplayName: 直属主管
  - orgEmployeeModel.depts: 所属部门列表（含 deptId、deptName）
  - orgEmployeeModel.labels: 角色列表

【适用场景】
  - 想知道某个用户在哪个部门、上级是谁、是不是管理员

【不适用场景】
  - 查询学历、家庭、银行卡、合同、紧急联系人等档案信息 → 请用 contact user profile get`,
		Example: `  dws contact user get --ids userId1,userId2  # 查询 userId: dws contact user search --query "姓名"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlagWithAliases(cmd, contactUserIDFlagKeys[0], contactUserIDFlagKeys[1:]...); err != nil {
				return err
			}
			raw := flagOrFallback(cmd, contactUserIDFlagKeys[0], contactUserIDFlagKeys[1:]...)
			// 拦截“假 userId”：me/self/current/whoami/i/me 代替真实 userId 会得到空数据的假成功。
			for _, part := range parseCSVValues(raw) {
				switch strings.ToLower(strings.TrimSpace(part)) {
				case "me", "self", "current", "whoami", "i":
					return fmt.Errorf("--ids 需要真实的 userId，不接受 %q 这类占位符\n  hint: 获取当前用户用: dws contact user get-self", part)
				}
			}
			return callMCPToolContext(CommandContext(cmd), "get_user_info_by_user_ids", map[string]any{
				"user_id_list": parseCSVValues(raw),
			})
		},
	}
	DeclareLeafMetadata(contactUserGetCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_user_info_by_user_ids",
				CanonicalPath:  "contact.get_user_info_by_user_ids",
				CLIPath:        "contact user get",
				PrimaryCLIPath: "contact user get",
			},
			Description: "按 userId 批量获取员工详情（部门/主管等，受可见性限制）",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "get_user_info_by_user_ids"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按 userId 批量获取员工详情（部门/主管等，受可见性限制）",
				UseWhen:      []string{"已有一个或多个 userId，需要部门、主管等详情"},
				AvoidWhen: []string{
					"还没有 userId 时先 search / aisearch person",
					"查自己不要传 me/self，用 contact user get-self",
				},
				Examples: []string{"dws contact user get --ids userId1,userId2"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "ids", Property: "user_id_list"},
			},
		},
	})

	// ── label 角色 ──────────────────────────────────────────────────

	contactLabelCmd := newGroupCommand(&cobra.Command{
		Use:     "label",
		Aliases: []string{"role"},
		Short:   "角色查询与管理",
		Long: `角色查询与管理：创建/修改/删除角色、管理角色成员与成员在角色下的管理范围、查询角色列表与成员。

【何时用哪个命令】
  - 创建角色/角色组             → contact label create
  - 修改角色名称                 → contact label update
  - 删除角色/角色组             → contact label delete
  - 为成员批量添加角色           → contact label add-members
  - 从成员批量移除角色           → contact label remove-members
  - 修改成员在角色下的管理范围   → contact label update-member-scope
  - 获取企业所有角色列表         → contact label list
  - 根据角色名称查询角色ID       → contact label get
  - 根据角色ID查询角色下的成员   → contact label list-members

【典型场景：查询某类角色的人员（如主管、管理员、财务等）】
  1. contact label list          → 获取企业全部角色列表
  2. 从返回结果中匹配目标角色名称及 labelId
  3. contact label list-members --id <labelId>  → 获取该角色下的成员`,
		RunE: groupRunE,
	})

	runContactLabelList := func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return fmt.Errorf("contact label list 不接受位置参数: %s", strings.Join(args, " "))
		}
		return callMCPToolContext(CommandContext(cmd), "get_org_labels", map[string]any{})
	}
	runContactLabelGet := func(cmd *cobra.Command, args []string) error {
		if err := validateRequiredFlagWithAliases(cmd, "names", "name", "query", "keyword"); err != nil {
			return err
		}
		raw := flagOrFallback(cmd, "names", "name", "query", "keyword")
		return callMCPToolContext(CommandContext(cmd), "search_label_by_name", map[string]any{
			"labelNames": parseCSVValues(raw),
		})
	}
	runContactLabelMembers := func(cmd *cobra.Command, args []string) error {
		if err := validateRequiredFlagWithAliases(cmd, "id", "label-id", "role-id"); err != nil {
			return err
		}
		return callMCPToolContext(CommandContext(cmd), "get_label_members_by_labelId", map[string]any{
			"labelId": flagOrFallback(cmd, "id", "label-id", "role-id"),
		})
	}

	contactLabelGetCmd := &cobra.Command{
		Use:   "get",
		Short: "根据角色名称查询角色",
		Long: `根据角色名称精确匹配查询角色信息（角色ID、名称等）。支持同时查询多个角色名称，逗号分隔。无需分页。

注意：精确匹配可能无结果（如用户输入"管理员"但企业只有"主管理员"和"子管理员"），
此时应降级使用 label list 获取全部角色列表，从中模糊匹配包含关键词的角色。`,
		Example: `  dws contact label get --names "管理员"
  dws contact label get --names "管理员,财务"`,
		RunE: runContactLabelGet,
	}

	contactLabelListMembersCmd := &cobra.Command{
		Use:     "list-members",
		Short:   "查询角色下的成员",
		Long:    `根据角色ID查询该角色下的成员列表。`,
		Example: `  dws contact label list-members --id 12345  # 查询 labelId: dws contact label get --names "角色名"`,
		RunE:    runContactLabelMembers,
	}

	contactLabelGetCmd.Flags().String("names", "", "角色名称，逗号分隔 (必填)")
	contactLabelGetCmd.Flags().String("name", "", "--names 的别名")
	contactLabelGetCmd.Flags().String("query", "", "--names 的别名")
	contactLabelGetCmd.Flags().String("keyword", "", "--names 的别名")
	_ = contactLabelGetCmd.Flags().MarkHidden("name")
	_ = contactLabelGetCmd.Flags().MarkHidden("query")
	_ = contactLabelGetCmd.Flags().MarkHidden("keyword")

	contactLabelListMembersCmd.Flags().String("id", "", "角色 ID (必填)")
	contactLabelListMembersCmd.Flags().String("label-id", "", "--id 的别名")
	contactLabelListMembersCmd.Flags().String("role-id", "", "--id 的别名")
	_ = contactLabelListMembersCmd.Flags().MarkHidden("label-id")
	_ = contactLabelListMembersCmd.Flags().MarkHidden("role-id")

	contactLabelListAllCmd := &cobra.Command{
		Use:   "list",
		Short: "获取企业所有角色列表",
		Long: `获取当前企业的所有角色（标签）列表，返回角色ID、角色名称等信息。无需参数。

用于不知道准确角色名称时，先列出全部角色，再根据需要选择目标角色查询成员。

【典型场景】
  - 用户说"企业所有主管/查所有管理员/财务人员有哪些"
    → 先 label list 浏览全部角色，匹配目标角色后 label list-members 获取成员`,
		Example: `  dws contact label list`,
		RunE:    runContactLabelList,
	}

	contactLabelCreateCmd := newContactLabelCreateCommand()
	DeclareLeafMetadata(contactLabelCreateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "add_label",
				CanonicalPath:  "contact.add_label",
				CLIPath:        "contact label create",
				PrimaryCLIPath: "contact label create",
			},
			Description: "创建通讯录角色（标签）或角色组：--type role 在指定角色组下创建角色，--type group 创建根层级角色组",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"标签创建结果","properties":{"result":{"type":"object","description":"调用结果","properties":{"id":{"type":"integer","description":"新建角色或角色组的标签 ID"}},"required":["id"]},"success":{"type":"boolean","description":"是否创建成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "The executable CLI composes the add_label MCP tool call manually: label creation requires type-dependent parentId semantics (role requires a real group id, group passes -1) that the flag mapping layer owns.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "创建通讯录角色（标签）或角色组",
				UseWhen:      []string{"用户明确要求新建角色（--type role，需角色组 ID）或新建角色组（--type group，挂在根层级）"},
				AvoidWhen:    []string{"修改已有角色名称应使用 contact label update；仅查找角色应使用 contact label get 或 contact label list"},
				Examples: []string{
					"dws contact label create --name \"管理员\" --type role --parent-id 12345",
					"dws contact label create --name \"管理层\" --type group",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "labelModel.name", Required: boolPtr(true)},
				{Name: "type", Required: boolPtr(true), Enum: []string{"role", "group"}, Description: "创建类型：role 角色（--parent-id 必填），group 角色组（固定根层级 parentId=-1）"},
				{Name: "parent-id", Property: "parentId", Required: boolPtr(false), InterfaceType: "integer", RequiredWhen: "type=role", Description: "所属角色组 ID（正整数）；--type group 时禁止传"},
			},
		},
	})
	contactLabelUpdateCmd := newContactLabelUpdateCommand()
	DeclareLeafMetadata(contactLabelUpdateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "update_label",
				CanonicalPath:  "contact.update_label",
				CLIPath:        "contact label update",
				PrimaryCLIPath: "contact label update",
			},
			Description: "修改通讯录中指定角色（标签）的名称，其他属性保持原值",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"角色名称更新结果","properties":{"result":{"type":"object","description":"调用结果","properties":{"id":{"type":"integer","description":"角色 ID"},"name":{"type":"string","description":"角色新名称"}},"required":["id","name"]},"success":{"type":"boolean","description":"是否更新成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "The executable CLI composes the update_label MCP tool call manually: the label.name field must be wrapped in a label object matching the service signature.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "修改通讯录角色（标签）名称",
				UseWhen:      []string{"用户明确要求修改已有角色的名称时"},
				AvoidWhen:    []string{"创建新角色应使用 contact label create；删除角色应使用 contact label delete"},
				Examples:     []string{`dws contact label update --id 12345 --name "新名称"`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "labelId", Required: boolPtr(true), InterfaceType: "integer", Description: "要修改的角色 ID"},
				{Name: "name", Property: "label.name", Required: boolPtr(true), Description: "角色新名称"},
			},
		},
	})

	contactLabelDeleteCmd := newContactLabelDeleteCommand()
	DeclareLeafMetadata(contactLabelDeleteCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "high",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "delete_label",
				CanonicalPath:  "contact.delete_label",
				CLIPath:        "contact label delete",
				PrimaryCLIPath: "contact label delete",
			},
			Description: "根据 ID 删除通讯录中的角色（标签）或角色组；删除角色组会同时删除组下所有角色",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"角色删除结果","properties":{"result":{"type":"object","description":"调用结果"},"success":{"type":"boolean","description":"是否删除成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "delete_label"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "删除通讯录角色（标签）或角色组",
				UseWhen:      []string{"用户明确要求删除某个角色或角色组时"},
				AvoidWhen:    []string{"修改角色名称应使用 contact label update；删除组成员关系应使用 contact label remove-members"},
				Examples:     []string{`dws contact label delete --id 12345`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "id", Required: boolPtr(true), InterfaceType: "integer", Description: "要删除的角色或角色组 ID"},
			},
		},
	})

	contactLabelAddMembersCmd := newContactLabelAddMembersCommand()
	DeclareLeafMetadata(contactLabelAddMembersCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "add_label_members",
				CanonicalPath:  "contact.add_label_members",
				CLIPath:        "contact label add-members",
				PrimaryCLIPath: "contact label add-members",
			},
			Description: "为指定成员批量添加角色（标签）",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"批量添加角色成员结果","properties":{"result":{"type":"object","description":"调用结果"},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "add_label_members"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "为成员批量添加角色（标签）",
				UseWhen:      []string{"需要把一批成员加入一个或多个角色时"},
				AvoidWhen:    []string{"创建新角色应使用 contact label create；移除成员角色应使用 contact label remove-members"},
				Examples:     []string{`dws contact label add-members --id 12345 --users user1,user2`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "labelIds", Required: boolPtr(true), InterfaceType: "array", Description: "角色 ID 列表，逗号分隔"},
				{Name: "users", Property: "staffIds", Required: boolPtr(true), InterfaceType: "array", Description: "成员 userId 列表，逗号分隔"},
			},
		},
	})

	contactLabelRemoveMembersCmd := newContactLabelRemoveMembersCommand()
	DeclareLeafMetadata(contactLabelRemoveMembersCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "remove_label_members",
				CanonicalPath:  "contact.remove_label_members",
				CLIPath:        "contact label remove-members",
				PrimaryCLIPath: "contact label remove-members",
			},
			Description: "从指定成员身上批量移除角色（标签）",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"批量移除角色成员结果","properties":{"result":{"type":"object","description":"调用结果"},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "remove_label_members"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "从成员身上批量移除角色（标签）",
				UseWhen:      []string{"需要把一批成员从一个或多个角色中移除时"},
				AvoidWhen:    []string{"删除角色本身应使用 contact label delete；添加成员角色应使用 contact label add-members"},
				Examples:     []string{`dws contact label remove-members --id 12345 --users user1,user2`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "labelIds", Required: boolPtr(true), InterfaceType: "array", Description: "角色 ID 列表，逗号分隔"},
				{Name: "users", Property: "staffIds", Required: boolPtr(true), InterfaceType: "array", Description: "成员 userId 列表，逗号分隔"},
			},
		},
	})

	contactLabelUpdateMemberScopeCmd := newContactLabelUpdateMemberScopeCommand()
	DeclareLeafMetadata(contactLabelUpdateMemberScopeCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "update_label_member_scope",
				CanonicalPath:  "contact.update_label_member_scope",
				CLIPath:        "contact label update-member-scope",
				PrimaryCLIPath: "contact label update-member-scope",
			},
			Description: "修改指定成员在某个角色下的管理范围（部门列表）",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"修改角色管理范围结果","properties":{"result":{"type":"object","description":"调用结果"},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "update_label_member_scope"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "修改成员在某个角色下的管理范围",
				UseWhen:      []string{"需要设置某成员在角色下可管理的部门范围时"},
				AvoidWhen:    []string{"添加/移除成员角色应使用 contact label add-members / remove-members"},
				Examples:     []string{`dws contact label update-member-scope --user user1 --id 12345 --depts 1,2,3`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "user", Property: "staffId", Required: boolPtr(true), Description: "成员 staffId / userId"},
				{Name: "id", Property: "labelId", Required: boolPtr(true), InterfaceType: "integer", Description: "角色 ID"},
				{Name: "depts", Property: "deptIds", Required: boolPtr(true), InterfaceType: "array", Description: "可管理部门 ID 列表，逗号分隔"},
			},
		},
	})

	contactLabelCmd.AddCommand(
		contactLabelCreateCmd,
		contactLabelUpdateCmd,
		contactLabelDeleteCmd,
		contactLabelAddMembersCmd,
		contactLabelRemoveMembersCmd,
		contactLabelUpdateMemberScopeCmd,
		contactLabelListAllCmd,
		contactLabelGetCmd,
		contactLabelListMembersCmd,
	)

	contactDeptCmd := newGroupCommand(&cobra.Command{
		Use:   "dept",
		Short: "部门管理",
		Long: `部门管理：部门查询（搜索、详情、子部门、成员列表）、创建/更新部门，以及部门级申请免审核设置。

【何时用哪个命令】
  - 搜索部门                           → contact dept search
  - 查询部门详情                       → contact dept get-info
  - 查询子部门列表                     → contact dept list-children
  - 查询部门成员列表                   → contact dept list-members
  - 创建部门                           → contact dept create
  - 更新部门名称/父部门                → contact dept update
  - 设置部门级申请免审核                → contact dept invite-audit`,
		RunE: groupRunE,
	})

	contactDeptSearchCmd := &cobra.Command{
		Use:     "search",
		Short:   "搜索部门",
		Example: `  dws contact dept search --query "技术部"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlagWithAliases(cmd, "query", "keyword", "name"); err != nil {
				return err
			}
			return callMCPToolContext(CommandContext(cmd), "search_dept_by_keyword", map[string]any{
				"query": flagOrFallback(cmd, "query", "keyword", "name"),
			})
		},
	}
	DeclareLeafMetadata(contactDeptSearchCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "search_dept_by_keyword",
				CanonicalPath:  "contact.search_dept_by_keyword",
				CLIPath:        "contact dept search",
				PrimaryCLIPath: "contact dept search",
			},
			Description: "按关键词搜索部门",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "search_dept_by_keyword"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按关键词搜索部门",
				UseWhen:      []string{"只知道部门名称或关键词，需要定位 deptId 时"},
				AvoidWhen:    []string{"已经有准确部门 ID 并需要详情时改用部门详情命令；该命令用于关键词定位部门。"},
				Examples:     []string{"dws contact dept search --query \"技术部\" --format json"},
			},
		},
	})

	contactDeptListChildrenCmd := &cobra.Command{
		Use:     "list-children",
		Short:   "查看子部门",
		Example: `  dws contact dept list-children --dept 12345`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// list-children 主 flag 为 --dept；接受 --id / --ids / --dept-id / --dept-ids 作为别名。
			deptID, err := contactParseInt64WithAliases(cmd, "dept", "id", "ids", "dept-id", "dept-ids", "deptId", "deptIds")
			if err != nil {
				return err
			}
			return callMCPToolContext(CommandContext(cmd), "get_sub_depts_by_dept_id", map[string]any{
				"deptId": deptID,
			})
		},
	}
	DeclareLeafMetadata(contactDeptListChildrenCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_sub_depts_by_dept_id",
				CanonicalPath:  "contact.get_sub_depts_by_dept_id",
				CLIPath:        "contact dept list-children",
				PrimaryCLIPath: "contact dept list-children",
			},
			Description: "列出指定部门的直属子部门",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "get_sub_depts_by_dept_id"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "列出指定部门的直属子部门",
				UseWhen:      []string{"已知父部门 deptId，需要列出直属子部门时"},
				AvoidWhen:    []string{"需要父部门自身详情或递归组织树时不要使用；该命令只列直属子部门。"},
				Examples:     []string{"dws contact dept list-children --dept 12345 --format json"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "dept", Property: "deptId"},
			},
		},
	})

	contactDeptGetInfoCmd := &cobra.Command{
		Use:     "get-info",
		Short:   "获取部门详情（部门ID、名称、人数）",
		Example: `  dws contact dept get-info --dept 12345  # 查询 deptId: dws contact dept search`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// get-info 主 flag 为 --dept；接受 --id / --ids / --dept-id / --dept-ids 作为别名。
			deptID, err := contactParseInt64WithAliases(cmd, "dept", "id", "ids", "dept-id", "dept-ids", "deptId", "deptIds")
			if err != nil {
				return err
			}
			return callMCPToolContext(CommandContext(cmd), "get_dept_info_by_dept_id", map[string]any{
				"deptId": deptID,
			})
		},
	}
	DeclareLeafMetadata(contactDeptGetInfoCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_dept_info_by_dept_id",
				CanonicalPath:  "contact.get_dept_info_by_dept_id",
				CLIPath:        "contact dept get-info",
				PrimaryCLIPath: "contact dept get-info",
			},
			Description: "获取指定部门详情",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "get_dept_info_by_dept_id"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取指定部门详情",
				UseWhen:      []string{"已知 deptId，需要部门名称、人数等详情时"},
				AvoidWhen:    []string{"只知道部门名称时应先搜索部门；需要列出直属子部门时改用子部门查询。"},
				Examples:     []string{"dws contact dept get-info --dept 12345 --format json"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "dept", Property: "deptId"},
			},
		},
	})

	contactDeptListMembersCmd := &cobra.Command{
		Use:     "list-members",
		Short:   "查看部门成员（仅本部门，不含下级）",
		Long:    "查看指定部门的成员列表。\n\n范围：仅返回传入 deptId 的**本部门**直接成员，**不递归下级部门**。\n跨层级需求：先 'dws contact dept list-children --dept <父deptId>' 枚举子部门，再对子 deptId 分别或合并调用本命令。",
		Example: `  dws contact dept list-members --depts 12345,67890  # 查询 deptId: dws contact dept search 或 dws contact dept list-children`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// list-members 主 flag 为 --depts；接受 --ids / --id / --dept-id / --dept-ids 作为别名。
			if err := validateRequiredFlagWithAliases(cmd, "depts", "ids", "id", "dept-id", "dept-ids", "deptId", "deptIds"); err != nil {
				return err
			}
			raw := flagOrFallback(cmd, "depts", "ids", "id", "dept-id", "dept-ids", "deptId", "deptIds")
			// 拦截逗号分隔列表中的根部门占位符（self/me/root/0），提示应用 --depts 1。
			// 报错里显示用户实际输入的 flag 名，避免出现 "用户传 --id self 却被报 --depts 不合法" 的错位。
			setName := contactFirstSetFlagName(cmd, "depts", "ids", "id", "dept-id", "dept-ids", "deptId", "deptIds")
			for _, t := range parseCSVValues(raw) {
				if _, ok := contactRootDeptLikeTokens[strings.ToLower(strings.TrimSpace(t))]; ok {
					return fmt.Errorf(
						"flag --%s 包含非法占位符 %q；钉钉根部门 deptId=1，请使用 --%s 1", setName, t, setName)
				}
			}
			return callMCPToolContext(CommandContext(cmd), "get_dept_members_by_deptId", map[string]any{
				"deptIds": parseCSVValues(raw),
			})
		},
	}
	DeclareLeafMetadata(contactDeptListMembersCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_dept_members_by_deptId",
				CanonicalPath:  "contact.get_dept_members_by_deptId",
				CLIPath:        "contact dept list-members",
				PrimaryCLIPath: "contact dept list-members",
			},
			Description: "查看部门成员（逗号分隔 deptId）",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "get_dept_members_by_deptId"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查看部门成员（逗号分隔 deptId）",
				UseWhen:      []string{"需要按一个或多个 deptId 查看部门成员名单时"},
				AvoidWhen:    []string{"只需部门详情或人数时使用 contact dept get-info；需要直属子部门时使用 contact dept list-children"},
				Examples:     []string{"dws contact dept list-members --depts 12345,67890 --format json"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "depts", Property: "deptIds"},
			},
		},
	})

	// ── user profile 用户档案（花名册） ────────────────────────────────────
	contactUserProfileCmd := newGroupCommand(&cobra.Command{
		Use:   "profile",
		Short: "用户档案（花名册）",
		Long: `用户档案（花名册）：查询花名册字段列表、查询员工花名册字段信息。

花名册字段包含：试用/转正信息、个人/家庭信息、学历信息、银行卡/合同信息、
紧急联系人和其他企业自定义信息。

【与 contact user get 的区别】
  - contact user get: 组织管理信息（部门、主管、管理员权限）
  - contact user profile get: 个人档案信息（学历、家庭、银行卡等）`,
		RunE: groupRunE,
	})

	contactUserProfileFieldsCmd := &cobra.Command{
		Use:   "fields",
		Short: "查询花名册有权限的字段列表",
		Long: `查询花名册有权限的字段列表，根据当前用户查询花名册有权限的字段列表。

花名册字段包含：试用/转正信息、个人/家庭信息、学历信息、银行卡/合同信息、
紧急联系人和其他企业自定义信息。

认证信息（corpId、optUserId）由系统自动注入，无需手动传入。

【典型用法】
  通常作为 contact user profile get 的前置步骤，用于获取可查询的字段 code 列表。`,
		Example: `  dws contact user profile fields`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return CallMCPToolOnServerContext(CommandContext(cmd), "hrmregister", "list_authorized_roster_fields", map[string]any{})
		},
	}
	DeclareLeafMetadata(contactUserProfileFieldsCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "list_authorized_roster_fields",
				CanonicalPath:  "contact.list_authorized_roster_fields",
				CLIPath:        "contact user profile fields",
				PrimaryCLIPath: "contact user profile fields",
			},
			Description: "查询当前用户有权查看的花名册字段",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "hrmregister", RPCName: "list_authorized_roster_fields"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询当前用户有权查看的花名册字段",
				UseWhen:      []string{"查询花名册前，需要先确认当前用户可见的字段 code 时"},
				AvoidWhen:    []string{"需要读取某位员工的具体花名册字段值时不要停在字段目录，应再调用员工花名册查询。"},
				Examples:     []string{"dws contact user profile fields --format json"},
			},
		},
	})

	contactUserProfileGetCmd := &cobra.Command{
		Use:   "get",
		Short: "查询员工花名册字段信息（个人档案）",
		Long: `查询员工花名册字段信息，根据当前用户指定员工和字段列表，查询相应管理范围内员工的字段值信息。

花名册字段包含：试用/转正信息、个人/家庭信息、学历信息、银行卡/合同信息、
紧急联系人和其他企业自定义信息。

返回字段枚举说明：
  - employeeType 员工类型：0 无类型，1 全职，2 兼职，3 实习，4 劳务派遣，5 退休返聘，6 劳务外包
  - employeeStatus 员工状态：-1 无状态，1 待入职，2 试用，3 正式，4 离职，5 待离职，6 试岗，7 已退休

认证信息（corpId、optUserId）由系统自动注入，无需手动传入。
--staff-id 为查询员工 ID，--fields 为指定字段集合（逗号分隔），可通过
contact user profile fields 获取可用字段列表。

【适用场景】
  - 查询某员工的学历、家庭、银行卡、紧急联系人、合同等档案信息

【不适用场景】
  - 查询用户的部门、主管、管理员权限 → 请用 contact user get`,
		Example: `  dws contact user profile get --staff-id STAFF_ID
  dws contact user profile get --staff-id STAFF_ID --fields fieldCode1,fieldCode2`,
		RunE: func(cmd *cobra.Command, args []string) error {
			params := map[string]any{}
			if v := mustGetFlag(cmd, "staff-id"); v != "" {
				params["staffId"] = v
			}
			if v, _ := cmd.Flags().GetString("fields"); v != "" {
				fieldCodes := parseCSVValues(v)
				if len(fieldCodes) > 0 {
					params["fieldCodeList"] = fieldCodes
				}
			}
			return CallMCPToolOnServerContext(CommandContext(cmd), "hrmregister", "get_authorized_emp_rosterInfo", params)
		},
	}
	DeclareLeafMetadata(contactUserProfileGetCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_authorized_emp_rosterInfo",
				CanonicalPath:  "contact.get_authorized_emp_rosterInfo",
				CLIPath:        "contact user profile get",
				PrimaryCLIPath: "contact user profile get",
			},
			Description: "按字段 code 查询指定员工花名册字段值",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "hrmregister", RPCName: "get_authorized_emp_rosterInfo"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按字段 code 查询指定员工花名册字段值",
				UseWhen:      []string{"已确认 staffId 与可见字段 code，需要读花名册字段"},
				AvoidWhen: []string{
					"尚不知道可见字段时先用 contact user profile fields",
					"普通通讯录姓名搜索不要走花名册",
				},
				Examples: []string{"dws contact user profile get --staff-id STAFF_ID --fields fieldCode1,fieldCode2"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "fields", Property: "fieldCodeList", Required: boolPtr(false)},
				{Name: "staff-id", Required: boolPtr(false)},
			},
		},
	})
	contactUserProfileGetCmd.Flags().String("staff-id", "", "查询员工 ID（可选）")
	contactUserProfileGetCmd.Flags().String("fields", "", "指定字段集合, 逗号分隔, 可通过 profile fields 获取（可选）")

	contactUserProfileCmd.AddCommand(contactUserProfileFieldsCmd, contactUserProfileGetCmd)

	// ── user dismission 离职员工 ───────────────────────────────────────────
	contactUserDismissionCmd := newGroupCommand(&cobra.Command{
		Use:   "dismission",
		Short: "离职员工查询",
		Long:  `离职员工查询：分页获取离职员工列表，支持按员工姓名、离职时间范围、部门进行过滤。`,
		RunE:  groupRunE,
	})

	contactUserDismissionSearchCmd := &cobra.Command{
		Use:   "search",
		Short: "分页获取离职员工列表",
		Long: `分页获取离职员工列表，支持按员工姓名、离职时间范围、部门进行过滤。

认证信息（corpId、optUserId）由系统自动注入，无需手动传入。
  --name              员工姓名，模糊搜索（可选）
  --start             离职日期查询范围开始，格式 YYYY-MM-DD（可选）
  --end               离职日期查询范围结束，格式 YYYY-MM-DD（可选）
  --depts             部门 ID 列表，逗号分隔（可选）
  --hide-retirement   是否隐藏退休，默认 true（可选）
  --hide-partner      是否隐藏合作伙伴，默认 false（可选）
  --page              页码，从 1 开始（可选，默认 1）
  --limit             页大小，200 以内（可选，默认 20）

注意：--start 和 --end 必须同时设置或同时不设置，不允许只设置其中一个。

【适用场景】
  - 查询公司离职员工名单
  - 按时间范围/部门/姓名筛选离职员工

【不适用场景】
  - 查询在职员工 → 使用 contact user search`,
		Example: `  dws contact user dismission search
  dws contact user dismission search --name "张三"
  dws contact user dismission search --start 2026-01-01 --end 2026-03-31
  dws contact user dismission search --depts 123456,789012 --page 1 --limit 50`,
		RunE: func(cmd *cobra.Command, args []string) error {
			startStr, _ := cmd.Flags().GetString("start")
			endStr, _ := cmd.Flags().GetString("end")
			if (startStr == "") != (endStr == "") {
				return fmt.Errorf("--start 和 --end 必须同时设置或同时不设置")
			}
			searchVO := map[string]any{}
			if v, _ := cmd.Flags().GetString("name"); v != "" {
				searchVO["empName"] = v
			}
			if startStr != "" {
				ts, err := parseDateToTimestamp(startStr, "start")
				if err != nil {
					return err
				}
				searchVO["startDate"] = ts
			}
			if endStr != "" {
				ts, err := parseDateToTimestamp(endStr, "end")
				if err != nil {
					return err
				}
				searchVO["endDate"] = ts
			}
			if v, _ := cmd.Flags().GetString("depts"); v != "" {
				searchVO["depts"] = parseCSVInts(v)
			}
			if cmd.Flags().Changed("hide-retirement") {
				v, _ := cmd.Flags().GetBool("hide-retirement")
				searchVO["hideRetirement"] = v
			}
			if cmd.Flags().Changed("hide-partner") {
				v, _ := cmd.Flags().GetBool("hide-partner")
				searchVO["hidePartner"] = v
			}
			params := map[string]any{
				"searchVO": searchVO,
			}
			if v, _ := cmd.Flags().GetInt("page"); v > 0 {
				params["pageNum"] = v
			}
			if v, _ := cmd.Flags().GetInt("limit"); v > 0 {
				params["pageSize"] = v
			}
			return CallMCPToolOnServerContext(CommandContext(cmd), "hrmregister", "query_dismission_employee_list", params)
		},
	}
	DeclareLeafMetadata(contactUserDismissionSearchCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "query_dismission_employee_list",
				CanonicalPath:  "contact.query_dismission_employee_list",
				CLIPath:        "contact user dismission search",
				PrimaryCLIPath: "contact user dismission search",
			},
			Description: "查询离职员工列表",
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "hrmregister", RPCName: "query_dismission_employee_list"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询离职员工列表",
				UseWhen:      []string{"需要按姓名、离职时间或部门查询离职员工时"},
				AvoidWhen:    []string{"需要查询在职员工或修改离职信息时不要使用；该命令只检索离职员工记录。"},
				Examples: []string{
					"dws contact user dismission search --format json",
					"dws contact user dismission search --name \"张三\" --format json",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "depts", Property: "searchVO.depts"},
				{Name: "end", Property: "searchVO.endDate"},
				{Name: "hide-partner", Property: "searchVO.hidePartner"},
				{Name: "hide-retirement", Property: "searchVO.hideRetirement"},
				{Name: "limit", Property: "pageSize"},
				{Name: "name", Property: "searchVO.empName"},
				{Name: "page", Property: "pageNum"},
				{Name: "start", Property: "searchVO.startDate"},
			},
		},
	})
	contactUserDismissionSearchCmd.Flags().String("name", "", "员工姓名，模糊搜索（可选）")
	contactUserDismissionSearchCmd.Flags().String("start", "", "离职日期查询范围开始，格式 YYYY-MM-DD（可选），与end要么都不填要么都填")
	contactUserDismissionSearchCmd.Flags().String("end", "", "离职日期查询范围结束，格式 YYYY-MM-DD（可选），与start要么都不填要么都填")
	contactUserDismissionSearchCmd.Flags().String("depts", "", "部门 ID 列表，逗号分隔（可选）")
	contactUserDismissionSearchCmd.Flags().Bool("hide-retirement", true, "是否隐藏退休，默认 true（可选）")
	contactUserDismissionSearchCmd.Flags().Bool("hide-partner", false, "是否隐藏合作伙伴，默认 false（可选）")
	contactUserDismissionSearchCmd.Flags().Int("page", 1, "页码，从 1 开始（可选）")
	contactUserDismissionSearchCmd.Flags().Int("limit", 20, "页大小，200 以内（可选）")

	contactUserDismissionCmd.AddCommand(contactUserDismissionSearchCmd)

	contactUserInviteCmd := &cobra.Command{
		Use:   "invite",
		Short: "邀请员工加入企业",
		Long: `通过手机号邀请单个员工加入当前企业。

参数：
  --org-user-name    员工在企业内的名称
  --org-user-mobile  员工手机号
  --depts            员工所属部门列表 JSON 数组，格式: [{"deptId":1}]

认证信息（corpId、optUserId）由系统自动注入，无需手动传入。`,
		Example: `  dws contact user invite --org-user-name "张三" --org-user-mobile "13800138000" --depts '[{"deptId":1}]'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "org-user-name", "org-user-mobile"); err != nil {
				return err
			}
			deptsJSON := mustGetFlag(cmd, "depts")
			var depts []map[string]any
			if deptsJSON != "" {
				if err := json.Unmarshal([]byte(deptsJSON), &depts); err != nil {
					return fmt.Errorf("--depts JSON 解析失败: %w\n  hint: 正确格式: [{\"deptId\":1}]", err)
				}
			}
			name := strings.TrimSpace(mustGetFlag(cmd, "org-user-name"))
			mobile := strings.TrimSpace(mustGetFlag(cmd, "org-user-mobile"))
			if name == "" || mobile == "" {
				return fmt.Errorf("--org-user-name 和 --org-user-mobile 不能为空")
			}
			return callMCPToolContext(CommandContext(cmd), "add_employee", map[string]any{
				"orgUserName":   name,
				"orgUserMobile": mobile,
				"depts":         depts,
			})
		},
	}
	DeclareLeafMetadata(contactUserInviteCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "add_employee",
				CanonicalPath:  "contact.add_employee",
				CLIPath:        "contact user invite",
				PrimaryCLIPath: "contact user invite",
			},
			Description: "按手机号邀请一名员工加入当前企业",
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "Reviewed unpinned remote adapter: the executable CLI maps employee identity and decoded department JSON to contact/add_employee, which is absent from the pinned MCP metadata snapshot.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "按手机号邀请一名员工加入当前企业",
				UseWhen:      []string{"用户明确要求邀请或添加员工到当前企业，且已提供企业内姓名和手机号"},
				AvoidWhen:    []string{"需要创建企业专属登录账号时使用 contact account create；需要创建企业组织本身时使用 contact org create"},
				Examples:     []string{"dws contact user invite --org-user-name \"张三\" --org-user-mobile \"13800138000\" --depts '[{\"deptId\":1}]'"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "depts", Property: "depts", Required: boolPtr(false), InterfaceType: "array"},
				{Name: "org-user-mobile", Property: "orgUserMobile", Required: boolPtr(true)},
				{Name: "org-user-name", Property: "orgUserName", Required: boolPtr(true)},
			},
		},
	})
	contactUserInviteCmd.Flags().String("org-user-name", "", "员工在企业内的名称 (必填)")
	contactUserInviteCmd.Flags().String("org-user-mobile", "", "员工手机号 (必填)")
	contactUserInviteCmd.Flags().String("depts", "", "员工所属部门列表 JSON 数组（可选），格式: [{\"deptId\":1}]")
	contactUserUpdateCmd := newContactUserUpdateCommand()
	DeclareLeafMetadata(contactUserUpdateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "employee_update",
				CanonicalPath:  "contact.employee_update",
				CLIPath:        "contact user update",
				PrimaryCLIPath: "contact user update",
			},
			Description: "修改指定员工的企业内姓名、所属部门或直属主管",
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "Reviewed unpinned remote adapter: the executable CLI maps employee update flags to contact/employee_update, which is absent from the pinned MCP metadata snapshot.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "修改指定员工的企业内姓名、所属部门或直属主管",
				UseWhen:      []string{"用户明确要求更新已有员工的组织信息，且已确认目标 userId 和至少一个修改项"},
				AvoidWhen:    []string{"修改当前用户自己的昵称或头像应使用 contact user update-self；创建企业专属账号应使用 contact account create"},
				Examples:     []string{"dws contact user update --user-id user001 --org-user-name \"张三三\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "depts", Property: "depts", Required: boolPtr(false), InterfaceType: "array"},
				{Name: "id", Property: "userId", Required: boolPtr(false)},
				{Name: "master-user-id", Property: "masterUserId", Required: boolPtr(false)},
				{Name: "org-user-name", Property: "orgUserName", Required: boolPtr(false)},
				{Name: "user-id", Property: "userId", Required: boolPtr(true)},
				{Name: "userid", Property: "userId", Required: boolPtr(false)},
			},
		},
	})
	contactUserUpdateSelfCmd := newContactUserUpdateSelfCommand()
	DeclareLeafMetadata(contactUserUpdateSelfCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "self_user_profile_update",
				CanonicalPath:  "contact.self_user_profile_update",
				CLIPath:        "contact user update-self",
				PrimaryCLIPath: "contact user update-self",
			},
			Description: "更新当前登录用户自己的昵称或头像",
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "Reviewed unpinned remote adapter: the executable CLI maps self-profile update flags to contact/self_user_profile_update, which is absent from the pinned MCP metadata snapshot.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "更新当前登录用户自己的昵称或头像",
				UseWhen:      []string{"用户明确要求修改自己的 profile 昵称或头像 fileId"},
				AvoidWhen:    []string{"修改其他员工的组织信息应使用 contact user update；修改企业专属账号应使用 contact account update"},
				Examples:     []string{"dws contact user update-self --nick \"新昵称\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "avatar-file-id", Property: "avatarFileId", Required: boolPtr(false)},
				{Name: "nick", Property: "nick", Required: boolPtr(false)},
			},
		},
	})
	contactUserUpdateOwnnessCmd := newContactUserUpdateOwnnessCommand()
	DeclareLeafMetadata(contactUserUpdateOwnnessCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "user_ownness_update",
				CanonicalPath:  "contact.user_ownness_update",
				CLIPath:        "contact user update-ownness",
				PrimaryCLIPath: "contact user update-ownness",
			},
			Description: "更新指定用户的个人状态文本（展示在个人资料与聊天会话中，如「居家办公中」）",
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "Reviewed unpinned remote adapter: the executable CLI maps personal-status update flags to contact/user_ownness_update, which is absent from the pinned MCP metadata snapshot.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "更新指定用户的个人状态文本（如「居家办公中」）",
				UseWhen:      []string{"用户明确要求设置或修改自己/指定用户的个人状态文本，且已确认目标 userId 和状态内容"},
				AvoidWhen:    []string{"修改员工组织信息（姓名 / 部门 / 主管）应使用 contact user update；修改当前用户昵称或头像应使用 contact user update-self"},
				Examples:     []string{"dws contact user update-ownness --user-id user001 --ownness-text \"居家办公中\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "userId", Required: boolPtr(false)},
				{Name: "ownness-text", Property: "ownnessText", Required: boolPtr(true)},
				{Name: "user-id", Property: "userId", Required: boolPtr(true)},
				{Name: "userid", Property: "userId", Required: boolPtr(false)},
			},
		},
	})

	// ── flags 注册 ───────────────────────────────────────────────
	contactUserSearchCmd.Flags().String("query", "", "搜索关键词 (必填)")
	contactUserSearchCmd.Flags().String("keyword", "", "--query 的别名")
	contactUserSearchCmd.Flags().String("name", "", "--query 的别名")
	_ = contactUserSearchCmd.Flags().MarkHidden("keyword")
	_ = contactUserSearchCmd.Flags().MarkHidden("name")
	contactUserSearchMobileCmd.Flags().String("mobile", "", "手机号 (必填)")
	contactUserGetByDingtalkIdCmd.Flags().String("id", "", "钉钉号 dingtalkId (必填)")
	contactUserGetByDingtalkIdCmd.Flags().String("dingtalk-id", "", "--id 的别名")
	contactUserGetByDingtalkIdCmd.Flags().String("dingtalkId", "", "--id 的别名")
	_ = contactUserGetByDingtalkIdCmd.Flags().MarkHidden("dingtalk-id")
	_ = contactUserGetByDingtalkIdCmd.Flags().MarkHidden("dingtalkId")
	contactUserGetByOpenDingtalkIdCmd.Flags().String("id", "", "开放钉钉号ID openDingTalkId (必填)")
	contactUserGetByOpenDingtalkIdCmd.Flags().String("open-dingtalk-id", "", "--id 的别名")
	contactUserGetByOpenDingtalkIdCmd.Flags().String("openDingtalkId", "", "--id 的别名")
	_ = contactUserGetByOpenDingtalkIdCmd.Flags().MarkHidden("open-dingtalk-id")
	_ = contactUserGetByOpenDingtalkIdCmd.Flags().MarkHidden("openDingtalkId")
	contactUserGetOpenDingtalkIdCmd.Flags().String("keyword", "", "手机号（11位数字）或钉钉号 (必填)")
	contactUserGetCmd.Flags().String("ids", "", "用户 ID 列表 (必填)")
	contactUserGetCmd.Flags().String("user-id", "", "--ids 的别名")
	contactUserGetCmd.Flags().String("user-ids", "", "--ids 的别名")
	contactUserGetCmd.Flags().String("userid", "", "--ids 的别名（全小写）")
	_ = contactUserGetCmd.Flags().MarkHidden("user-id")
	_ = contactUserGetCmd.Flags().MarkHidden("user-ids")
	_ = contactUserGetCmd.Flags().MarkHidden("userid")
	userCmd.AddCommand(
		contactUserGetSelfCmd, contactUserSearchCmd, contactUserSearchMobileCmd, contactUserGetByDingtalkIdCmd, contactUserGetByOpenDingtalkIdCmd, contactUserGetOpenDingtalkIdCmd, contactUserGetCmd,
		contactUserInviteCmd,        // 邀请员工加入企业
		contactUserUpdateCmd,        // 修改员工信息
		contactUserUpdateSelfCmd,    // 更新当前用户自己的 profile 信息
		contactUserUpdateOwnnessCmd, // 更新用户个人状态
		contactUserProfileCmd,       // 花名册档案
		contactUserDismissionCmd,    // 离职员工
	)

	contactDeptSearchCmd.Flags().String("query", "", "搜索关键词 (必填)")
	contactDeptSearchCmd.Flags().String("keyword", "", "--query 的别名")
	contactDeptSearchCmd.Flags().String("name", "", "--query 的别名")
	_ = contactDeptSearchCmd.Flags().MarkHidden("keyword")
	_ = contactDeptSearchCmd.Flags().MarkHidden("name")
	// 主 flag 与 RunE 读取保持一致：get-info / list-children 用 --dept，list-members 用 --depts。
	// 历史上主 flag 曾误注册为 --id/--ids，导致 RunE 读的 --dept/--depts 未注册、命令行传入报 unknown flag。
	contactDeptGetInfoCmd.Flags().String("dept", "", "部门 ID (必填)")
	contactDeptListChildrenCmd.Flags().String("dept", "", "部门 ID (必填)")
	contactDeptListMembersCmd.Flags().String("depts", "", "部门 ID 列表 (必填)")

	// dept 系列命令统一接受 --id / --ids / --dept-id / --dept-ids 别名（集中注册避免逐命令重复写）。
	// camelCase --deptId / --deptIds 由 RegisterCamelCaseAliases 自动派生，无需手写。
	type deptIDAliasSpec struct {
		cmd     *cobra.Command
		aliases []string
	}
	contactDeptCreateCmd := newContactDeptCreateCommand()
	DeclareLeafMetadata(contactDeptCreateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "department_create",
				CanonicalPath:  "contact.department_create",
				CLIPath:        "contact dept create",
				PrimaryCLIPath: "contact dept create",
			},
			Description: "在当前企业的根部门或指定父部门下创建部门",
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "Reviewed unpinned remote adapter: the executable CLI maps department creation flags to contact/department_create, which is absent from the pinned MCP metadata snapshot.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "在当前企业的根部门或指定父部门下创建部门",
				UseWhen:      []string{"用户明确要求新建部门，且已确认部门名称、父部门及是否同步创建部门群"},
				AvoidWhen:    []string{"修改已有部门名称或父级应使用 contact dept update；仅查找部门应使用 contact dept search"},
				Examples:     []string{"dws contact dept create --name \"新产品部\" --create-dept-group=true"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "create-dept-group", Property: "createDeptGroup", Required: boolPtr(true), InterfaceType: "boolean"},
				{Name: "dept-name", Property: "deptName", Required: boolPtr(false)},
				{Name: "name", Property: "deptName", Required: boolPtr(true)},
				{Name: "parent", Property: "superDeptId", Required: boolPtr(false), InterfaceType: "integer"},
				{Name: "super-dept", Property: "superDeptId", Required: boolPtr(false), InterfaceType: "integer"},
				{Name: "super-dept-id", Property: "superDeptId", Required: boolPtr(false), InterfaceType: "integer"},
			},
		},
	})
	contactDeptUpdateCmd := newContactDeptUpdateCommand()
	DeclareLeafMetadata(contactDeptUpdateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "department_update",
				CanonicalPath:  "contact.department_update",
				CLIPath:        "contact dept update",
				PrimaryCLIPath: "contact dept update",
			},
			Description: "更新指定部门的名称，并可调整父部门",
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "Reviewed unpinned remote adapter: the executable CLI maps department update flags to contact/department_update, which is absent from the pinned MCP metadata snapshot.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "更新指定部门的名称，并可调整父部门",
				UseWhen:      []string{"用户明确要求修改已有部门名称或迁移父部门，且已确认目标 deptId"},
				AvoidWhen:    []string{"创建新部门应使用 contact dept create；仅查看部门信息应使用 contact dept get-info"},
				Examples:     []string{"dws contact dept update --dept 12345 --name \"研发中心\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "dept", Property: "deptId", Required: boolPtr(true), InterfaceType: "integer"},
				{Name: "dept-id", Property: "deptId", Required: boolPtr(false), InterfaceType: "integer"},
				{Name: "dept-ids", Property: "deptId", Required: boolPtr(false), InterfaceType: "integer"},
				{Name: "dept-name", Property: "deptName", Required: boolPtr(false)},
				{Name: "id", Property: "deptId", Required: boolPtr(false), InterfaceType: "integer"},
				{Name: "ids", Property: "deptId", Required: boolPtr(false), InterfaceType: "integer"},
				{Name: "name", Property: "deptName", Required: boolPtr(true)},
				{Name: "parent", Property: "superDeptId", Required: boolPtr(false), InterfaceType: "integer"},
				{Name: "super-dept", Property: "superDeptId", Required: boolPtr(false), InterfaceType: "integer"},
				{Name: "super-dept-id", Property: "superDeptId", Required: boolPtr(false), InterfaceType: "integer"},
			},
		},
	})
	for _, s := range []deptIDAliasSpec{
		{contactDeptGetInfoCmd, []string{"id", "dept-id", "ids", "dept-ids"}},
		{contactDeptListChildrenCmd, []string{"id", "ids", "dept-id", "dept-ids"}},
		{contactDeptListMembersCmd, []string{"ids", "id", "dept-id", "dept-ids"}},
		{contactDeptUpdateCmd, []string{"id", "ids", "dept-id", "dept-ids"}},
	} {
		for _, name := range s.aliases {
			s.cmd.Flags().String(name, "", "部门 ID 别名（等价于当前命令的主 flag）")
			_ = s.cmd.Flags().MarkHidden(name)
		}
	}
	contactDeptInviteAuditCmd := newContactDeptInviteAuditCommand()
	DeclareLeafMetadata(contactDeptInviteAuditCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "set_dept_apply_audit",
				CanonicalPath:  "contact.set_dept_apply_audit",
				CLIPath:        "contact dept invite-audit",
				PrimaryCLIPath: "contact dept invite-audit",
			},
			Description: "设置指定部门的申请加入免审核策略：--no-audit true 免审核（auditType=0），false 需管理员审核（auditType=1）",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"部门免审核设置结果","properties":{"result":{"type":"object","description":"调用结果","properties":{}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "set_dept_apply_audit"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "设置指定部门的申请加入免审核策略",
				UseWhen:      []string{"用户明确要求设置某个部门的申请免审核（部门 ID 已确认）"},
				AvoidWhen:    []string{"企业级免审核用 contact org invite-audit；未确认部门 ID 时先用 contact dept search / get-info 查询"},
				Examples: []string{
					"dws contact dept invite-audit --dept 12345 --no-audit",
					"dws contact dept invite-audit --dept 12345 --no-audit --emp-apply-join-dept true",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "dept", Property: "deptId", Required: boolPtr(true), InterfaceType: "integer", Description: "部门 ID；根部门传 1（服务端自动映射）"},
				{Name: "no-audit", Property: "auditType", Required: boolPtr(true), InterfaceType: "boolean", Description: "true=免审核（auditType=0），false=需管理员审核（auditType=1）"},
				{Name: "emp-apply-join-dept", Property: "empApplyJoinDept", Required: boolPtr(false), InterfaceType: "boolean", Description: "免审核开启时是否允许组织内成员申请加入该部门；默认 false"},
			},
		},
	})
	contactDeptCmd.AddCommand(
		contactDeptSearchCmd,
		contactDeptGetInfoCmd,
		contactDeptListChildrenCmd,
		contactDeptListMembersCmd,
		contactDeptCreateCmd,
		contactDeptUpdateCmd,
		contactDeptInviteAuditCmd,
	)

	// ── org 企业管理 ──────────────────────────────────────────────────

	contactOrgCmd := newGroupCommand(&cobra.Command{
		Use:   "org",
		Short: "企业管理",
		Long: `企业管理：创建企业，以及企业申请/邀请管理（申请开关、免审核、邀请信息、邀请与申请记录查询、申请审批）。

【何时用哪个命令】
  - 创建新企业                         → contact org create
  - 设置申请加入企业开关                → contact org invite-switch
  - 设置企业级申请免审核                → contact org invite-audit
  - 获取邀请链接/团队码/开关状态        → contact org invite-info
  - 查询已发出的邀请记录                → contact org invite-list
  - 查询用户申请记录                    → contact org apply-list
  - 同意/拒绝/屏蔽/删除申请             → contact org apply-approve / apply-reject / apply-block / apply-remove
  - 创建企业专属账号                   → contact account create
  - 邀请员工加入企业                   → contact user invite
  - 部门级申请免审核                    → contact dept invite-audit`,
		RunE: groupRunE,
	})

	contactOrgCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建企业",
		Long: `创建一个新的钉钉企业。需提供企业名称和当前用户在企业内的名称（作为创建者）。

认证信息（corpId、optUserId）由系统自动注入，无需手动传入。`,
		Example: `  dws contact org create --org-name "我的企业" --creator-username "张三"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "org-name", "creator-username"); err != nil {
				return err
			}
			orgName := strings.TrimSpace(mustGetFlag(cmd, "org-name"))
			creatorUsername := strings.TrimSpace(mustGetFlag(cmd, "creator-username"))
			if orgName == "" || creatorUsername == "" {
				return fmt.Errorf("--org-name 和 --creator-username 不能为空")
			}
			return callMCPToolContext(CommandContext(cmd), "org_create", map[string]any{
				"orgName":         orgName,
				"creatorUsername": creatorUsername,
			})
		},
	}
	DeclareLeafMetadata(contactOrgCreateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "org_create",
				CanonicalPath:  "contact.org_create",
				CLIPath:        "contact org create",
				PrimaryCLIPath: "contact org create",
			},
			Description: "创建一个新的钉钉企业组织",
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "Reviewed unpinned remote adapter: the executable CLI maps organization and creator names to contact/org_create, which is absent from the pinned MCP metadata snapshot.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "创建一个新的钉钉企业组织",
				UseWhen:      []string{"用户明确要求创建、新建、开通或初始化企业组织，并已提供企业名称和创建者企业内名称"},
				AvoidWhen:    []string{"请求中包含企业账号、专属账号或登录账号时改用 contact account create；邀请员工时改用 contact user invite"},
				Examples:     []string{"dws contact org create --org-name \"我的企业\" --creator-username \"张三\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "creator-username", Property: "creatorUsername", Required: boolPtr(true)},
				{Name: "org-name", Property: "orgName", Required: boolPtr(true)},
			},
		},
	})
	contactOrgCreateCmd.Flags().String("org-name", "", "企业名称 (必填)")
	contactOrgCreateCmd.Flags().String("creator-username", "", "创建者在企业内的名称，对应 creatorUsername (必填)")
	contactOrgCmd.AddCommand(contactOrgCreateCmd)

	// org 企业申请/邀请管理（MCP 工具：set_org_invite_switch / set_org_apply_audit /
	// get_org_invite_info / list_team_invite / query_org_apply_list / *_org_apply）。
	contactOrgInviteSwitchCmd := newContactOrgInviteSwitchCommand()
	DeclareLeafMetadata(contactOrgInviteSwitchCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "set_org_invite_switch",
				CanonicalPath:  "contact.set_org_invite_switch",
				CLIPath:        "contact org invite-switch",
				PrimaryCLIPath: "contact org invite-switch",
			},
			Description: "设置用户申请加入企业的开关（总开关与搜索/团队号/链接三个子开关），子开关不传保持不变",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"申请开关设置结果","properties":{"result":{"type":"object","description":"更新后的企业邀请信息","properties":{"url":{"type":"string","description":"邀请链接"},"inviteSwitch":{"type":"boolean","description":"邀请开关，true=开启了邀请"},"searchInviteSwitch":{"type":"boolean","description":"搜索团队名称申请加入开关"},"orgApplyCodeInviteSwitch":{"type":"boolean","description":"填写团队号申请加入开关"},"linkInviteSwitch":{"type":"boolean","description":"链接和二维码申请加入开关"},"auditType":{"type":"number","description":"审核类型，0=申请无需审核，1=申请需管理员审核"}}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "set_org_invite_switch"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "设置用户申请加入企业的开关",
				UseWhen:      []string{"用户明确要求开启/关闭申请加入企业，或调整搜索团队名/团队号/链接二维码等申请渠道"},
				AvoidWhen:    []string{"仅查看开关状态用 contact org invite-info；调整审核策略用 contact org invite-audit；部门级开关用 contact dept invite-audit"},
				Examples: []string{
					"dws contact org invite-switch --open true",
					"dws contact org invite-switch --open true --search-invite false --link-invite true",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "open", Property: "open", Required: boolPtr(true), InterfaceType: "boolean", Description: "申请加入企业总开关：true=允许用户申请加入"},
				{Name: "search-invite", Property: "searchInviteSwitch", Required: boolPtr(false), InterfaceType: "boolean", Description: "搜索团队名称申请加入开关；不传保持不变"},
				{Name: "apply-code-invite", Property: "orgApplyCodeInviteSwitch", Required: boolPtr(false), InterfaceType: "boolean", Description: "填写团队号申请加入开关；不传保持不变"},
				{Name: "link-invite", Property: "linkInviteSwitch", Required: boolPtr(false), InterfaceType: "boolean", Description: "链接和二维码申请加入开关；不传保持不变"},
			},
		},
	})

	contactOrgInviteAuditCmd := newContactOrgInviteAuditCommand()
	DeclareLeafMetadata(contactOrgInviteAuditCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "set_org_apply_audit",
				CanonicalPath:  "contact.set_org_apply_audit",
				CLIPath:        "contact org invite-audit",
				PrimaryCLIPath: "contact org invite-audit",
			},
			Description: "设置企业级申请加入免审核策略：--no-audit true 免审核（auditType=0），false 需管理员审核（auditType=1）",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"企业级免审核设置结果","properties":{"result":{"type":"object","description":"调用结果","properties":{}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "set_org_apply_audit"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "设置企业级申请加入免审核策略",
				UseWhen:      []string{"用户明确要求开启/关闭「申请加入企业免审核」，影响整个企业的申请审核策略"},
				AvoidWhen:    []string{"仅设置某个部门的免审核用 contact dept invite-audit；查看当前审核类型用 contact org invite-info"},
				Examples: []string{
					"dws contact org invite-audit --no-audit",
					"dws contact org invite-audit --no-audit=false",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "no-audit", Property: "auditType", Required: boolPtr(true), InterfaceType: "boolean", Description: "true=免审核（auditType=0，申请自动通过），false=需管理员审核（auditType=1）"},
			},
		},
	})

	contactOrgInviteInfoCmd := &cobra.Command{
		Use:   "invite-info",
		Short: "获取企业邀请信息",
		Long: `获取当前企业的邀请信息：邀请链接（url）、微信邀请链接、邀请码、邀请有效期，
以及申请加入相关开关状态（inviteSwitch、searchInviteSwitch、orgApplyCodeInviteSwitch、linkInviteSwitch）、
审核类型（auditType：0=免审核，1=需审核）等。无需参数。

【相关命令】
  - 修改申请开关      → contact org invite-switch
  - 修改审核类型      → contact org invite-audit`,
		Example: `  dws contact org invite-info`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return callMCPToolContext(CommandContext(cmd), "get_org_invite_info", nil)
		},
	}
	DeclareLeafMetadata(contactOrgInviteInfoCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_org_invite_info",
				CanonicalPath:  "contact.get_org_invite_info",
				CLIPath:        "contact org invite-info",
				PrimaryCLIPath: "contact org invite-info",
			},
			Description: "获取企业邀请信息：邀请链接、邀请码、申请开关状态与审核类型",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"企业邀请信息","properties":{"result":{"type":"object","description":"企业邀请信息","properties":{"url":{"type":"string","description":"邀请链接"},"inviteSwitch":{"type":"boolean","description":"邀请开关，true=开启了邀请"},"orgAuthLevel":{"type":"number","description":"企业认证等级，0=未认证，1=高级认证，2=中级认证，3=初级认证，4=普通认证，6=年检认证"},"searchInviteSwitch":{"type":"boolean","description":"搜索团队名称申请加入开关"},"orgApplyCodeInviteSwitch":{"type":"boolean","description":"填写团队号申请加入开关"},"linkInviteSwitch":{"type":"boolean","description":"链接和二维码申请加入开关"},"auditType":{"type":"number","description":"审核类型，0=申请无需审核，1=申请需管理员审核"},"allowEmpApplyJoinDept":{"type":"boolean","description":"是否允许员工申请加入部门（仅免审核时有效）"},"antWxUrl":{"type":"string","description":"微信邀请链接"},"expireTime":{"type":"number","description":"邀请链接过期时间（毫秒时间戳）"},"validPeriod":{"type":"number","description":"邀请有效期（天），空为永久有效"},"inviteCode":{"type":"string","description":"邀请码"}}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "get_org_invite_info"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "获取企业邀请信息（邀请链接、邀请码、申请开关与审核类型）",
				UseWhen:      []string{"用户需要获取企业邀请链接/邀请码，或查看申请加入相关开关与审核策略的当前状态"},
				AvoidWhen:    []string{"修改开关用 contact org invite-switch；修改审核类型用 contact org invite-audit；查询邀请/申请记录用 contact org invite-list / apply-list"},
				Examples:     []string{"dws contact org invite-info"},
			},
		},
	})

	contactOrgInviteListCmd := newContactOrgInviteListCommand()
	DeclareLeafMetadata(contactOrgInviteListCmd, LeafSpec{
		OutputRollout: output.RolloutUnifiedActive,
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "list_team_invite",
				CanonicalPath:  "contact.list_team_invite",
				CLIPath:        "contact org invite-list",
				PrimaryCLIPath: "contact org invite-list",
			},
			Description: "分页查询企业已发出的成员邀请记录（管理员邀请加入企业的记录），按创建时间倒序，可按状态筛选；分页信息读取 meta.pagination",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"企业邀请记录列表","properties":{"result":{"type":"object","description":"邀请记录列表","properties":{"values":{"type":"array","description":"邀请记录","items":{"type":"object","properties":{"id":{"type":"number","description":"邀请记录ID"},"status":{"type":"number","description":"邀请状态：1=未处理，2=已同意，3=已忽略或失效"},"empName":{"type":"string","description":"被邀请人姓名"},"optUserProfileModel":{"type":"object","description":"邀请人信息","properties":{"nick":{"type":"string","description":"邀请人昵称"}}}}}}}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Pagination: &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor"},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "list_team_invite"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询企业已发出的成员邀请记录列表",
				UseWhen:      []string{"用户需要查看管理员邀请加入企业的记录（如待处理邀请、邀请后未加入的成员）"},
				AvoidWhen:    []string{"查询用户主动申请加入的记录用 contact org apply-list；获取邀请链接用 contact org invite-info"},
				Examples: []string{
					"dws contact org invite-list",
					"dws contact org invite-list --status 2 --size 50",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "status", Property: "status", Required: boolPtr(false), InterfaceType: "integer", Description: "邀请状态：1=未处理（默认），2=已同意，3=已忽略或失效"},
				{Name: "size", Property: "size", Required: boolPtr(false), InterfaceType: "integer", Description: "每页条数 1-100，默认 20"},
				{Name: "cursor", Property: "cursor", Required: boolPtr(false), InterfaceType: "integer", Description: "分页游标；翻页时传上一页返回的 nextCursor"},
			},
		},
	})

	contactOrgApplyListCmd := newContactOrgApplyListCommand()
	// Safety：查询会把服务端未读申请标记为已读（见 Long 帮助），因此 Effect
	// 如实声明为 write（对齐 chat mark-read 先例）；副作用仅清除未读标记，
	// Risk 仍为 low 且无需用户确认，重复查询幂等。
	DeclareLeafMetadata(contactOrgApplyListCmd, LeafSpec{
		OutputRollout: output.RolloutUnifiedActive,
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "query_org_apply_list",
				CanonicalPath:  "contact.query_org_apply_list",
				CLIPath:        "contact org apply-list",
				PrimaryCLIPath: "contact org apply-list",
			},
			Description: "分页查询用户主动申请加入企业的记录（可按状态筛选），返回申请 ID 供后续审批命令使用；查询后服务端会把未读申请标记为已读；分页信息读取 meta.pagination",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"加入企业申请列表","properties":{"result":{"type":"object","description":"申请记录列表","properties":{"values":{"type":"array","description":"申请记录","items":{"type":"object","properties":{"id":{"type":"number","description":"申请记录ID，供 apply-approve/reject/block/remove 使用"},"status":{"type":"number","description":"申请状态：1=未处理，2=已通过，3=已拒绝，4=已屏蔽"},"content":{"type":"string","description":"申请人姓名"},"gmtCreate":{"type":"number","description":"申请时间（毫秒时间戳）"},"dept":{"type":"object","description":"申请加入的部门","properties":{"deptId":{"type":"number","description":"部门ID"},"deptName":{"type":"string","description":"部门名称"},"deptPathName":{"type":"string","description":"部门名称全路径"}}},"inviterEmployeeModel":{"type":"object","description":"邀请人信息","properties":{"nick":{"type":"string","description":"邀请人昵称"},"name":{"type":"string","description":"邀请人姓名"}}},"optEmployeeModel":{"type":"object","description":"操作人信息","properties":{"nick":{"type":"string","description":"操作人昵称"},"name":{"type":"string","description":"操作人姓名"}}}}}}}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Pagination: &contract.PaginationSpec{Kind: contract.PaginationKindCursor, CursorParameter: "cursor"},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "query_org_apply_list"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "查询用户申请加入企业的记录列表（查询会把未读申请标记为已读）",
				UseWhen:      []string{"用户需要查看待处理/已处理的企业加入申请，或需要获取申请 ID 以便审批（同意/拒绝/屏蔽/删除）；注意查询会把服务端未读申请标记为已读，属有副作用的查询"},
				AvoidWhen:    []string{"查询管理员发出的邀请记录用 contact org invite-list；直接审批时仍应先读本命令确认申请人与状态，注意本命令会清除未读标记"},
				Examples: []string{
					"dws contact org apply-list",
					"dws contact org apply-list --status 0 --size 50",
				},
			},
			Parameters: []contract.ParamDecl{
				{Name: "status", Property: "status", Required: boolPtr(false), InterfaceType: "integer", Description: "申请状态：0=全部，1=未处理（默认），2=已通过，3=已拒绝，4=已屏蔽"},
				{Name: "size", Property: "size", Required: boolPtr(false), InterfaceType: "integer", Description: "每页条数 1-100，默认 20"},
				{Name: "cursor", Property: "cursor", Required: boolPtr(false), InterfaceType: "integer", Description: "分页游标；翻页时传上一页返回的 nextCursor"},
			},
		},
	})

	contactOrgApplyApproveCmd := newContactOrgApplyDecisionCommand(contactOrgApplyDecisionSpec{
		use: "apply-approve", verbLabel: "同意", toolName: "approve_org_apply",
		risk: "medium", aliases: []string{"approve"},
	})
	DeclareLeafMetadata(contactOrgApplyApproveCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "approve_org_apply",
				CanonicalPath:  "contact.approve_org_apply",
				CLIPath:        "contact org apply-approve",
				PrimaryCLIPath: "contact org apply-approve",
			},
			Description: "同意指定的「申请加入企业」记录，申请人将加入企业",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"同意申请结果","properties":{"result":{"type":"object","description":"调用结果","properties":{}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "approve_org_apply"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "同意指定的「申请加入企业」记录",
				UseWhen:      []string{"用户明确要求同意某条加入企业申请，且已通过 contact org apply-list 确认申请 ID 与申请人"},
				AvoidWhen:    []string{"拒绝用 contact org apply-reject；屏蔽申请人用 contact org apply-block；未确认申请内容前不要执行"},
				Examples:     []string{"dws contact org apply-approve --id 12345"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "id", Required: boolPtr(true), InterfaceType: "integer", Description: "申请记录 ID，来自 contact org apply-list 的 id 字段"},
			},
		},
	})

	contactOrgApplyRejectCmd := newContactOrgApplyDecisionCommand(contactOrgApplyDecisionSpec{
		use: "apply-reject", verbLabel: "拒绝", toolName: "reject_org_apply",
		risk: "medium", withReason: true, aliases: []string{"reject"},
	})
	DeclareLeafMetadata(contactOrgApplyRejectCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "reject_org_apply",
				CanonicalPath:  "contact.reject_org_apply",
				CLIPath:        "contact org apply-reject",
				PrimaryCLIPath: "contact org apply-reject",
			},
			Description: "拒绝指定的「申请加入企业」记录，需填写拒绝原因",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"拒绝申请结果","properties":{"result":{"type":"object","description":"调用结果","properties":{}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "reject_org_apply"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "拒绝指定的「申请加入企业」记录",
				UseWhen:      []string{"用户明确要求拒绝某条加入企业申请并说明了拒绝原因"},
				AvoidWhen:    []string{"同意用 contact org apply-approve；屏蔽申请人用 contact org apply-block；删除记录用 contact org apply-remove"},
				Examples:     []string{"dws contact org apply-reject --id 12345 --reason \"不符合入职条件\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "id", Required: boolPtr(true), InterfaceType: "integer", Description: "申请记录 ID，来自 contact org apply-list 的 id 字段"},
				{Name: "reason", Property: "reason", Required: boolPtr(true), Description: "拒绝原因，会记录在申请处理记录中"},
			},
		},
	})

	contactOrgApplyBlockCmd := newContactOrgApplyDecisionCommand(contactOrgApplyDecisionSpec{
		use: "apply-block", verbLabel: "屏蔽", toolName: "block_org_apply",
		risk: "high", withReason: true, aliases: []string{"block"},
	})
	DeclareLeafMetadata(contactOrgApplyBlockCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "high",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "block_org_apply",
				CanonicalPath:  "contact.block_org_apply",
				CLIPath:        "contact org apply-block",
				PrimaryCLIPath: "contact org apply-block",
			},
			Description: "屏蔽指定的「申请加入企业」记录（拉黑该申请人），需填写屏蔽原因",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"屏蔽申请结果","properties":{"result":{"type":"object","description":"调用结果","properties":{}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "block_org_apply"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "屏蔽指定的「申请加入企业」记录（拉黑申请人）",
				UseWhen:      []string{"用户明确要求屏蔽/拉黑某申请人及其申请记录，并说明屏蔽原因"},
				AvoidWhen:    []string{"仅拒绝单次申请用 contact org apply-reject；屏蔽后申请人后续申请也会被拦截，非明确要求不要使用"},
				Examples:     []string{"dws contact org apply-block --id 12345 --reason \"恶意重复申请\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "id", Required: boolPtr(true), InterfaceType: "integer", Description: "申请记录 ID，来自 contact org apply-list 的 id 字段"},
				{Name: "reason", Property: "reason", Required: boolPtr(true), Description: "屏蔽原因，会记录在申请处理记录中"},
			},
		},
	})

	contactOrgApplyRemoveCmd := newContactOrgApplyDecisionCommand(contactOrgApplyDecisionSpec{
		use: "apply-remove", verbLabel: "删除", toolName: "remove_org_apply",
		risk: "high", aliases: []string{"remove", "apply-delete"},
	})
	DeclareLeafMetadata(contactOrgApplyRemoveCmd, LeafSpec{
		// Safety：apply-remove 删除的申请记录不可恢复，因此 Effect 必须声明为
		// destructive，让依赖 Effect 做风险分级的 Agent/消费者正确识别其破坏
		// 性；保留 user_required 确认门禁与 non_idempotent 幂等语义。
		Safety: contract.SafetySpec{
			Effect: "destructive", Risk: "high",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "remove_org_apply",
				CanonicalPath:  "contact.remove_org_apply",
				CLIPath:        "contact org apply-remove",
				PrimaryCLIPath: "contact org apply-remove",
			},
			Description: "删除指定的「申请加入企业」记录（记录删除后不可恢复）",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"删除申请结果","properties":{"result":{"type":"object","description":"调用结果","properties":{}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "remove_org_apply"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "删除指定的「申请加入企业」记录（删除后不可恢复）",
				UseWhen:      []string{"用户明确要求删除某条申请记录且已理解删除后不可恢复"},
				AvoidWhen:    []string{"正常审批用 apply-approve / apply-reject；删除不可恢复，优先考虑拒绝或屏蔽"},
				Examples:     []string{"dws contact org apply-remove --id 12345"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "id", Property: "id", Required: boolPtr(true), InterfaceType: "integer", Description: "申请记录 ID，来自 contact org apply-list 的 id 字段"},
			},
		},
	})

	contactOrgCmd.AddCommand(
		contactOrgInviteSwitchCmd,
		contactOrgInviteAuditCmd,
		contactOrgInviteInfoCmd,
		contactOrgInviteListCmd,
		contactOrgApplyListCmd,
		contactOrgApplyApproveCmd,
		contactOrgApplyRejectCmd,
		contactOrgApplyBlockCmd,
		contactOrgApplyRemoveCmd,
	)

	// ── account 企业账号管理 ──────────────────────────────────────────

	contactAccountCmd := newGroupCommand(&cobra.Command{
		Use:   "account",
		Short: "企业账号管理",
		Long:  "企业账号管理：创建或更新企业专属账号。",
		RunE:  groupRunE,
	})

	contactAccountCreateCmd := &cobra.Command{
		Use:   "create",
		Short: "创建企业专属账号",
		Long: `为当前企业创建一个专属登录账号。

必填：--org-user-name、--login-id
可选：--org-user-mobile、--email、--dept-ids、--send-pwd-via-sms

注意：
  - 登录号（--login-id）请勿包含手机号等联系方式，否则可能被运营商拦截短信
  - --send-pwd-via-sms 控制是否通过手机短信/邮件发送登录邀请

认证信息（corpId、optUserId）由系统自动注入，无需手动传入。`,
		Example: `  dws contact account create --org-user-name "张三" --login-id "zhangsan001" --org-user-mobile "13800138000" --email "zhangsan@example.com" --dept-ids "1,2,3" --send-pwd-via-sms`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateRequiredFlags(cmd, "org-user-name", "login-id"); err != nil {
				return err
			}
			orgUserName := strings.TrimSpace(mustGetFlag(cmd, "org-user-name"))
			loginID := strings.TrimSpace(mustGetFlag(cmd, "login-id"))
			if orgUserName == "" || loginID == "" {
				return fmt.Errorf("--org-user-name 和 --login-id 不能为空")
			}
			toolArgs := map[string]any{
				"orgUserName": orgUserName,
				"loginId":     loginID,
			}
			if cmd.Flags().Changed("send-pwd-via-sms") {
				sendPwdViaSMS, _ := cmd.Flags().GetBool("send-pwd-via-sms")
				toolArgs["sendPwdViaSms"] = sendPwdViaSMS
			}
			if mobile := strings.TrimSpace(mustGetFlag(cmd, "org-user-mobile")); mobile != "" {
				toolArgs["orgUserMobile"] = mobile
			}
			if email := strings.TrimSpace(mustGetFlag(cmd, "email")); email != "" {
				toolArgs["email"] = email
			}
			if cmd.Flags().Changed("dept-ids") {
				ids, err := parseCSVIntsStrict(mustGetFlag(cmd, "dept-ids"))
				if err != nil {
					return fmt.Errorf("--dept-ids 解析失败: %w", err)
				}
				toolArgs["deptIds"] = ids
			}
			return callMCPToolContext(CommandContext(cmd), "exclusive_account_create", toolArgs)
		},
	}
	DeclareLeafMetadata(contactAccountCreateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "not_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "exclusive_account_create",
				CanonicalPath:  "contact.exclusive_account_create",
				CLIPath:        "contact account create",
				PrimaryCLIPath: "contact account create",
			},
			Description: "为当前企业创建专属登录账号",
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "Reviewed unpinned remote adapter: the executable CLI maps enterprise-account flags to contact/exclusive_account_create, which is absent from the pinned MCP metadata snapshot.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "为当前企业创建专属登录账号",
				UseWhen:      []string{"用户明确要求创建企业账号、专属账号或企业登录账号，并已提供员工名称和登录号"},
				AvoidWhen:    []string{"创建企业组织本身应使用 contact org create；仅邀请已有手机号员工入企应使用 contact user invite"},
				Examples:     []string{"dws contact account create --org-user-name \"张三\" --login-id \"zhangsan001\" --org-user-mobile \"13800138000\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "dept-ids", Property: "deptIds", Required: boolPtr(false), InterfaceType: "array"},
				{Name: "email", Property: "email", Required: boolPtr(false)},
				{Name: "login-id", Property: "loginId", Required: boolPtr(true)},
				{Name: "org-user-mobile", Property: "orgUserMobile", Required: boolPtr(false)},
				{Name: "org-user-name", Property: "orgUserName", Required: boolPtr(true)},
				{Name: "send-pwd-via-sms", Property: "sendPwdViaSms", Required: boolPtr(false), InterfaceType: "boolean"},
			},
		},
	})
	contactAccountCreateCmd.Flags().String("org-user-name", "", "员工在企业内的名称 (必填)")
	contactAccountCreateCmd.Flags().String("login-id", "", "登录号 (必填)，请勿包含手机号")
	contactAccountCreateCmd.Flags().String("org-user-mobile", "", "员工手机号（可选）")
	contactAccountCreateCmd.Flags().String("email", "", "邮箱（可选）")
	contactAccountCreateCmd.Flags().String("dept-ids", "", "要加入的部门 ID 列表，逗号分隔（可选）")
	contactAccountCreateCmd.Flags().Bool("send-pwd-via-sms", false, "是否通过手机短信/邮件发送登录邀请（可选）")
	contactAccountUpdateCmd := newContactAccountUpdateCommand()
	DeclareLeafMetadata(contactAccountUpdateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "unknown",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "exclusive_account_user_update",
				CanonicalPath:  "contact.exclusive_account_user_update",
				CLIPath:        "contact account update",
				PrimaryCLIPath: "contact account update",
			},
			Description: "更新企业专属账号的组织信息或个人资料",
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "Reviewed unpinned remote adapter: the executable CLI maps enterprise-account update flags to contact/exclusive_account_user_update, which is absent from the pinned MCP metadata snapshot.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "更新企业专属账号的组织信息或个人资料",
				UseWhen:      []string{"用户明确要求修改已有企业专属账号的姓名、部门、主管、昵称或头像"},
				AvoidWhen:    []string{"创建新企业专属账号应使用 contact account create；修改普通员工组织信息应使用 contact user update"},
				Examples:     []string{"dws contact account update --user-id user001 --nick \"新昵称\""},
			},
			Parameters: []contract.ParamDecl{
				{Name: "avatar-file-id", Property: "avatarFileId", Required: boolPtr(false)},
				{Name: "depts", Property: "depts", Required: boolPtr(false), InterfaceType: "array"},
				{Name: "id", Property: "userId", Required: boolPtr(false)},
				{Name: "master-user-id", Property: "masterUserId", Required: boolPtr(false)},
				{Name: "nick", Property: "nick", Required: boolPtr(false)},
				{Name: "org-user-name", Property: "orgUserName", Required: boolPtr(false)},
				{Name: "user-id", Property: "userId", Required: boolPtr(true)},
				{Name: "userid", Property: "userId", Required: boolPtr(false)},
			},
		},
	})
	contactAccountCmd.AddCommand(contactAccountCreateCmd, contactAccountUpdateCmd)

	// ── exclusive-account 企业账号状态 ──────────────────────────

	contactExclusiveAccountCmd := newGroupCommand(&cobra.Command{
		Use:   "exclusive-account",
		Short: "企业账号状态管理",
		Long: `企业专属账号状态管理：停用或启用企业账号。

【何时用哪个命令】
  - 停用企业账号（无法登录）           → contact exclusive-account disable
  - 重新启用已停用的企业账号           → contact exclusive-account enable
  - 创建企业专属账号                   → contact account create
  - 更新企业账号资料                   → contact account update`,
		RunE: groupRunE,
	})

	contactExclusiveAccountDisableCmd := newContactExclusiveAccountSetStatusCommand("disable", "停用", "disable")
	DeclareLeafMetadata(contactExclusiveAccountDisableCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "exclusive_account_disable",
				CanonicalPath:  "contact.exclusive_account_disable",
				CLIPath:        "contact exclusive-account disable",
				PrimaryCLIPath: "contact exclusive-account disable",
			},
			Description: "停用指定的企业专属账号，停用后该账号无法登录钉钉",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"停用企业账号结果","properties":{"result":{"type":"object","description":"调用结果","properties":{}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "exclusive_account_set_status"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "停用指定的企业专属账号",
				UseWhen:      []string{"用户明确要求停用/禁用某个企业专属账号（员工 userid 已确认）"},
				AvoidWhen:    []string{"恢复登录用 contact exclusive-account enable；更新账号资料用 contact account update；不确定 userid 时先通过 contact user search 确认"},
				Examples:     []string{"dws contact exclusive-account disable --staff-id user001"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "staff-id", Property: "uesrId", Required: boolPtr(true), Description: "企业账号的员工 userid（映射到 MCP 工具入参 uesrId，平台侧历史字段名）"},
			},
		},
	})
	contactExclusiveAccountEnableCmd := newContactExclusiveAccountSetStatusCommand("enable", "启用", "enable")
	DeclareLeafMetadata(contactExclusiveAccountEnableCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "exclusive_account_enable",
				CanonicalPath:  "contact.exclusive_account_enable",
				CLIPath:        "contact exclusive-account enable",
				PrimaryCLIPath: "contact exclusive-account enable",
			},
			Description: "重新启用已停用的企业专属账号，启用后该账号恢复登录",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"启用企业账号结果","properties":{"result":{"type":"object","description":"调用结果","properties":{}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "mcp",
				Availability: "available",
				Ref:          &contract.InterfaceRefSpec{ProductID: "contact", RPCName: "exclusive_account_set_status"},
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "重新启用已停用的企业专属账号",
				UseWhen:      []string{"用户明确要求启用/恢复某个已停用的企业专属账号"},
				AvoidWhen:    []string{"停用账号用 contact exclusive-account disable；创建新账号用 contact account create"},
				Examples:     []string{"dws contact exclusive-account enable --staff-id user001"},
			},
			Parameters: []contract.ParamDecl{
				{Name: "staff-id", Property: "uesrId", Required: boolPtr(true), Description: "企业账号的员工 userid（映射到 MCP 工具入参 uesrId，平台侧历史字段名）"},
			},
		},
	})
	contactExclusiveAccountCmd.AddCommand(contactExclusiveAccountDisableCmd, contactExclusiveAccountEnableCmd)

	relationCmd.AddCommand(contactRelationListMyFollowingsCmd)

	// ── ext-field 自定义成员字段 ──────────────────────────────────────────────────
	contactExtFieldCmd := newGroupCommand(&cobra.Command{
		Use:     "ext-field",
		Aliases: []string{"org-field", "custom-field"},
		Short:   "自定义成员字段管理",
		Long: `自定义成员字段管理：列出、创建、更新属性、删除企业自定义字段。

【何时用哪个命令】
  - contact ext-field list     列出企业所有自定义成员字段
  - contact ext-field create   创建新的自定义成员字段
  - contact ext-field update   更新字段属性（clientDisplay / isSearch 等）
  - contact ext-field delete   删除自定义字段`,
		RunE: groupRunE,
	})

	contactExtFieldListCmd := newContactExtFieldListCommand()
	DeclareLeafMetadata(contactExtFieldListCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "read", Risk: "low",
			Confirmation: "not_required", Idempotency: "idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "get_org_ext_fields",
				CanonicalPath:  "contact.get_org_ext_fields",
				CLIPath:        "contact ext-field list",
				PrimaryCLIPath: "contact ext-field list",
			},
			Description: "列出企业内所有自定义成员字段（包括系统预置字段和企业自定义字段）及其属性",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"自定义字段列表查询结果","properties":{"result":{"type":"array","description":"字段列表","items":{"type":"object","properties":{"orgSelfTag":{"type":"boolean","description":"是否企业自定义字段，系统预置字段为false，企业自定义字段为true"},"isSearch":{"type":"boolean","description":"是否可被搜索"},"modifiable":{"type":"boolean","description":"是否可修改"},"required":{"type":"boolean","description":"是否必填"},"name":{"type":"string","description":"字段名称"},"code":{"type":"string","description":"字段编码"},"clientDisplay":{"type":"boolean","description":"是否在客户端展示"},"attrType":{"type":"string","description":"字段类型"},"multiValue":{"type":"boolean","description":"是否支持多值"},"deletable":{"type":"boolean","description":"是否可删除"},"displayOrder":{"type":"number","description":"展示排序"},"i18nEditable":{"type":"boolean","description":"是否可国际化"},"i18nName":{"type":"object","description":"字段名称的国际化值"},"desensitizeShow":{"type":"boolean","description":"是否以脱敏方式展示"},"newVersion":{"type":"boolean","description":"是否新版字段"}}}},"success":{"type":"boolean","description":"是否成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "The executable CLI composes the get_org_ext_fields MCP tool call manually.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "列出企业自定义成员字段",
				UseWhen:      []string{"需要查询企业内有哪些自定义成员字段时"},
				AvoidWhen:    []string{"需要读取某位员工的具体字段值时应使用 contact user profile get"},
				Examples:     []string{`dws contact ext-field list`},
			},
			Parameters: []contract.ParamDecl{},
		},
	})

	contactExtFieldCreateCmd := newContactExtFieldCreateCommand()
	DeclareLeafMetadata(contactExtFieldCreateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "add_org_ext_attrs",
				CanonicalPath:  "contact.add_org_ext_attrs",
				CLIPath:        "contact ext-field create",
				PrimaryCLIPath: "contact ext-field create",
			},
			Description: "在通讯录中创建新的自定义成员字段",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"创建自定义字段结果","properties":{"result":{"type":"object","description":"调用结果","properties":{"code":{"type":"string","description":"字段编码"},"name":{"type":"string","description":"字段名称"},"clientDisplay":{"type":"boolean","description":"是否在客户端展示"},"isSearch":{"type":"boolean","description":"是否可搜索"},"orgSelfTag":{"type":"integer","description":"字段类型"}},"required":["code","name"]},"success":{"type":"boolean","description":"是否创建成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "The executable CLI composes the add_org_ext_attrs MCP tool call manually: the orgEmpAttrModels wrapper array and fixed orgSelfTag/newAdd fields are CLI-side conventions.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "创建通讯录自定义成员字段",
				UseWhen:      []string{"需要为企业新增自定义成员字段（如职级、员工类型）时"},
				AvoidWhen:    []string{"更新或删除已有字段应使用 contact ext-field update / delete"},
				Examples:     []string{`dws contact ext-field create --name "职级"`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "name", Property: "orgEmpAttrModels[0].name", Required: boolPtr(true), Description: "自定义字段显示名称"},
			},
		},
	})

	contactExtFieldUpdateCmd := newContactExtFieldUpdateCommand()
	DeclareLeafMetadata(contactExtFieldUpdateCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "medium",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "update_org_ext_attrs",
				CanonicalPath:  "contact.update_org_ext_attrs",
				CLIPath:        "contact ext-field update",
				PrimaryCLIPath: "contact ext-field update",
			},
			Description: "更新指定自定义字段的属性设置，如 clientDisplay（是否在 profile 展示）、isSearch（是否支持搜索）等",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"更新自定义字段结果","properties":{"result":{"type":"object","description":"调用结果","properties":{"code":{"type":"string","description":"字段编码"},"name":{"type":"string","description":"字段名称"},"clientDisplay":{"type":"boolean","description":"是否在客户端展示"},"isSearch":{"type":"boolean","description":"是否可搜索"},"orgSelfTag":{"type":"integer","description":"字段类型"}},"required":["code"]},"success":{"type":"boolean","description":"是否更新成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "The executable CLI composes the update_org_ext_attrs MCP tool call manually: the orgEmpAttrModels wrapper array is a CLI-side convention.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "更新自定义字段属性设置",
				UseWhen:      []string{"需要修改已有自定义字段的展示/搜索等属性时"},
				AvoidWhen:    []string{"创建新字段应使用 contact ext-field create；删除字段应使用 contact ext-field delete"},
				Examples:     []string{`dws contact ext-field update --code "rank" --client-display true --is-search false`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "code", Property: "orgEmpAttrModels[0].code", Required: boolPtr(true), Description: "自定义字段编码"},
				{Name: "org-self-tag", Property: "orgEmpAttrModels[0].orgSelfTag", Required: boolPtr(false), InterfaceType: "integer", Description: "字段类型：1 企业个性化字段，0 默认扩展字段"},
				{Name: "client-display", Property: "orgEmpAttrModels[0].clientDisplay", Required: boolPtr(true), Description: "是否在客户端展示：true / false"},
				{Name: "is-search", Property: "orgEmpAttrModels[0].isSearch", Required: boolPtr(true), Description: "是否支持搜索：true / false"},
			},
		},
	})

	contactExtFieldDeleteCmd := newContactExtFieldDeleteCommand()
	DeclareLeafMetadata(contactExtFieldDeleteCmd, LeafSpec{
		Safety: contract.SafetySpec{
			Effect: "write", Risk: "high",
			Confirmation: "user_required", Idempotency: "non_idempotent",
		},
		Contract: LeafContract{
			Identity: contract.ToolIdentitySpec{
				ProductID:      "contact",
				Name:           "remove_org_ext_attrs",
				CanonicalPath:  "contact.remove_org_ext_attrs",
				CLIPath:        "contact ext-field delete",
				PrimaryCLIPath: "contact ext-field delete",
			},
			Description: "删除指定的自定义成员字段",
			Result: &contract.ResultSpec{
				Outcomes:   []contract.ResultOutcome{contract.ResultOutcomeSuccess, contract.ResultOutcomeFailure},
				DataSchema: json.RawMessage(`{"type":"object","description":"删除自定义字段结果","properties":{"result":{"type":"object","description":"调用结果","properties":{"code":{"type":"string","description":"字段编码"},"name":{"type":"string","description":"字段名称"},"clientDisplay":{"type":"boolean","description":"是否在客户端展示"},"isSearch":{"type":"boolean","description":"是否可搜索"},"orgSelfTag":{"type":"integer","description":"字段类型"}},"required":["code"]},"success":{"type":"boolean","description":"是否删除成功"},"errorCode":{"type":"string","description":"错误码"},"errorMsg":{"type":"string","description":"错误信息"}},"required":["success"],"additionalProperties":true}`),
			},
			Interface: &contract.InterfaceSpec{
				Mode:         "composite",
				Availability: "available",
				Reason:       "The executable CLI composes the remove_org_ext_attrs MCP tool call manually: the orgEmpAttrModels wrapper array and fixed toDelete field are CLI-side conventions.",
			},
			Selection: contract.SelectionSpec{
				AgentSummary: "删除通讯录自定义成员字段",
				UseWhen:      []string{"需要删除企业自定义成员字段时"},
				AvoidWhen:    []string{"创建新字段应使用 contact ext-field create；更新属性应使用 contact ext-field update"},
				Examples:     []string{`dws contact ext-field delete --code "rank"`},
			},
			Parameters: []contract.ParamDecl{
				{Name: "code", Property: "orgEmpAttrModels[0].code", Required: boolPtr(true), Description: "自定义字段编码"},
				{Name: "org-self-tag", Property: "orgEmpAttrModels[0].orgSelfTag", Required: boolPtr(false), InterfaceType: "integer", Description: "字段类型：1 企业个性化字段，0 默认扩展字段"},
			},
		},
	})

	contactExtFieldCmd.AddCommand(contactExtFieldListCmd, contactExtFieldCreateCmd, contactExtFieldUpdateCmd, contactExtFieldDeleteCmd)

	root.AddCommand(userCmd, contactDeptCmd, contactLabelCmd, contactExtFieldCmd, relationCmd, contactOrgCmd, contactAccountCmd, contactExclusiveAccountCmd)

	addQueryFlags := func(cmd *cobra.Command) {
		cmd.Flags().String("query", "", "搜索关键词 (必填)")
		cmd.Flags().String("keyword", "", "--query 的别名")
		cmd.Flags().String("name", "", "--query 的别名")
		_ = cmd.Flags().MarkHidden("keyword")
		_ = cmd.Flags().MarkHidden("name")
	}
	addUserIDFlags := func(cmd *cobra.Command) {
		cmd.Flags().String("ids", "", "用户 ID 列表")
		cmd.Flags().String("user-id", "", "--ids 的别名")
		cmd.Flags().String("user-ids", "", "--ids 的别名")
		cmd.Flags().String("userid", "", "--ids 的别名（全小写）")
		_ = cmd.Flags().MarkHidden("user-id")
		_ = cmd.Flags().MarkHidden("user-ids")
		_ = cmd.Flags().MarkHidden("userid")
	}
	addLabelNameFlags := func(cmd *cobra.Command) {
		cmd.Flags().String("names", "", "角色名称，逗号分隔")
		cmd.Flags().String("name", "", "--names 的别名")
		cmd.Flags().String("query", "", "--names 的别名")
		cmd.Flags().String("keyword", "", "--names 的别名")
		_ = cmd.Flags().MarkHidden("name")
		_ = cmd.Flags().MarkHidden("query")
		_ = cmd.Flags().MarkHidden("keyword")
	}
	addLabelIDFlags := func(cmd *cobra.Command) {
		cmd.Flags().String("id", "", "角色 ID")
		cmd.Flags().String("label-id", "", "--id 的别名")
		cmd.Flags().String("role-id", "", "--id 的别名")
		_ = cmd.Flags().MarkHidden("label-id")
		_ = cmd.Flags().MarkHidden("role-id")
	}
	addDeptIDFlags := func(cmd *cobra.Command) {
		cmd.Flags().String("dept", "", "部门 ID")
		cmd.Flags().String("id", "", "--dept 的别名")
		cmd.Flags().String("dept-id", "", "--dept 的别名")
		cmd.Flags().String("dept-ids", "", "--dept 的别名")
		_ = cmd.Flags().MarkHidden("id")
		_ = cmd.Flags().MarkHidden("dept-id")
		_ = cmd.Flags().MarkHidden("dept-ids")
	}
	runContactUserGet := func(cmd *cobra.Command, args []string) error {
		if err := validateRequiredFlagWithAliases(cmd, contactUserIDFlagKeys[0], contactUserIDFlagKeys[1:]...); err != nil {
			return err
		}
		raw := flagOrFallback(cmd, contactUserIDFlagKeys[0], contactUserIDFlagKeys[1:]...)
		for _, part := range parseCSVValues(raw) {
			switch strings.ToLower(strings.TrimSpace(part)) {
			case "me", "self", "current", "whoami", "i":
				return fmt.Errorf("--ids 需要真实的 userId，不接受 %q 这类占位符\n  hint: 获取当前用户用: dws contact user get-self", part)
			}
		}
		return callMCPToolContext(CommandContext(cmd), "get_user_info_by_user_ids", map[string]any{
			"user_id_list": parseCSVValues(raw),
		})
	}
	runContactUserSearch := func(cmd *cobra.Command, args []string) error {
		if err := validateRequiredFlagWithAliases(cmd, "query", "keyword", "name"); err != nil {
			return err
		}
		return callMCPToolContext(CommandContext(cmd), "search_contact_by_key_word", map[string]any{
			"keyword": flagOrFallback(cmd, "query", "keyword", "name"),
		})
	}

	contactRootSearchCmd := &cobra.Command{
		Use:    "search",
		Short:  "按关键词搜索用户（兼容入口）",
		Hidden: true,
		RunE:   runContactUserSearch,
	}
	contactRootFindCmd := &cobra.Command{
		Use:    "find",
		Short:  "按关键词搜索用户（兼容入口）",
		Hidden: true,
		RunE:   runContactUserSearch,
	}
	addQueryFlags(contactRootSearchCmd)
	addQueryFlags(contactRootFindCmd)

	contactRootGetCmd := &cobra.Command{
		Use:    "get",
		Short:  "获取用户/部门/角色详情（兼容入口）",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case contactAnyFlagChanged(cmd, contactUserIDFlagKeys...):
				return runContactUserGet(cmd, args)
			case contactAnyFlagChanged(cmd, "dept", "id", "dept-id", "dept-ids"):
				deptID, err := contactParseInt64WithAliases(cmd, "dept", "id", "dept-id", "dept-ids")
				if err != nil {
					return err
				}
				return callMCPToolContext(CommandContext(cmd), "get_dept_info_by_dept_id", map[string]any{"deptId": deptID})
			case contactAnyFlagChanged(cmd, "names", "name", "query", "keyword"):
				return runContactLabelGet(cmd, args)
			case contactAnyFlagChanged(cmd, "label-id", "role-id"):
				return runContactLabelMembers(cmd, args)
			default:
				return fmt.Errorf("contact get 需要指定 --ids <userId>、--dept <deptId>、--names <角色名> 或 --label-id <角色ID>")
			}
		},
	}
	addUserIDFlags(contactRootGetCmd)
	addDeptIDFlags(contactRootGetCmd)
	addLabelNameFlags(contactRootGetCmd)
	contactRootGetCmd.Flags().String("label-id", "", "角色 ID")
	contactRootGetCmd.Flags().String("role-id", "", "--label-id 的别名")
	_ = contactRootGetCmd.Flags().MarkHidden("role-id")

	contactRootListCmd := &cobra.Command{
		Use:    "list",
		Short:  "列出角色/部门成员/用户详情（兼容入口）",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case contactAnyFlagChanged(cmd, "depts", "id", "dept-id", "dept-ids"):
				if err := validateRequiredFlagWithAliases(cmd, "depts", "id", "dept-id", "dept-ids"); err != nil {
					return err
				}
				raw := flagOrFallback(cmd, "depts", "id", "dept-id", "dept-ids")
				setName := contactFirstSetFlagName(cmd, "depts", "id", "dept-id", "dept-ids")
				for _, t := range parseCSVValues(raw) {
					if _, ok := contactRootDeptLikeTokens[strings.ToLower(strings.TrimSpace(t))]; ok {
						return fmt.Errorf("flag --%s 包含非法占位符 %q；钉钉根部门 deptId=1，请使用 --%s 1", setName, t, setName)
					}
				}
				return callMCPToolContext(CommandContext(cmd), "get_dept_members_by_deptId", map[string]any{"deptIds": parseCSVValues(raw)})
			case contactAnyFlagChanged(cmd, contactUserIDFlagKeys...):
				return runContactUserGet(cmd, args)
			case contactAnyFlagChanged(cmd, "names", "name", "query", "keyword"):
				return runContactLabelGet(cmd, args)
			default:
				return runContactLabelList(cmd, args)
			}
		},
	}
	contactRootListCmd.Flags().String("depts", "", "部门 ID 列表")
	contactRootListCmd.Flags().String("id", "", "--depts 的别名")
	contactRootListCmd.Flags().String("dept-id", "", "--depts 的别名")
	contactRootListCmd.Flags().String("dept-ids", "", "--depts 的别名")
	_ = contactRootListCmd.Flags().MarkHidden("id")
	_ = contactRootListCmd.Flags().MarkHidden("dept-id")
	_ = contactRootListCmd.Flags().MarkHidden("dept-ids")
	addUserIDFlags(contactRootListCmd)
	addLabelNameFlags(contactRootListCmd)

	for _, use := range []string{"self", "me", "whoami", "get-self", "user-self", "current-user"} {
		root.AddCommand(&cobra.Command{
			Use:    use,
			Short:  "获取当前用户信息（兼容入口）",
			Hidden: true,
			RunE:   contactUserGetSelfCmd.RunE,
		})
	}
	root.AddCommand(contactRootSearchCmd, contactRootFindCmd, contactRootGetCmd, contactRootListCmd)

	contactHintSubCmd := func(use, suggestion string) *cobra.Command {
		c := hintSubCmd(use, suggestion)
		runHint := c.RunE
		c.DisableFlagParsing = true
		c.RunE = func(cmd *cobra.Command, args []string) error {
			for _, arg := range args {
				if arg == "--help" || arg == "-h" {
					return cmd.Help()
				}
			}
			return runHint(cmd, args)
		}
		return c
	}

	root.AddCommand(contactHintSubCmd("department", "use: dws contact dept [search|list-members|list-children|get-info]"))

	// hint: dws contact user find/list/info/detail → 指向 user search / user get
	userCmd.AddCommand(contactHintSubCmd("find", "use: dws contact user search --query <关键词>"))
	userCmd.AddCommand(contactHintSubCmd("list", "use: dws contact user search --query <关键词>"))
	// 针对 LLM 常混淆的 REST 风格子命名：user info / user detail / user get-info
	userCmd.AddCommand(contactHintSubCmd("info", "use: dws contact user get --ids <用户ID>  or  dws contact user get-self"))
	userCmd.AddCommand(contactHintSubCmd("detail", "use: dws contact user get --ids <用户ID>"))
	userCmd.AddCommand(contactHintSubCmd("get-info", "use: dws contact user get --ids <用户ID>"))
	// 注：me / whoami / current 现已是 get-self 的真别名（Aliases），不再注册 hintSubCmd（会与真别名冲突）。

	// hint: dws contact dept list / dept info / dept detail → 指向 list-members / list-children / get-info
	contactDeptCmd.AddCommand(contactHintSubCmd("list", "use: dws contact dept list-members --depts <部门ID>  or  dws contact dept list-children --dept <父部门ID>"))
	contactDeptCmd.AddCommand(contactHintSubCmd("info", "use: dws contact dept get-info --dept <部门ID>"))
	contactDeptCmd.AddCommand(contactHintSubCmd("detail", "use: dws contact dept get-info --dept <部门ID>"))

	// dws contact label find/search/info/detail/list-all → 真实兼容入口。
	// 注：list 已是真命令（label list），不再注册 hintSubCmd（会与真命令冲突）。
	for _, use := range []string{"find", "search", "info"} {
		cmd := &cobra.Command{Use: use, Hidden: true, RunE: runContactLabelGet}
		addLabelNameFlags(cmd)
		contactLabelCmd.AddCommand(cmd)
	}
	contactLabelDetailCmd := &cobra.Command{Use: "detail", Hidden: true, RunE: runContactLabelMembers}
	addLabelIDFlags(contactLabelDetailCmd)
	contactLabelCmd.AddCommand(contactLabelDetailCmd)
	contactLabelCmd.AddCommand(&cobra.Command{Use: "list-all", Hidden: true, RunE: runContactLabelList})

	// contact 子树统一错误兜底：任何 flag 解析失败均在尾部追加 "See '<CommandPath> --help' for usage."
	// 与 docker / kubectl / gh 的 UX 一致。unknown subcommand 由 cobra 自带 Did-You-Mean 处理。
	var attachContactHelpHint func(c *cobra.Command)
	attachContactHelpHint = func(c *cobra.Command) {
		c.SetFlagErrorFunc(func(cc *cobra.Command, err error) error {
			// 与 root 级 flagErrorWithSuggestions 保持同款尾部 hint 格式（句号结尾为全树 UX 约定）。
			msg := fmt.Sprintf("%s\nSee '%s --help' for usage.", err.Error(), cc.CommandPath())
			return errors.New(msg)
		})
		for _, sub := range c.Commands() {
			attachContactHelpHint(sub)
		}
	}
	attachContactHelpHint(root)

	return root
}

// parseCSVInts 解析逗号分隔的整数字符串为 []int64 切片，
// 去除空白并过滤无法解析的项。
func parseCSVInts(s string) []int64 {
	parts := strings.Split(s, ",")
	result := make([]int64, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
				result = append(result, n)
			}
		}
	}
	return result
}

func parseCSVIntsStrict(s string) ([]int64, error) {
	parts := strings.Split(s, ",")
	result := make([]int64, 0, len(parts))
	for i, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			return nil, fmt.Errorf("第 %d 项为空", i+1)
		}
		n, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("第 %d 项 %q 不是整数: %w", i+1, trimmed, err)
		}
		result = append(result, n)
	}
	return result, nil
}
