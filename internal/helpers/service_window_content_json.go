// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package helpers

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
)

// 服务窗文章的 content 不是 HTML，而是 Web 编辑器（V2）产出的文档 JSON
// 字符串（JSONML 数组）。后端对 content 原样透传、不做 HTML→V2 转换，
// 传 HTML 会让草稿/预览创建成功但端上无法渲染，因此在本地提前拦截。
const (
	// serviceWindowContentSample 是 V2 文档 JSON 的最小样例（与端上落库一致）。
	serviceWindowContentSample = `["root",{},["p",{},["span",{"data-type":"text"},["span",{"data-type":"leaf"},"正文内容"]]]]`

	// serviceWindowContentMaxDepth 限制 JSONML 嵌套深度，避免异常输入深递归。
	serviceWindowContentMaxDepth = 128
)

// serviceWindowValidateV2Content 校验 INLINE 正文是否是 V2 文档 JSON，
// 并返回纯文本字数（供 plainTextLength 使用）。
func serviceWindowValidateV2Content(raw string) (int, error) {
	body := strings.TrimSpace(raw)
	if body == "" {
		return 0, apperrors.NewValidation("INLINE 正文不能为空")
	}
	if strings.HasPrefix(body, "<") {
		return 0, apperrors.NewValidation(
			"--content 必须是 V2 文档 JSON（与 Web 编辑器一致），不能传 HTML；最小样例：" + serviceWindowContentSample)
	}
	var node any
	if err := json.Unmarshal([]byte(body), &node); err != nil {
		return 0, apperrors.NewValidation(
			"--content 不是合法 JSON，需传 V2 文档 JSON 字符串；最小样例：" + serviceWindowContentSample)
	}
	list, ok := node.([]any)
	if !ok || len(list) == 0 {
		return 0, apperrors.NewValidation(
			"--content 必须是 JSONML 数组，形如：" + serviceWindowContentSample)
	}
	if tag, ok := list[0].(string); !ok || tag != "root" {
		return 0, apperrors.NewValidation(
			"--content 的 JSON 根节点必须是 \"root\"，形如：" + serviceWindowContentSample)
	}
	var text strings.Builder
	if err := serviceWindowCollectContentText(list, 0, &text); err != nil {
		return 0, err
	}
	return utf8.RuneCountInString(text.String()), nil
}

// serviceWindowCollectContentText 递归收集 JSONML 节点里的文本叶子。
// 节点形如 [tag, attrs?, child...]：首元素是标签名，第二元素为对象时是
// 属性（不参与字数统计），其余元素是字符串叶子或子节点数组。
func serviceWindowCollectContentText(node any, depth int, text *strings.Builder) error {
	if depth > serviceWindowContentMaxDepth {
		return apperrors.NewValidation("--content 的 JSONML 嵌套过深，请检查正文结构")
	}
	switch value := node.(type) {
	case string:
		text.WriteString(value)
		return nil
	case []any:
		if len(value) == 0 {
			return apperrors.NewValidation("--content 的 JSONML 节点不能是空数组")
		}
		if _, ok := value[0].(string); !ok {
			return apperrors.NewValidation("--content 的 JSONML 节点首元素必须是标签名，形如：" + serviceWindowContentSample)
		}
		start := 1
		if len(value) > 1 {
			if _, isAttrs := value[1].(map[string]any); isAttrs {
				start = 2
			}
		}
		for _, child := range value[start:] {
			switch child.(type) {
			case string, []any:
				if err := serviceWindowCollectContentText(child, depth+1, text); err != nil {
					return err
				}
			default:
				return apperrors.NewValidation("--content 的 JSONML 子节点只能是字符串或数组，形如：" + serviceWindowContentSample)
			}
		}
		return nil
	default:
		return apperrors.NewValidation("--content 的 JSONML 节点结构不合法，形如：" + serviceWindowContentSample)
	}
}

// serviceWindowApplyPlainTextLength 在未显式传 --plain-text-length 时，按
// V2 文档 JSON 的纯文本字数补齐 plainTextLength（后端不自算，缺省落 0）。
func serviceWindowApplyPlainTextLength(content map[string]any) {
	if _, ok := content["plainTextLength"]; ok {
		return
	}
	if source, _ := content["contentSource"].(string); source != "INLINE" {
		return
	}
	body, _ := content["content"].(string)
	if strings.TrimSpace(body) == "" {
		return
	}
	length, err := serviceWindowValidateV2Content(body)
	if err != nil || length == 0 {
		return
	}
	content["plainTextLength"] = length
}
