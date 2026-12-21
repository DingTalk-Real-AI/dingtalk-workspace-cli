// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package helpers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// agyBoundedBuffer caps captured subprocess output without embedding
// bytes.Buffer, so io.Copy inside os/exec cannot bypass Write via ReadFrom.
type agyBoundedBuffer struct {
	buf   []byte
	limit int
}

func (b *agyBoundedBuffer) Write(p []byte) (int, error) {
	remain := b.limit - len(b.buf)
	if remain > 0 {
		if len(p) <= remain {
			b.buf = append(b.buf, p...)
		} else {
			b.buf = append(b.buf, p[:remain]...)
		}
	}
	return len(p), nil
}

func (b *agyBoundedBuffer) String() string {
	return string(b.buf)
}

type agyStreamEnvelope struct {
	Event          string            `json:"event"`
	ConversationID string            `json:"conversation_id"`
	StepUpdate     *agyStepUpdate    `json:"step_update"`
	Result         *agyResultPayload `json:"result"`
}

type agyStepUpdate struct {
	ConversationID string          `json:"conversation_id"`
	StepIndex      int             `json:"step_index"`
	State          string          `json:"state"`
	StepType       string          `json:"step_type"`
	TextDelta      string          `json:"text_delta"`
	ToolName       string          `json:"tool_name"`
	ToolInfo       *agyToolInfo    `json:"tool_info"`
	SubagentInfo   json.RawMessage `json:"subagent_info"`
}

type agyToolInfo struct {
	Name  string          `json:"name"`
	Error json.RawMessage `json:"error"`
}

type agyDeniedAction struct {
	Action string `json:"action"`
}

type agyResultPayload struct {
	ConversationID string            `json:"conversation_id"`
	Status         string            `json:"status"`
	Response       string            `json:"response"`
	Error          string            `json:"error"`
	DeniedActions  []agyDeniedAction `json:"denied_actions"`
}

func agyHasJSONValue(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// agyToolLabelName maps native Antigravity CLI tool/action names onto the
// canonical keys recognized by publicAgentToolLabel. Unknown names map to ""
// so public progress and permission-denied hints never echo raw tool/MCP names.
func agyToolLabelName(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	if base, _, ok := strings.Cut(lower, "("); ok {
		lower = strings.TrimSpace(base)
	}
	if lower == "" {
		return ""
	}
	if strings.HasPrefix(lower, "mcp__") || strings.HasPrefix(lower, "mcp_") || lower == "mcp" {
		return "mcp__agy"
	}
	if strings.HasPrefix(lower, "browser_") {
		return "web_search"
	}
	switch lower {
	case "call_mcp_tool", "list_resources", "read_resource":
		return "mcp__agy"
	case "view_file", "view_file_outline", "view_code_item", "read_file", "read", "readfile":
		return "read_file"
	case "write_to_file", "replace_file_content", "multi_replace_file_content", "sed_file", "notebook_edit", "write_file", "edit_file", "write", "edit":
		return "write_file"
	case "find_by_name", "grep_search", "list_dir", "glob", "grep", "search":
		return "grep"
	case "search_web", "read_url_content", "read_url", "execute_url", "web_search", "web_fetch":
		return "web_search"
	case "invoke_subagent", "define_subagent", "manage_subagents", "run_workflow", "agent", "task":
		return "agent"
	case "run_command", "command_status", "send_command_input", "notebook_execution", "command", "bash", "shell", "terminal":
		return "run_command"
	default:
		return ""
	}
}

func sanitizeAgyDeniedActions(actions []agyDeniedAction) []string {
	if len(actions) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(actions))
	labels := make([]string, 0, len(actions))
	for _, d := range actions {
		label := publicAgentToolLabel(agyToolLabelName(d.Action))
		if _, ok := seen[label]; ok {
			continue
		}
		seen[label] = struct{}{}
		labels = append(labels, label)
	}
	return labels
}

