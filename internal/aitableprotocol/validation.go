// Copyright 2026 Alibaba Group
// SPDX-License-Identifier: Apache-2.0

// Package aitableprotocol contains small, stable validations shared by the
// native AI Table commands and their shortcut adapters.
package aitableprotocol

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

const MaxFieldNameUTF16Length = 150

const genericGroupIDFormat = "productCode@idInProduct（productCode 为 conv、cf、cal、team 或 gg，产品内 ID 非空且不含空白字符）。团队须使用 team@<teamId>_<roleCode>，teamId 为正 int64 十进制数字，roleCode 为 1～5 的单个数字"

const RoleMembersDescription = `members 为 JSON array，最多 200 项；每项 id 和 memberType 必须是非空 String。id 按类型填写：用户填 uid（不是 userId），须为只含 ASCII 十进制数字的正 int64 字符串；群填群 id、部门填部门 id、组织填 orgid。虚拟组填完整的 ` + genericGroupIDFormat + `，不可猜测前缀或用冒号替代 @。其他组填对应稳定 ID。memberType 是字符串编码："1"=群 / "2"=用户 / "3"=组织 / "4"=部门 / "5"=虚拟组 / "6"=角色组 / "8"=动态组；不能用 user/conv 或数字 2。memberIdBelongOrgId 可选，类型为 JSON number（Java Long 整数，不加引号）；同文档组织可省略，由服务端回填 docOrgId；跨组织须填成员所属组织 ID。`

var uuidV4Pattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// UTF16Length matches Java String.length and the Notable Core protocol.
func UTF16Length(value string) int {
	return len(utf16.Encode([]rune(value)))
}

// ValidateFieldName applies the public AI Table field-name contract.
func ValidateFieldName(value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("字段名称不能为空")
	}
	if length := UTF16Length(value); length > MaxFieldNameUTF16Length {
		return fmt.Errorf("字段名称最多 %d 个 UTF-16 字符，当前为 %d", MaxFieldNameUTF16Length, length)
	}
	return nil
}

// ValidateClientToken accepts the UUID v4 form used by idempotent record creates.
func ValidateClientToken(value string) error {
	if value == "" {
		return nil
	}
	if !uuidV4Pattern.MatchString(value) {
		return fmt.Errorf("client-token 必须是合法的 UUID v4")
	}
	return nil
}

const CreateCellsHelp = "创建行的 cells 为动态字段映射，每行至少一个字段值非 null。"

const RoleAddPartialHelp = "追加返回 8001 且提示部分写入时，先核对角色成员和文档权限，勿直接重试。"

// ValidateCreateRows checks the entire input before dispatch or chunking.
// Only top-level nulls are absent. Field-specific values and unknown keys
// are interpreted by MCP, and null in an update preserves the original value.
func ValidateCreateRows(records []any, upsert bool) error {
	if len(records) == 0 {
		return fmt.Errorf("--records 必须是非空 JSON 数组")
	}
	for i, raw := range records {
		row, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("--records[%d] 必须是 JSON 对象", i)
		}
		if upsert {
			id, ok := row["recordId"].(string)
			if !ok && row["recordId"] != nil {
				return fmt.Errorf("--records[%d].recordId 必须是字符串", i)
			}
			if strings.TrimSpace(id) != "" {
				continue
			}
			// Read-back aliases must not turn an intended update into a create.
			for _, key := range []string{"id", "record_id"} {
				if alias, ok := row[key].(string); row[key] != nil && (!ok || strings.TrimSpace(alias) != "") {
					return fmt.Errorf("--records[%d].%s 不能标识更新目标，更新请使用 recordId，新增请移除行标识", i, key)
				}
			}
		}
		cells, ok := row["cells"].(map[string]any)
		if !ok {
			return fmt.Errorf("--records[%d].cells 必须是 JSON 对象", i)
		}
		if !HasCreateCellValue(cells, nil) {
			return fmt.Errorf("--records[%d].cells 创建时至少需要一个非 null 字段值", i)
		}
	}
	return nil
}

// HasCreateCellValue checks only the fields that will be sent. A nil set includes all fields.
func HasCreateCellValue(cells map[string]any, included map[string]bool) bool {
	for id, value := range cells {
		if value != nil && (included == nil || included[id]) {
			return true
		}
	}
	return false
}

func positiveDecimalID(value string) bool {
	id, err := strconv.ParseInt(value, 10, 64)
	return err == nil && id > 0 && !strings.HasPrefix(value, "+")
}

// Split only on the first @. Non-team product IDs may themselves contain @.
func validGenericGroupID(id string) bool {
	productCode, idInProduct, _ := strings.Cut(id, "@")
	switch productCode {
	case "team":
		// The document permission service interprets 0 as no role.
		teamID, role, _ := strings.Cut(idInProduct, "_")
		return positiveDecimalID(teamID) && len(role) == 1 && role[0] >= '1' && role[0] <= '5'
	case "conv", "cf", "cal", "gg":
		return idInProduct != "" && strings.IndexFunc(idInProduct, unicode.IsSpace) < 0
	default:
		return false
	}
}

// NormalizeRoleMembers trims member identifiers for both AI Table command surfaces.
func NormalizeRoleMembers(members []any) error {
	if len(members) > 200 {
		return fmt.Errorf("--members 最多 200 项")
	}
	for index, rawMember := range members {
		member, ok := rawMember.(map[string]any)
		id, idOK := member["id"].(string)
		memberType, memberTypeOK := member["memberType"].(string)
		id = strings.TrimSpace(id)
		memberType = strings.TrimSpace(memberType)
		if !ok || !idOK || !memberTypeOK || id == "" || memberType == "" {
			return fmt.Errorf("--members[%d] 必须包含非空 id 和 memberType", index)
		}
		switch memberType {
		case "2":
			if !positiveDecimalID(id) {
				return fmt.Errorf("--members[%d].id 必须是只含 ASCII 十进制数字的正 int64 UID 字符串（memberType=2）", index)
			}
		case "5":
			if !validGenericGroupID(id) {
				return fmt.Errorf("--members[%d].id 必须是完整的虚拟组 ID（memberType=5），格式为 %s", index, genericGroupIDFormat)
			}
		}
		member["id"] = id
		member["memberType"] = memberType
	}
	return nil
}