func isAgyToolPermissionDenied(raw json.RawMessage) bool {
	if !agyHasJSONValue(raw) {
		return false
	}
	var errObj struct {
		Message string `json:"message"`
	}
	msg := string(raw)
	if json.Unmarshal(raw, &errObj) == nil && errObj.Message != "" {
		msg = errObj.Message
	}
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "permission check failed") ||
		strings.Contains(lower, "permission denied")
}

func isAgyConversationNotFound(raw, expectedID string) bool {
	id := strings.ToLower(strings.TrimSpace(expectedID))
	lower := strings.ToLower(strings.TrimSpace(raw))
	if id == "" || lower == "" {
		return false
	}
	return strings.Contains(lower, fmt.Sprintf("conversation %q not found", id))
}

func isAgyIncompatibleMessage(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.Contains(lower, "unknown command") ||
		strings.Contains(lower, "unknown flag") ||
		strings.Contains(lower, "flag provided but not defined")
}

var agyHTTPStatusRe = regexp.MustCompile(`\b(?:http(?:\s+status)?|status(?:\s+code)?|api\s+error:?)\s*[:=]?\s*([45]\d{2})\b`)

func agyBackendFailure(raw string) error {
	if err := runnerBackendFailure(raw); err != errRunnerBackend {
		return err
	}
	if m := agyHTTPStatusRe.FindStringSubmatch(strings.ToLower(raw)); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 400 && n <= 599 {
			return runnerBackendStatus(n)
		}
	}
	return errRunnerBackend
}

func classifyAgyResultError(raw string) *agyTurnError {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "invalid model selection") ||
		strings.Contains(lower, "unknown model") ||
		strings.Contains(lower, "invalid model") ||
		strings.Contains(lower, "unsupported model") ||
		strings.Contains(lower, "invalid effort"):
		return &agyTurnError{Code: agyCodeInvalidModel}
	case strings.Contains(lower, "not logged in") ||
		strings.Contains(lower, "authentication required") ||
		strings.Contains(lower, "unauthenticated") ||
		strings.Contains(lower, "please run agy login") ||
		strings.Contains(lower, "login required") ||
		strings.Contains(lower, "invalid api key") ||
		strings.Contains(lower, "api key not valid"):
		return &agyTurnError{Code: agyCodeAuthRequired}
	case isAgyIncompatibleMessage(raw):
		return &agyTurnError{Code: agyCodeIncompatible}
	case agentReplyIsError(raw) ||
		agyHTTPStatusRe.MatchString(lower) ||
		strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "quota exceeded") ||
		strings.Contains(lower, "resource_exhausted") ||
		strings.Contains(lower, "service unavailable") ||
		strings.Contains(lower, "bad gateway") ||
		strings.Contains(lower, "gateway timeout") ||
		strings.Contains(lower, "internal server error") ||
		strings.Contains(lower, "too many requests"):
		return &agyTurnError{Code: agyCodeBackendError, Cause: agyBackendFailure(raw)}
	default:
		return &agyTurnError{Code: agyCodeTurnFailed}
	}
}

type agyStreamParser struct {
	expectedID      string
	strictAsk       bool
	convConfirmed   bool
	emit            func(agentProgress)
	tools           *agentToolProgress
	acc             strings.Builder
	lastTextStepIdx int
	initConvID      string
	resultConvID    string
	result          *agyResultPayload
	deniedActions   []agyDeniedAction
	deniedBlocked   bool
	sawResult       bool
	sawOutput       bool
	drifted         bool
}

func newAgyStreamParser(expectedID string, strictAsk bool, emit func(agentProgress), tools *agentToolProgress) *agyStreamParser {
	trimmed := strings.TrimSpace(expectedID)
	return &agyStreamParser{
		expectedID:      trimmed,
		strictAsk:       strictAsk,
		convConfirmed:   trimmed == "",
		emit:            emit,
		tools:           tools,
		lastTextStepIdx: -1,
	}
}

func (p *agyStreamParser) checkDrift(convID string) bool {
	convID = strings.TrimSpace(convID)
	if p.expectedID != "" && convID != "" && convID != p.expectedID {
		p.drifted = true
	}
	return p.drifted
}

func (p *agyStreamParser) handleLine(line string) (isTerminal bool) {
	if p.sawResult {
		return false
	}
	line = strings.TrimSpace(line)
	if line == "" || !strings.HasPrefix(line, "{") {
		return false
	}
	var env agyStreamEnvelope
	if json.Unmarshal([]byte(line), &env) != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(env.Event)) {
	case "init":
		convID := strings.TrimSpace(env.ConversationID)
		if p.checkDrift(convID) {
			return false
		}
		if convID != "" {
			p.initConvID = convID
			if p.expectedID != "" && convID == p.expectedID {
				p.convConfirmed = true
			}
		}
	case "step_update":
		su := env.StepUpdate
		if su == nil || agyHasJSONValue(su.SubagentInfo) {
			return false
		}
		convID := strings.TrimSpace(su.ConversationID)
		if convID == "" {
			convID = strings.TrimSpace(env.ConversationID)
		}
		if p.checkDrift(convID) {
			return false
		}
		if p.expectedID != "" && convID == p.expectedID {
			p.convConfirmed = true
		}
		switch strings.ToLower(strings.TrimSpace(su.StepType)) {
		case "agent_response":
			if p.deniedBlocked || su.TextDelta == "" {
				return false
			}
			if p.lastTextStepIdx >= 0 && su.StepIndex != p.lastTextStepIdx && p.acc.Len() > 0 {
				cur := p.acc.String()
				if !strings.HasSuffix(cur, "\n\n") {
					if strings.HasSuffix(cur, "\n") {
						p.acc.WriteByte('\n')
					} else {
						p.acc.WriteString("\n\n")
					}
				}
			}
			p.lastTextStepIdx = su.StepIndex
			p.acc.WriteString(su.TextDelta)
			p.sawOutput = true
			if p.convConfirmed && p.emit != nil {
				p.emit(agentProgress{Kind: "answer", Text: publicProgressPreview(p.acc.String())})
			}
		case "tool":
			name := strings.TrimSpace(su.ToolName)
			if name == "" && su.ToolInfo != nil {
				name = strings.TrimSpace(su.ToolInfo.Name)
			}
			var status string
			state := strings.ToUpper(strings.TrimSpace(su.State))
			switch state {
			case "ACTIVE":
				status = "running"
			case "DONE":
				status = "completed"
				if su.ToolInfo != nil && agyHasJSONValue(su.ToolInfo.Error) {
					status = "failed"
				}
			case "ERROR":
				status = "failed"
			default:
				return false
			}
			p.sawOutput = true
			if status == "failed" && p.strictAsk && su.ToolInfo != nil && isAgyToolPermissionDenied(su.ToolInfo.Error) {
				p.deniedBlocked = true
				p.deniedActions = append(p.deniedActions, agyDeniedAction{Action: name})
				if p.convConfirmed && p.tools != nil {
					p.tools.finish("failed")
				}
				return false
			}
			if p.deniedBlocked {
				return false
			}
			if p.convConfirmed && p.tools != nil {
				p.tools.update(fmt.Sprintf("step-%d", su.StepIndex), agyToolLabelName(name), status)
			}
		}
	case "result":
		if env.Result == nil {
			return false
		}
		res := *env.Result
		resConvID := strings.TrimSpace(res.ConversationID)
		if resConvID == "" {
			resConvID = strings.TrimSpace(env.ConversationID)
		}
		p.checkDrift(resConvID)
		p.sawResult = true
		p.result = &res
		p.resultConvID = resConvID
		return true
	}
	return false
}
