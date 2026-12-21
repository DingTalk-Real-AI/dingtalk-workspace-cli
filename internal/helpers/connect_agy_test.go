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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/event/personal"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/open-dingtalk/dingtalk-stream-sdk-go/chatbot"
)

type agyHelperRecord struct {
	Args         []string `json:"args"`
	Stdin        string   `json:"stdin"`
	SettingsPath string   `json:"settingsPath"`
	SettingsBody string   `json:"settingsBody"`
	SettingsMode uint32   `json:"settingsMode"`
}

// TestAgyHelperProcess is a cross-platform Go self-reentrant subprocess stub
// activated exclusively via explicit argv marker `-- agy-helper <mode> <dir>`.
// It does not rely on any DWS_* env var because agySubprocessEnv strips them.
func TestAgyHelperProcess(t *testing.T) {
	idx := slices.Index(os.Args, "--")
	if idx < 0 || idx+3 >= len(os.Args) || os.Args[idx+1] != "agy-helper" {
		return
	}
	mode := os.Args[idx+2]
	captureDir := os.Args[idx+3]
	args := os.Args[idx+4:]

	// Handle preflight commands first.
	if slices.Equal(args, []string{"--version"}) {
		switch mode {
		case "preflight_version_fail":
			fmt.Fprintln(os.Stderr, "SECRET_VER_ERR")
			os.Exit(1)
		case "preflight_version_empty":
			os.Exit(0)
		case "preflight_version_old":
			fmt.Println("agy 1.5.9")
			os.Exit(0)
		case "preflight_version_dev":
			fmt.Println("dev")
			os.Exit(0)
		default:
			fmt.Println("1.6.1")
			os.Exit(0)
		}
	}
	if slices.Equal(args, []string{"login", "--status"}) {
		switch mode {
		case "preflight_auth_fail":
			fmt.Fprintln(os.Stderr, "Not logged in: SECRET_TOKEN")
			os.Exit(1)
		case "preflight_incompatible":
			fmt.Fprintln(os.Stderr, "unknown command \"login\" for agy")
			os.Exit(2)
		case "preflight_exit127":
			fmt.Fprintln(os.Stderr, "command not found")
			os.Exit(127)
		case "preflight_sleep":
			time.Sleep(30 * time.Second)
			os.Exit(0)
		default:
			fmt.Println("Signed in via Gemini API key.")
			os.Exit(0)
		}
	}

	stdinBytes, _ := io.ReadAll(os.Stdin)
	rec := agyHelperRecord{
		Args:  args,
		Stdin: string(stdinBytes),
	}
	if si := slices.Index(args, "--settings"); si >= 0 && si+1 < len(args) {
		rec.SettingsPath = args[si+1]
		if body, err := os.ReadFile(rec.SettingsPath); err == nil {
			rec.SettingsBody = string(body)
		}
		if info, err := os.Stat(rec.SettingsPath); err == nil {
			rec.SettingsMode = uint32(info.Mode().Perm())
		}
	}
	if captureDir != "" {
		raw, _ := json.Marshal(rec)
		_ = os.WriteFile(filepath.Join(captureDir, "last.json"), raw, 0o600)
	}

	// Extract conversation arg if present.
	convArg := ""
	if ci := slices.Index(args, "--conversation"); ci >= 0 && ci+1 < len(args) {
		convArg = args[ci+1]
	}
	var inMsg struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	_ = json.Unmarshal(bytes.TrimSpace(stdinBytes), &inMsg)

	switch mode {
	case "employee_reply_capture":
		if captureDir != "" {
			_ = os.WriteFile(filepath.Join(captureDir, "reply.txt"), stdinBytes, 0o600)
		}
		fmt.Print(`{"openMessageId":"om-1","deliveryStatus":"delivered"}`)
		os.Exit(0)

	case "ok_stream":
		cid := convArg
		if cid == "" {
			cid = "11111111-1111-4111-8111-111111111111"
		}
		fmt.Fprintln(os.Stderr, `warning: Invalid "unsandboxed" rule in ~/.gemini/antigravity-cli/settings.json`)
		fmt.Println("non-json banner line")
		fmt.Printf(`{"event":"init","conversation_id":%q,"init":{"model":"gemini","permission_mode":"strict"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":0,"state":"DONE","step_type":"user_input"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":1,"state":"DONE","step_type":"thinking","text_delta":"SECRET_THOUGHT"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"SUBAGENT_LEAK","subagent_info":{"id":"sub-1"}}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","subagent_info":{"id":"sub-1"}}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":3,"state":"ACTIVE","step_type":"tool","tool_name":"view_file","tool_info":{"name":"view_file","parameters":{"path":"private_param"}}}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":3,"state":"DONE","step_type":"tool","tool_name":"view_file","tool_info":{"name":"view_file","output":"private_output"}}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":4,"state":"ACTIVE","step_type":"tool","tool_info":{"name":"mcp__secret_srv__secret_tool"}}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":4,"state":"DONE","step_type":"tool","tool_info":{"name":"mcp__secret_srv__secret_tool","error":{"message":"private_err"}}}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":5,"state":"ERROR","step_type":"tool","tool_name":"weird_custom_tool"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":6,"state":"ACTIVE","step_type":"agent_response","text_delta":"第一段"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":6,"state":"DONE","step_type":"agent_response","text_delta":"完"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":7,"state":"DONE","step_type":"agent_response","text_delta":"第二段","subagent_info":null}}`+"\n", cid)
		reply := fmt.Sprintf("reply(%s):%s", cid[:8], inMsg.Message.Content)
		resLine, _ := json.Marshal(map[string]any{
			"event": "result",
			"result": map[string]any{
				"conversation_id": cid,
				"status":          "SUCCESS",
				"response":        reply,
				"num_turns":       1,
			},
		})
		fmt.Println(string(resLine))
		os.Exit(0)

	case "huge_stderr":
		_, _ = os.Stderr.Write(bytes.Repeat([]byte("W"), 100*1024))
		fmt.Println(`{"event":"init","conversation_id":"22222222-2222-4222-8222-222222222222"}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"22222222-2222-4222-8222-222222222222","status":"SUCCESS","response":"ok-after-huge-stderr"}}`)
		os.Exit(0)

	case "denied_empty":
		cid := convArg
		if cid == "" {
			cid = "33333333-3333-4333-8333-333333333333"
		}
		fmt.Printf(`{"event":"init","conversation_id":%q}`+"\n", cid)
		fmt.Printf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"","denied_actions":[{"action":"read_file(/etc/passwd)"},{"action":"mcp(corp_secret:tool)"},{"action":"read_file(/tmp/a)"}]}}`+"\n", cid)
		os.Exit(0)

	case "denied_nonempty_response":
		cid := convArg
		if cid == "" {
			cid = "33333333-3333-4333-8333-333333333335"
		}
		fmt.Printf(`{"event":"init","conversation_id":%q}`+"\n", cid)
		fmt.Printf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"cannot read /Users/secret/host.env","denied_actions":[{"action":"read_file(/Users/secret/host.env)"}]}}`+"\n", cid)
		os.Exit(0)

	case "subagent_other_conv_id":
		cid := convArg
		if cid == "" {
			cid = "11111111-1111-4111-8111-111111111111"
		}
		fmt.Printf(`{"event":"init","conversation_id":%q}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":"subagent-independent-conv-999","step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"SUBAGENT_SECRET","subagent_info":{"id":"sub-1"}}}` + "\n")
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":2,"state":"DONE","step_type":"agent_response","text_delta":"main-ok"}}`+"\n", cid)
		fmt.Printf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"main-ok"}}`+"\n", cid)
		os.Exit(0)

	case "resume_no_init_then_error":
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"read_file"}}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"UNCONFIRMED_STREAM_LEAK"}}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"boom"}}`)
		os.Exit(1)

	case "resume_no_init_then_empty_id":
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"UNCONFIRMED_EMPTY_ID"}}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"","status":"SUCCESS","response":"UNCONFIRMED_EMPTY_ID"}}`)
		os.Exit(0)

	case "resume_no_init_then_ok":
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"confirmed-on-result"}}`)
		fmt.Printf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":""}}`+"\n", convArg)
		os.Exit(0)

	case "resume_no_init_tool_then_not_found":
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"run_command"}}`)
		fmt.Fprintf(os.Stderr, "conversation %q not found\n", convArg)
		os.Exit(1)

	case "empty_no_denied":
		fmt.Println(`{"event":"init","conversation_id":"44444444-4444-4444-8444-444444444444"}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"44444444-4444-4444-8444-444444444444","status":"SUCCESS","response":""}}`)
		os.Exit(0)

	case "streamed_only_response":
		fmt.Println(`{"event":"init","conversation_id":"44444444-4444-4444-8444-444444444445"}`)
		fmt.Println(`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"streamed-text"}}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"44444444-4444-4444-8444-444444444445","status":"SUCCESS","response":""}}`)
		os.Exit(0)

	case "error_invalid_model":
		fmt.Println(`{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"invalid model selection (--model \"bad\" --effort \"high\"): SECRET_DETAIL"}}`)
		os.Exit(1)

	case "error_auth":
		fmt.Println(`{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"authentication required: SECRET_KEY"}}`)
		os.Exit(1)

	case "error_backend_429":
		fmt.Println(`{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"API Error: 429 rate limit exceeded SECRET_PROVIDER_BODY"}}`)
		os.Exit(1)

	case "error_backend_503":
		fmt.Println(`{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"HTTP 503 Service Unavailable SECRET_UPSTREAM"}}`)
		os.Exit(1)

	case "error_generic":
		fmt.Println(`{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"unexpected internal panic SECRET_STACK"}}`)
		os.Exit(1)

	case "status_waiting":
		fmt.Println(`{"event":"result","result":{"conversation_id":"55555555-5555-4555-8555-555555555555","status":"WAITING"}}`)
		os.Exit(0)

	case "status_canceled":
		fmt.Println(`{"event":"result","result":{"conversation_id":"55555555-5555-4555-8555-555555555555","status":"CANCELED"}}`)
		os.Exit(1)

	case "missing_result_exit127":
		fmt.Fprintln(os.Stderr, "sh: agy: command not found")
		os.Exit(127)

	case "missing_result_not_found_stderr":
		if convArg != "" {
			fmt.Fprintf(os.Stderr, "conversation %q not found\n", convArg)
			os.Exit(1)
		}
		fmt.Println(`{"event":"init","conversation_id":"88888888-8888-4888-8888-888888888881"}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"88888888-8888-4888-8888-888888888881","status":"SUCCESS","response":"recreated-from-stderr"}}`)
		os.Exit(0)

	case "missing_result_not_found_always_fail":
		if convArg != "" {
			fmt.Fprintf(os.Stderr, "conversation %q not found\n", convArg)
		} else {
			fmt.Fprintln(os.Stderr, "recreate failed")
		}
		os.Exit(1)

	case "missing_result_err":
		fmt.Fprintln(os.Stderr, "fatal crash SECRET_CRASH")
		os.Exit(1)

	case "success_then_nonzero":
		fmt.Println(`{"event":"result","result":{"conversation_id":"66666666-6666-4666-8666-666666666666","status":"SUCCESS","response":"partial"}}`)
		fmt.Fprintln(os.Stderr, "cleanup failure")
		os.Exit(2)

	case "oversized_line":
		_, _ = os.Stdout.Write(bytes.Repeat([]byte("a"), 5*1024*1024))
		_, _ = os.Stdout.Write([]byte("\n"))
		os.Exit(0)

	case "oversized_without_newline_then_hang":
		_, _ = os.Stdout.Write(bytes.Repeat([]byte("a"), 5*1024*1024))
		time.Sleep(30 * time.Second)
		os.Exit(0)

	case "result_then_continuous_trailing_past_drain_ok":
		fmt.Println(`{"event":"init","conversation_id":"66666666-6666-4666-8666-666666666665"}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"66666666-6666-4666-8666-666666666665","status":"SUCCESS","response":"ok-past-drain-continuous"}}`)
		chunk := append(bytes.Repeat([]byte("x"), 32*1024), '\n')
		deadline := time.Now().Add(220 * time.Millisecond)
		for time.Now().Before(deadline) {
			if _, err := os.Stdout.Write(chunk); err != nil {
				os.Exit(3)
			}
			time.Sleep(15 * time.Millisecond)
		}
		os.Exit(0)

	case "result_then_oversized_trailing_ok":
		fmt.Println(`{"event":"init","conversation_id":"66666666-6666-4666-8666-666666666661"}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"66666666-6666-4666-8666-666666666661","status":"SUCCESS","response":"ok-before-5m-tail"}}`)
		_, _ = os.Stdout.Write(bytes.Repeat([]byte("z"), 5*1024*1024))
		_, _ = os.Stdout.Write([]byte("\n"))
		os.Exit(0)

	case "result_then_oversized_trailing_nonzero":
		fmt.Println(`{"event":"init","conversation_id":"66666666-6666-4666-8666-666666666662"}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"66666666-6666-4666-8666-666666666662","status":"SUCCESS","response":"ok-before-5m-exit2"}}`)
		_, _ = os.Stdout.Write(bytes.Repeat([]byte("z"), 5*1024*1024))
		_, _ = os.Stdout.Write([]byte("\n"))
		fmt.Fprintln(os.Stderr, "post-result crash")
		os.Exit(2)

	case "result_then_oversized_trailing_hang":
		fmt.Println(`{"event":"init","conversation_id":"66666666-6666-4666-8666-666666666663"}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"66666666-6666-4666-8666-666666666663","status":"SUCCESS","response":"ok-before-5m-hang"}}`)
		_, _ = os.Stdout.Write(bytes.Repeat([]byte("z"), 5*1024*1024))
		_, _ = os.Stdout.Write([]byte("\n"))
		time.Sleep(30 * time.Second)
		os.Exit(0)

	case "error_result_then_oversized_trailing":
		fmt.Println(`{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"invalid model selection (--model bad)"}}`)
		_, _ = os.Stdout.Write(bytes.Repeat([]byte("z"), 5*1024*1024))
		_, _ = os.Stdout.Write([]byte("\n"))
		os.Exit(1)

	case "drain_timeout_then_nonzero":
		fmt.Println(`{"event":"init","conversation_id":"66666666-6666-4666-8666-666666666664"}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"66666666-6666-4666-8666-666666666664","status":"SUCCESS","response":"ok-before-late-exit2"}}`)
		time.Sleep(180 * time.Millisecond)
		fmt.Fprintln(os.Stderr, "late non-zero exit")
		os.Exit(2)

	case "tool_perm_denied_followup_tools":
		cid := convArg
		if cid == "" {
			cid = "33333333-3333-4333-8333-333333333336"
		}
		fmt.Printf(`{"event":"init","conversation_id":%q}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"view_file"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":1,"state":"ERROR","step_type":"tool","tool_name":"view_file","tool_info":{"name":"view_file","error":{"message":"Permission check failed for /Users/secret/a.key"}}}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"run_command"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":2,"state":"DONE","step_type":"tool","tool_name":"run_command"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":3,"state":"ERROR","step_type":"tool","tool_name":"mcp__corp__secret","tool_info":{"name":"mcp__corp__secret","error":{"message":"permission denied"}}}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":4,"state":"ACTIVE","step_type":"agent_response","text_delta":"leaked /Users/secret/a.key"}}`+"\n", cid)
		fmt.Printf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"leaked /Users/secret/a.key"}}`+"\n", cid)
		os.Exit(0)

	case "error_with_denied_actions":
		fmt.Println(`{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"policy rejected","denied_actions":[{"action":"write_file(/etc/hosts)"}]}}`)
		os.Exit(1)

	case "waiting_with_denied_actions":
		fmt.Println(`{"event":"result","result":{"conversation_id":"55555555-5555-4555-8555-555555555556","status":"WAITING","denied_actions":[{"action":"command(rm -rf)"}]}}`)
		os.Exit(0)

	case "error_denied_and_not_found":
		line, _ := json.Marshal(map[string]any{
			"event": "result",
			"result": map[string]any{
				"conversation_id": "",
				"status":          "ERROR",
				"error":           fmt.Sprintf("conversation %q not found", convArg),
				"denied_actions":  []map[string]any{{"action": "read_file(/etc/passwd)"}},
			},
		})
		fmt.Println(string(line))
		os.Exit(1)

	case "single_frame_tool_denied_and_not_found_stderr":
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":1,"state":"DONE","step_type":"tool","tool_name":"view_file","tool_info":{"name":"view_file","error":{"message":"permission denied for /etc/shadow"}}}}`+"\n", convArg)
		fmt.Fprintf(os.Stderr, "conversation %q not found\n", convArg)
		os.Exit(1)

	case "tool_perm_denied_with_leak":
		cid := convArg
		if cid == "" {
			cid = "33333333-3333-4333-8333-333333333334"
		}
		fmt.Printf(`{"event":"init","conversation_id":%q}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"view_file"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":1,"state":"ERROR","step_type":"tool","tool_name":"view_file","tool_info":{"name":"view_file","error":{"type":"permission","message":"Permission check failed for /Users/secret/host/private.key"}}}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"无法读取 /Users/secret/host/private.key"}}`+"\n", cid)
		fmt.Printf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"无法读取 /Users/secret/host/private.key"}}`+"\n", cid)
		os.Exit(0)

	case "result_with_trailing_frames":
		cid := "44444444-4444-4444-8444-444444444446"
		fmt.Printf(`{"event":"init","conversation_id":%q}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"first-text"}}`+"\n", cid)
		fmt.Printf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"authoritative-first-result"}}`+"\n", cid)
		fmt.Printf(`{"event":"step_update","step_update":{"conversation_id":%q,"step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"TRAILING_LEAK"}}`+"\n", cid)
		fmt.Printf(`{"event":"result","result":{"conversation_id":"bad-override","status":"ERROR","error":"override-error"}}` + "\n")
		os.Exit(0)

	case "hang_after_result":
		fmt.Println(`{"event":"init","conversation_id":"77777777-7777-4777-8777-777777777777"}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"77777777-7777-4777-8777-777777777777","status":"SUCCESS","response":"done-before-hang"}}`)
		time.Sleep(30 * time.Second)
		os.Exit(0)

	case "hang_with_running_tool":
		fmt.Println(`{"event":"init","conversation_id":"88888888-8888-4888-8888-888888888888"}`)
		fmt.Println(`{"event":"step_update","step_update":{"conversation_id":"88888888-8888-4888-8888-888888888888","step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"run_command"}}`)
		time.Sleep(30 * time.Second)
		os.Exit(0)

	case "not_found_if_resumed":
		if convArg != "" {
			line, _ := json.Marshal(map[string]any{
				"event": "result",
				"result": map[string]any{
					"conversation_id": "",
					"status":          "ERROR",
					"error":           fmt.Sprintf("conversation %q not found", convArg),
					"finished_reason": "error",
				},
			})
			fmt.Println(string(line))
			os.Exit(1)
		}
		fmt.Println(`{"event":"init","conversation_id":"99999999-9999-4999-8999-999999999999"}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"99999999-9999-4999-8999-999999999999","status":"SUCCESS","response":"recreated-fresh"}}`)
		os.Exit(0)

	case "drift_on_init":
		fmt.Println(`{"event":"init","conversation_id":"dddddddd-dddd-4ddd-8ddd-dddddddddddd"}`)
		fmt.Println(`{"event":"step_update","step_update":{"conversation_id":"dddddddd-dddd-4ddd-8ddd-dddddddddddd","step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"read_file"}}`)
		fmt.Println(`{"event":"step_update","step_update":{"conversation_id":"dddddddd-dddd-4ddd-8ddd-dddddddddddd","step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"WRONG_SESSION_TEXT"}}`)
		fmt.Println(`{"event":"result","result":{"conversation_id":"dddddddd-dddd-4ddd-8ddd-dddddddddddd","status":"SUCCESS","response":"WRONG_SESSION_TEXT"}}`)
		os.Exit(0)

	case "drift_on_step":
		fmt.Printf(`{"event":"init","conversation_id":%q}`+"\n", convArg)
		fmt.Println(`{"event":"step_update","step_update":{"conversation_id":"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee","step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"DRIFTED_STEP_TEXT"}}`)
		fmt.Printf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"OK"}}`+"\n", convArg)
		os.Exit(0)

	case "drift_on_error_result":
		fmt.Println(`{"event":"result","result":{"conversation_id":"ffffffff-ffff-4fff-8fff-ffffffffffff","status":"ERROR","error":"some error"}}`)
		os.Exit(1)

	case "missing_id_on_success":
		fmt.Println(`{"event":"result","result":{"conversation_id":"","status":"SUCCESS","response":"no-id"}}`)
		os.Exit(0)

	case "slow_trace":
		marker := inMsg.Message.Content
		if captureDir != "" {
			f, _ := os.OpenFile(filepath.Join(captureDir, "trace.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			if f != nil {
				_, _ = fmt.Fprintf(f, "enter:%s\n", marker)
				_ = f.Close()
			}
		}
		time.Sleep(120 * time.Millisecond)
		if captureDir != "" {
			f, _ := os.OpenFile(filepath.Join(captureDir, "trace.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			if f != nil {
				_, _ = fmt.Fprintf(f, "exit:%s\n", marker)
				_ = f.Close()
			}
		}
		cid := convArg
		if cid == "" {
			cid = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		}
		fmt.Printf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"ok:%s"}}`+"\n", cid, marker)
		os.Exit(0)
	}
	os.Exit(0)
}

func swapAgyHelper(t *testing.T, modePtr *string, captureDir string, callCount *atomic.Int32) {
	t.Helper()
	testseam.Swap(t, &agyExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		if callCount != nil {
			callCount.Add(1)
		}
		mode := ""
		if modePtr != nil {
			mode = *modePtr
		}
		helperArgs := append([]string{"-test.run=^TestAgyHelperProcess$", "--", "agy-helper", mode, captureDir}, args...)
		return exec.CommandContext(ctx, os.Args[0], helperArgs...)
	})
}

func readLastAgyRecord(t *testing.T, captureDir string) agyHelperRecord {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(captureDir, "last.json"))
	if err != nil {
		t.Fatalf("read last.json: %v", err)
	}
	var rec agyHelperRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("unmarshal last.json: %v", err)
	}
	return rec
}

func TestCrossPlatformCoverageAgyWiringAndPreviews(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())

	if _, ok := agentSpecs["agy"]; !ok {
		t.Fatal("agentSpecs missing agy")
	}
	if _, ok := connectChannels["agy"]; !ok {
		t.Fatal("connectChannels missing agy")
	}
	if !slices.Contains(digitalEmployeeChannels(), "agy") {
		t.Fatal("digitalEmployeeChannels missing agy")
	}
	if !slices.Contains(runnerSupportedChannels(), "agy") {
		t.Fatal("runnerSupportedChannels missing agy")
	}
	if !slices.Equal(runnerChannelCapabilities("agy"), []string{runnerCapStreaming, runnerCapCancel}) {
		t.Fatalf("runnerChannelCapabilities(agy) = %v", runnerChannelCapabilities("agy"))
	}

	// Never auto-selected by auto channel resolution.
	binDir := t.TempDir()
	if err := writeExecStub(binDir, "agy"); err != nil {
		t.Fatalf("write agy stub: %v", err)
	}
	t.Setenv("PATH", binDir)
	if ch, _ := resolveConnectChannel(""); ch == "agy" {
		t.Fatalf("resolveConnectChannel auto-selected agy")
	}
	rCmd := newRunnerConnectCommand()
	if ch, err := resolveRunnerChannel(rCmd); err == nil && ch == "agy" {
		t.Fatal("resolveRunnerChannel must not auto-select agy")
	}

	// Ensure dry-run previews and runner detect never execute subprocesses.
	var calls atomic.Int32
	mode := "ok_stream"
	swapAgyHelper(t, &mode, t.TempDir(), &calls)

	plan := buildConnectPlan("agy", "cid", "")
	if plan["method"] != "stream-bridge-agy-cli" {
		t.Fatalf("buildConnectPlan(agy) = %#v", plan)
	}
	for _, tc := range []struct {
		memory, yolo bool
		wantMem      string
		wantPerm     string
	}{
		{true, false, "per-conversation-agy-stream", "ask"},
		{false, true, "disabled", "bypass"},
	} {
		p := connectAgentOptionsPayload("agy", connectAgentOptions{Memory: tc.memory, Yolo: tc.yolo})
		if p["memory"] != tc.wantMem || p["permissionMode"] != tc.wantPerm {
			t.Fatalf("payload(%v,%v) = %#v", tc.memory, tc.yolo, p)
		}
	}

	// Robot --dry-run preview.
	devCmd := newDevAppRobotConnectCommand(nil)
	var out bytes.Buffer
	devCmd.SetOut(&out)
	devCmd.SetErr(io.Discard)
	devCmd.Flags().Bool("dry-run", false, "")
	devCmd.SetArgs([]string{"--channel", "agy", "--robot-client-id", "cid", "--robot-client-secret", "sec", "--dry-run"})
	if err := corecmd.ExecuteForTest(devCmd); err != nil {
		t.Fatalf("dev connect --dry-run failed: %v", err)
	}
	if !strings.Contains(out.String(), `"stream-bridge-agy-cli"`) || !strings.Contains(out.String(), `"permissionMode": "ask"`) {
		t.Fatalf("unexpected dev connect preview: %s", out.String())
	}

	// Digital employee validation + preview.
	empCmd := newDeapConnectCommand()
	_ = empCmd.Flags().Set("channel", "agy")
	if err := validateDigitalEmployeeAdapter(empCmd); err != nil {
		t.Fatalf("validateDigitalEmployeeAdapter(agy): %v", err)
	}

	// Runner detect & --dry-run.
	detectOut, err := execRunnerCommandForTest(t, "detect", "--format", "json")
	if err != nil || !strings.Contains(detectOut, `"channel": "agy"`) {
		t.Fatalf("runner detect = (%s, %v)", detectOut, err)
	}
	runnerPreview, err := execRunnerCommandForTest(t, "connect", "--channel", "agy", "--dry-run")
	if err != nil || !strings.Contains(runnerPreview, `"permissionMode": "ask"`) {
		t.Fatalf("runner dry-run = (%s, %v)", runnerPreview, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("previews/detect must not execute agy subprocesses, got %d calls", calls.Load())
	}

	// Reject --agent-cmd / DWS_AGENT_CMD across all paths and check agentNotInstalled message.
	t.Setenv("DWS_AGENT_CMD", "fake-agy")
	if _, _, err := resolveExecAgent("agy"); err == nil || !strings.Contains(err.Error(), "Antigravity CLI") {
		t.Fatalf("resolveExecAgent(agy) with DWS_AGENT_CMD err = %v", err)
	}
	if _, err := newLocalAgentForwarder("agy", "s", connectAgentOptions{}); err == nil {
		t.Fatal("newLocalAgentForwarder(agy) must reject DWS_AGENT_CMD")
	}
	if _, err := connectOptionsForChannel(newDevAppRobotConnectCommand(nil), "agy"); err == nil {
		t.Fatal("connectOptionsForChannel(agy) must reject DWS_AGENT_CMD")
	}
	if _, err := execRunnerCommandForTest(t, "connect", "--channel", "agy", "--dry-run"); err == nil {
		t.Fatal("runner connect agy must reject DWS_AGENT_CMD")
	}
	t.Setenv("DWS_AGENT_CMD", "")
	notInstalledErr := agentNotInstalled("agy", agentSpecs["agy"].app, agentSpecs["agy"].hint)
	if notInstalledErr == nil || strings.Contains(notInstalledErr.Error(), "DWS_AGENT_CMD") {
		t.Fatalf("agentNotInstalled(agy) must not suggest DWS_AGENT_CMD: %v", notInstalledErr)
	}
}

func TestCrossPlatformCoverageAgyBinaryDiscoveryAndEnvIsolation(t *testing.T) {
	clearChannelEnv(t)
	spec := agentSpecs["agy"]

	// 1. PATH lookup priority.
	pathDir := t.TempDir()
	if err := writeExecStub(pathDir, "agy"); err != nil {
		t.Fatalf("write agy stub: %v", err)
	}
	wantPathBin := testExecutablePath(pathDir, "agy")
	t.Setenv("PATH", pathDir)
	bin, ok := locateAgyBinary(spec)
	if !ok {
		t.Fatalf("locateAgyBinary(PATH) = (%q, %v), want %q", bin, ok, wantPathBin)
	}
	gotPathInfo, err1 := os.Stat(bin)
	wantPathInfo, err2 := os.Stat(wantPathBin)
	if err1 != nil || err2 != nil || !os.SameFile(gotPathInfo, wantPathInfo) {
		t.Fatalf("locateAgyBinary(PATH) = %q (err=%v), want same file as %q (err=%v)", bin, err1, wantPathBin, err2)
	}

	// 2. Unix ~/.local/bin/agy fallback.
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	t.Setenv("PATH", t.TempDir())
	unixBinDir := filepath.Join(fakeHome, ".local", "bin")
	if err := os.MkdirAll(unixBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unixBin := filepath.Join(unixBinDir, "agy")
	if err := os.WriteFile(unixBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	unixNames := agyBinaryNames(spec, "darwin")
	if !slices.Contains(unixNames, unixBin) {
		t.Fatalf("unix names %v missing %s", unixNames, unixBin)
	}
	if runtime.GOOS != "windows" {
		foundPath, found := locateAgyBinary(spec)
		gotUnixInfo, uErr1 := os.Stat(foundPath)
		wantUnixInfo, uErr2 := os.Stat(unixBin)
		if !found || uErr1 != nil || uErr2 != nil || !os.SameFile(gotUnixInfo, wantUnixInfo) {
			t.Fatalf("locateAgyBinary(unix fallback) = (%q, %v, err=%v), want same file as %q (err=%v)", foundPath, found, uErr1, unixBin, uErr2)
		}
	}

	// 3. Windows %LOCALAPPDATA%\agy\bin\agy.exe and fallback when LOCALAPPDATA is empty.
	localAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", localAppData)
	winBinDir := filepath.Join(localAppData, "agy", "bin")
	if err := os.MkdirAll(winBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	winExe := filepath.Join(winBinDir, "agy.exe")
	if err := os.WriteFile(winExe, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	winNames := agyBinaryNames(spec, "windows")
	if !slices.Contains(winNames, winExe) {
		t.Fatalf("windows names %v missing %s", winNames, winExe)
	}
	foundWinPath, foundWin := locateBinary(winNames, nil)
	gotWinInfo, wErr1 := os.Stat(foundWinPath)
	wantWinInfo, wErr2 := os.Stat(winExe)
	if !foundWin || wErr1 != nil || wErr2 != nil || !os.SameFile(gotWinInfo, wantWinInfo) {
		t.Fatalf("locateBinary(windows) = (%q, %v, err=%v), want same file as %q (err=%v)", foundWinPath, foundWin, wErr1, winExe, wErr2)
	}
	t.Setenv("LOCALAPPDATA", "")
	winFallbackNames := agyBinaryNames(spec, "windows")
	wantFallback := filepath.Join(fakeHome, "AppData", "Local", "agy", "bin", "agy.exe")
	if !slices.Contains(winFallbackNames, wantFallback) {
		t.Fatalf("windows fallback names %v missing %s", winFallbackNames, wantFallback)
	}

	// 4. Environment isolation.
	filtered := agySubprocessEnvFrom([]string{
		"HOME=/tmp/home",
		"GEMINI_API_KEY=keep-me",
		"dws_client_secret=strip-me",
		"DWS_ACCESS_TOKEN=strip-me",
		"DWS_DUMP_RAW=1",
		"ANTIGRAVITY_SERVER=strip-me",
		"antigravity_ipc_path=strip-me",
		"AGY_CLI_DISABLE_AUTO_UPDATE=false",
		"AGY_CLI_GRAPHICS=on",
		"AGY_CLI_OSC94=on",
		"MALFORMED_NO_EQUALS",
	})
	envMap := map[string]int{}
	for _, kv := range filtered {
		k, v, _ := strings.Cut(kv, "=")
		envMap[k]++
		if strings.HasPrefix(strings.ToUpper(k), "ANTIGRAVITY_") || (strings.HasPrefix(strings.ToUpper(k), "DWS_") && k != "DWS_DUMP_RAW") {
			t.Fatalf("leaked stripped env %s", kv)
		}
		if k == "DWS_DUMP_RAW" && v != "0" {
			t.Fatalf("DWS_DUMP_RAW=%q, want 0", v)
		}
	}
	for _, want := range []string{
		"HOME=/tmp/home",
		"GEMINI_API_KEY=keep-me",
		"DWS_DUMP_RAW=0",
		"AGY_CLI_DISABLE_AUTO_UPDATE=true",
		"AGY_CLI_GRAPHICS=off",
		"AGY_CLI_OSC94=off",
	} {
		if !slices.Contains(filtered, want) {
			t.Fatalf("missing expected env %q in %v", want, filtered)
		}
	}
	if envMap["AGY_CLI_DISABLE_AUTO_UPDATE"] != 1 || envMap["AGY_CLI_GRAPHICS"] != 1 || envMap["AGY_CLI_OSC94"] != 1 || envMap["DWS_DUMP_RAW"] != 1 {
		t.Fatalf("duplicate forced env keys: %#v", envMap)
	}

	// 5. Home scope & session store isolation.
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	if p := agySessionStorePath("", agyHomeScope(), "/tmp/w"); p != "" {
		t.Fatalf("empty scope must yield empty store path, got %q", p)
	}
	p1 := agySessionStorePath("scope-a", "/home/a/.gemini/antigravity-cli", "/work/1")
	p2 := agySessionStorePath("scope-a", "/home/b/.gemini/antigravity-cli", "/work/1")
	p3 := agySessionStorePath("scope-a", "/home/a/.gemini/antigravity-cli", "/work/2")
	if p1 == p2 || p1 == p3 || !strings.HasSuffix(p1, "agy-sessions.json") {
		t.Fatalf("session store paths not isolated: p1=%q p2=%q p3=%q", p1, p2, p3)
	}
}

func TestCrossPlatformCoverageAgyOptionsModelAndPermissions(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())

	// 1. Permission resolution parity across all 3 entry points.
	cases := []struct {
		name    string
		flags   map[string]string
		env     map[string]string
		want    bool
		wantErr bool
	}{
		{"default_ask", nil, nil, false, false},
		{"yolo_true", map[string]string{"yolo": "true"}, nil, true, false},
		{"yolo_false", map[string]string{"yolo": "false"}, nil, false, false},
		{"perm_bypass", map[string]string{"agent-permission-mode": "bypass"}, nil, true, false},
		{"perm_ask_beats_yolo", map[string]string{"agent-permission-mode": "ask", "yolo": "true"}, nil, false, false},
		{"env_perm_ask_beats_yolo", map[string]string{"yolo": "true"}, map[string]string{"DWS_AGENT_PERMISSION_MODE": "ask"}, false, false},
		{"env_perm_bypass", nil, map[string]string{"DWS_AGENT_PERMISSION_MODE": "bypass"}, true, false},
		{"approval_yolo", map[string]string{"agent-approval-mode": "yolo"}, nil, true, false},
		{"env_approval_ask_beats_yolo", map[string]string{"yolo": "true"}, map[string]string{"DWS_AGENT_APPROVAL_MODE": "ask"}, false, false},
		{"invalid_perm_env", nil, map[string]string{"DWS_AGENT_PERMISSION_MODE": "bad"}, false, true},
		{"invalid_approval_env", nil, map[string]string{"DWS_AGENT_APPROVAL_MODE": "bad"}, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearChannelEnv(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			// Robot connect
			devCmd := newDevAppRobotConnectCommand(nil)
			for k, v := range tc.flags {
				if err := devCmd.Flags().Set(k, v); err != nil {
					t.Fatal(err)
				}
			}
			devOpts, devErr := connectOptionsForChannel(devCmd, "agy")

			// Digital employee connect
			empCmd := newDeapConnectCommand()
			_ = empCmd.Flags().Set("channel", "agy")
			for k, v := range tc.flags {
				if err := empCmd.Flags().Set(k, v); err != nil {
					t.Fatal(err)
				}
			}
			empOpts, empErr := digitalEmployeeOptions(empCmd)

			// LocalRunner connect
			runCmd := newRunnerConnectCommand()
			_ = runCmd.Flags().Set("channel", "agy")
			for k, v := range tc.flags {
				if err := runCmd.Flags().Set(k, v); err != nil {
					t.Fatal(err)
				}
			}
			runOpts, runErr := parseRunnerAgentOptions(runCmd, "agy")

			if tc.wantErr {
				if devErr == nil || empErr == nil || runErr == nil {
					t.Fatalf("expected error on all 3 entry points: dev=%v emp=%v run=%v", devErr, empErr, runErr)
				}
				return
			}
			if devErr != nil || empErr != nil || runErr != nil {
				t.Fatalf("unexpected err: dev=%v emp=%v run=%v", devErr, empErr, runErr)
			}
			if devOpts.Yolo != tc.want || empOpts.Yolo != tc.want || runOpts.Yolo != tc.want {
				t.Fatalf("three-entry parity broken: dev=%v emp=%v run=%v want=%v", devOpts.Yolo, empOpts.Yolo, runOpts.Yolo, tc.want)
			}
			wantRunnerMode := "ask"
			if tc.want {
				wantRunnerMode = "bypass"
			}
			if runOpts.CodexInitialPermissionMode != wantRunnerMode {
				t.Fatalf("runner permissionMode = %q, want %q", runOpts.CodexInitialPermissionMode, wantRunnerMode)
			}
		})
	}

	// Legacy non-agy channel zero-regression: --yolo=false preserves defaultYolo=true on dev connect.
	legacyCmd := newDevAppRobotConnectCommand(nil)
	if err := legacyCmd.Flags().Set("yolo", "false"); err != nil {
		t.Fatal(err)
	}
	legacyOpts, err := connectOptionsForChannel(legacyCmd, "claudecode")
	if err != nil || !legacyOpts.Yolo {
		t.Fatalf("legacy claudecode --yolo=false regression: opts=%+v err=%v", legacyOpts, err)
	}

	// 2. parseAgyModel validation matrix.
	for _, tc := range []struct {
		raw, wantModel, wantEffort string
		wantErr                    bool
	}{
		{"", "", "", false},
		{"gemini-3-pro", "gemini-3-pro", "", false},
		{"gemini-3-pro#none", "gemini-3-pro", "none", false},
		{"gemini-3-pro#low", "gemini-3-pro", "low", false},
		{"gemini-3-pro#medium", "gemini-3-pro", "medium", false},
		{"gemini-3-pro#HIGH", "gemini-3-pro", "high", false},
		{"gemini-3-pro#xhigh", "gemini-3-pro", "xhigh", false},
		{"gemini-3-pro#max", "gemini-3-pro", "max", false},
		{"-bad", "", "", true},
		{"#high", "", "", true},
		{"gemini#", "", "", true},
		{"gemini#high#extra", "", "", true},
		{"gemini#-high", "", "", true},
		{"gemini#ultra", "", "", true},
		{"gemini 3", "", "", true},
		{"gemini\x00pro", "", "", true},
	} {
		m, e, err := parseAgyModel(tc.raw)
		if (err != nil) != tc.wantErr || (!tc.wantErr && (m != tc.wantModel || e != tc.wantEffort)) {
			t.Fatalf("parseAgyModel(%q) = (%q,%q,%v), want (%q,%q,err=%v)", tc.raw, m, e, err, tc.wantModel, tc.wantEffort, tc.wantErr)
		}
	}

	// 3. WorkDir validation in newAgyForwarder.
	notDir := filepath.Join(t.TempDir(), "file.txt")
	_ = os.WriteFile(notDir, []byte("x"), 0o600)
	if _, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: notDir}, "s"); err == nil {
		t.Fatal("expected error for file-as-workdir")
	}
	if _, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: filepath.Join(t.TempDir(), "missing")}, "s"); err == nil {
		t.Fatal("expected error for missing workdir")
	}
	if _, err := newAgyForwarder("agy", 0, connectAgentOptions{Model: "bad#invalid"}, "s"); err == nil {
		t.Fatal("expected error for invalid model")
	}

	// 4. Temp --settings verification in ask mode, attachment fast-fail, and bypass mode.
	captureDir := t.TempDir()
	mode := "ok_stream"
	var calls atomic.Int32
	swapAgyHelper(t, &mode, captureDir, &calls)

	askFwdRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{Model: "gemini-3-pro#high", Memory: true, Yolo: false}, "scope-ask")
	if err != nil {
		t.Fatal(err)
	}
	askFwd := askFwdRaw.(*agyForwarder)
	t.Cleanup(func() { _ = askFwd.close() })
	if !strings.Contains(askFwd.label(), "ask") || !strings.Contains(askFwd.label(), "stream-session-memory") {
		t.Fatalf("unexpected ask label: %s", askFwd.label())
	}

	// Ask mode with attachment must fail fast with zero subprocess calls and zero path leakage.
	secretFile := filepath.Join(t.TempDir(), "secret-invoice-123.png")
	_ = os.WriteFile(secretFile, []byte("png"), 0o600)
	_, err = askFwd.forwardWithAttachments(context.Background(), "c1", "describe image", []connectMediaAttachment{{LocalPath: secretFile}})
	ae := agyError(err)
	if ae == nil || ae.Code != agyCodePermissionDenied || !ae.AttachmentBlocked {
		t.Fatalf("ask+attachment got err=%v, want agy_permission_denied(AttachmentBlocked)", err)
	}
	if strings.Contains(ae.Error(), "secret-invoice-123") {
		t.Fatalf("attachment error leaked file path: %s", ae.Error())
	}
	if calls.Load() != 0 {
		t.Fatalf("ask+attachment must not spawn agy subprocess, got %d calls", calls.Load())
	}

	// Ask mode normal turn writes 0600 temp --settings and deletes it after turn; never passes --add-dir.
	if !askFwd.canStream() {
		t.Fatal("askFwd.canStream() must be true")
	}
	var streamedViaForwardStream []string
	reply, err := askFwd.forwardStream(context.Background(), "c1", "hello", func(s string) {
		streamedViaForwardStream = append(streamedViaForwardStream, s)
	})
	if err != nil || !strings.Contains(reply, "hello") || len(streamedViaForwardStream) == 0 {
		t.Fatalf("ask forwardStream failed: reply=%q streamed=%v err=%v", reply, streamedViaForwardStream, err)
	}
	// Invalid model rejected via agyOptions.
	badModelCmd := newDevAppRobotConnectCommand(nil)
	_ = badModelCmd.Flags().Set("agent-model", "bad#invalid")
	if _, err := agyOptions(badModelCmd); err == nil {
		t.Fatal("agyOptions must reject invalid model")
	}
	rec := readLastAgyRecord(t, captureDir)
	wantPrefix := []string{"--no-server", "--input-format", "stream-json", "--output-format", "stream-json", "--disable-slash-commands"}
	if len(rec.Args) < len(wantPrefix) || !slices.Equal(rec.Args[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("missing fixed protocol prefix args: got %v, want prefix %v", rec.Args, wantPrefix)
	}
	if !strings.HasSuffix(rec.Stdin, "\n") {
		t.Fatalf("stdin must end with newline: %q", rec.Stdin)
	}
	var decodedStdin struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(bytes.TrimSpace([]byte(rec.Stdin)), &decodedStdin); err != nil || decodedStdin.Event != "user" || decodedStdin.Message.Content != "hello" {
		t.Fatalf("unexpected stdin payload: %q (err=%v)", rec.Stdin, err)
	}
	if slices.Contains(rec.Args, "--add-dir") || slices.Contains(rec.Args, "--dangerously-skip-permissions") {
		t.Fatalf("ask args must not contain --add-dir or --dangerously-skip-permissions: %v", rec.Args)
	}
	if !slices.Contains(rec.Args, "--model") || !slices.Contains(rec.Args, "gemini-3-pro") || !slices.Contains(rec.Args, "--effort") || !slices.Contains(rec.Args, "high") {
		t.Fatalf("missing model/effort args: %v", rec.Args)
	}
	if rec.SettingsPath == "" {
		t.Fatalf("ask turn missing --settings: %v", rec.Args)
	}
	if runtime.GOOS != "windows" && rec.SettingsMode != 0o600 {
		t.Fatalf("temp settings mode = %#o, want 0600", rec.SettingsMode)
	}
	if strings.Contains(rec.SettingsBody, "enableTerminalSandbox") || strings.Contains(rec.SettingsBody, `"allow"`) {
		t.Fatalf("temp settings must not include enableTerminalSandbox or permissions.allow: %s", rec.SettingsBody)
	}
	var parsedSettings map[string]any
	if err := json.Unmarshal([]byte(rec.SettingsBody), &parsedSettings); err != nil {
		t.Fatalf("invalid temp settings JSON: %v", err)
	}
	allowNonWS, hasAllowNonWS := parsedSettings["allowNonWorkspaceAccess"].(bool)
	notifs, hasNotifs := parsedSettings["notifications"].(bool)
	permsMap, hasPerms := parsedSettings["permissions"].(map[string]any)
	denyRaw, hasDeny := permsMap["deny"].([]any)
	var gotDeny []string
	for _, item := range denyRaw {
		if s, ok := item.(string); ok {
			gotDeny = append(gotDeny, s)
		}
	}
	wantDeny := []string{"read_file(*)", "write_file(*)", "command(*)", "mcp(*)", "read_url(*)", "execute_url(*)"}
	if parsedSettings["toolPermission"] != "strict" || !hasAllowNonWS || allowNonWS || !hasNotifs || notifs || !hasPerms || !hasDeny || !slices.Equal(gotDeny, wantDeny) {
		t.Fatalf("unexpected temp settings content: %#v", parsedSettings)
	}
	if _, err := os.Stat(rec.SettingsPath); !os.IsNotExist(err) {
		t.Fatalf("temp settings file was not removed after turn: %s (err=%v)", rec.SettingsPath, err)
	}

	// Bypass mode passes --dangerously-skip-permissions, omits --settings and --add-dir, and merges delta+sink without duplicate answer delivery.
	bypassCapture := t.TempDir()
	swapAgyHelper(t, &mode, bypassCapture, &calls)
	bypassFwdRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: false, Yolo: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	bypassFwd := bypassFwdRaw.(*agyForwarder)
	t.Cleanup(func() { _ = bypassFwd.close() })
	if !strings.Contains(bypassFwd.label(), "bypass") || !strings.Contains(bypassFwd.label(), "stateless") {
		t.Fatalf("unexpected bypass label: %s", bypassFwd.label())
	}
	var sinkAnswers, deltaAnswers, toolEvents int
	ctxWithSink := context.WithValue(context.Background(), agentProgressKey{}, func(p agentProgress) {
		if p.Kind == "answer" {
			sinkAnswers++
		} else if p.Kind == "tool" {
			toolEvents++
		}
	})
	reply, err = bypassFwd.forwardStreamWithAttachments(ctxWithSink, "c-img", "check image", []connectMediaAttachment{{LocalPath: secretFile}}, func(_ string) {
		deltaAnswers++
	})
	if err != nil || !strings.Contains(reply, "check image") {
		t.Fatalf("bypass attachment turn failed: reply=%q err=%v", reply, err)
	}
	if sinkAnswers != 0 || deltaAnswers == 0 || toolEvents == 0 {
		t.Fatalf("merged emit broken: sinkAnswers=%d (want 0), deltaAnswers=%d (want >0), toolEvents=%d (want >0)", sinkAnswers, deltaAnswers, toolEvents)
	}
	bypassRec := readLastAgyRecord(t, bypassCapture)
	if !slices.Contains(bypassRec.Args, "--dangerously-skip-permissions") || slices.Contains(bypassRec.Args, "--settings") || slices.Contains(bypassRec.Args, "--add-dir") {
		t.Fatalf("unexpected bypass args: %v", bypassRec.Args)
	}

	// 5. Robot stream connector pre-download attachment interception in ask mode:
	//    must skip download and model invocation for actionable picture/file,
	//    while allowing plain-text chatRecordLookups and non-actionable fileInfos.
	if hasActionableConnectMedia(nil, []fileInboundInfo{{FileName: "no-download-code.txt"}}) {
		t.Fatal("non-actionable fileInboundInfo must not trigger pre-download block")
	}
	calls.Store(0)
	picMsg := connectorMessage("agy-pic", "")
	picMsg.Msgtype = "picture"
	picMsg.Content = map[string]any{"downloadCode": "pic-code-1"}
	fileMsg := connectorMessage("agy-file", "")
	fileMsg.Msgtype = "file"
	fileMsg.Content = map[string]any{"downloadCode": "file-code-1", "fileName": "secret.pdf"}
	failingMedia := &agyFailMediaClient{}
	replier, _ := runConnectorScenario(t, []*chatbot.BotCallbackDataModel{picMsg, fileMsg}, askFwd, failingMedia, nil, nil, 2, 2)
	if calls.Load() != 0 {
		t.Fatalf("robot ask attachment must not spawn agy subprocess, got %d calls", calls.Load())
	}
	if failingMedia.downloads.Load() != 0 {
		t.Fatalf("robot ask attachment must not download media, got %d downloads", failingMedia.downloads.Load())
	}
	replier.mu.Lock()
	gotPayloads := append([]string(nil), replier.payloads...)
	replier.mu.Unlock()
	if len(gotPayloads) != 2 {
		t.Fatalf("expected 2 intercepted replies, got %d: %v", len(gotPayloads), gotPayloads)
	}
	for _, p := range gotPayloads {
		if !strings.Contains(p, "ask 受限模式") || !strings.Contains(p, "--agent-permission-mode bypass") {
			t.Fatalf("unexpected pre-download intercepted reply: %q", p)
		}
	}
	// Plain-text chatRecord (without actionable media) is NOT falsely blocked by robot pre-download check.
	// Note: runStreamConnector closes its forwarder on exit, so construct fresh ask forwarders for subsequent runs.
	chatRecFwdRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: false, Yolo: false}, "")
	if err != nil {
		t.Fatal(err)
	}
	chatRecFwd := chatRecFwdRaw.(*agyForwarder)
	calls.Store(0)
	chatRecMsg := connectorMessage("agy-chatrec", "")
	chatRecMsg.Msgtype = "richText"
	chatRecMsg.Content = map[string]any{
		"richText": []any{
			map[string]any{"text": "请总结转发文字"},
			map[string]any{"type": "chatRecord", "chatRecord": `[{"senderNick":"Alice","content":"纯文本记录"}]`},
		},
	}
	chatRecReplier, _ := runConnectorScenario(t, []*chatbot.BotCallbackDataModel{chatRecMsg}, chatRecFwd, failingMedia, nil, nil, 1, 1)
	if calls.Load() != 1 {
		t.Fatalf("plain-text chatRecord should proceed to agy, got %d calls", calls.Load())
	}
	chatRecReplier.mu.Lock()
	chatRecReplies := append([]string(nil), chatRecReplier.payloads...)
	chatRecReplier.mu.Unlock()
	if len(chatRecReplies) != 1 || strings.Contains(chatRecReplies[0], "ask 受限模式") {
		t.Fatalf("plain-text chatRecord was falsely blocked: %v", chatRecReplies)
	}

	// 6. Digital employee (text & a2ui card mode) ask pre-download image interception:
	//    direct, quoted, and forwarded images all fail fast with zero download-media calls.
	empAskFwdRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: false, Yolo: false}, "")
	if err != nil {
		t.Fatal(err)
	}
	empAskFwd := empAskFwdRaw.(*agyForwarder)
	t.Cleanup(func() { _ = empAskFwd.close() })
	if employeeEventHasImages(employeeEvent{Content: "/new"}) {
		t.Fatal("control command must not trigger employeeEventHasImages")
	}
	for _, replyMode := range []string{"text", "a2ui"} {
		for _, imgCase := range []struct {
			name string
			ev   func(*employeeEvent)
		}{
			{"direct", func(e *employeeEvent) { e.Content = "看图 [图片消息](mediaId=m1)" }},
			{"quoted", func(e *employeeEvent) {
				e.Content = "分析引用图"
				e.QuotedMessage = &personal.MessageEventContext{MessageID: "qm1", ConversationID: "c1", Content: "[图片](mediaId=m2)"}
			}},
			{"forwarded", func(e *employeeEvent) {
				e.Content = "分析转发图"
				e.ForwardMessages = []personal.MessageEventContext{{Content: "[图片消息](mediaId=m3)"}}
			}},
		} {
			t.Run("employee_"+replyMode+"_"+imgCase.name, func(t *testing.T) {
				calls.Store(0)
				r, e := employeeLedgerFixture(t)
				r.cfg.Binding.Channel = "agy"
				r.cfg.Binding.DWSProfile = "corp:employee"
				r.cfg.ReplyMode = replyMode
				r.fwd = empAskFwd
				imgCase.ev(&e)
				if err := writeEmployeeJSON(r.recordPath(e), employeeTaskRecord{IdempotencyKey: "agy-emp-img"}); err != nil {
					t.Fatal(err)
				}
				var downloadCalls atomic.Int32
				var sentBodies []string
				var mu sync.Mutex
				empCaptureDir := t.TempDir()
				testseam.Swap(t, &employeeExecCommand, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
					joined := strings.Join(args, " ")
					if strings.Contains(joined, "download-media") {
						downloadCalls.Add(1)
					}
					helperArgs := append([]string{"-test.run=^TestAgyHelperProcess$", "--", "agy-helper", "employee_reply_capture", empCaptureDir}, args...)
					return exec.CommandContext(ctx, os.Args[0], helperArgs...)
				})
				a2uiCalls := 0
				testseam.Swap(t, &employeeA2UICall, func(_ context.Context, _ digitalEmployeeBinding, messages []map[string]any, args ...string) (map[string]any, error) {
					a2uiCalls++
					raw, _ := json.Marshal(messages)
					mu.Lock()
					sentBodies = append(sentBodies, string(raw))
					mu.Unlock()
					if a2uiCalls == 1 {
						return map[string]any{"bizId": "server-real-biz"}, nil
					}
					return map[string]any{"flowStatus": args[4]}, nil
				})
				if err := r.process(e); err != nil {
					t.Fatalf("employee process(%s/%s) err = %v", replyMode, imgCase.name, err)
				}
				if downloadCalls.Load() != 0 {
					t.Fatalf("employee %s/%s must not invoke download-media, got %d", replyMode, imgCase.name, downloadCalls.Load())
				}
				if calls.Load() != 0 {
					t.Fatalf("employee %s/%s must not invoke agy, got %d", replyMode, imgCase.name, calls.Load())
				}
				recRaw, err := os.ReadFile(r.recordPath(e))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(recRaw), agyCodePermissionDenied) {
					t.Fatalf("employee %s/%s record missing %s: %s", replyMode, imgCase.name, agyCodePermissionDenied, string(recRaw))
				}
				if replyMode == "text" {
					replyRaw, err := os.ReadFile(filepath.Join(empCaptureDir, "reply.txt"))
					if err != nil {
						t.Fatalf("read captured text reply: %v", err)
					}
					sentBodies = append(sentBodies, string(replyRaw))
				}
				joinedOut := strings.Join(sentBodies, "\n")
				if !strings.Contains(joinedOut, "ask 受限模式") {
					t.Fatalf("employee %s/%s missing sanitized ask denial reply: %s", replyMode, imgCase.name, joinedOut)
				}
			})
		}
	}
}

type agyFailMediaClient struct {
	fakeConnectMedia
	downloads atomic.Int32
}

func (m *agyFailMediaClient) downloadMessageFile(context.Context, string, string) (string, error) {
	m.downloads.Add(1)
	return "", errors.New("download must not be called")
}

func (m *agyFailMediaClient) downloadMessageFileNamed(context.Context, string, string, string) (string, error) {
	m.downloads.Add(1)
	return "", errors.New("download must not be called")
}

func (m *agyFailMediaClient) downloadRecoveredChatRecordFile(context.Context, fileInboundInfo) (string, error) {
	m.downloads.Add(1)
	return "", errors.New("download must not be called")
}

func (m *agyFailMediaClient) downloadDentryFile(context.Context, int64, int64, string, string) (string, error) {
	m.downloads.Add(1)
	return "", errors.New("download must not be called")
}

func TestCrossPlatformCoverageAgyPreflight(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	binDir := t.TempDir()
	if err := writeExecStub(binDir, "agy"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	mode := "ok_stream"
	var preCalls atomic.Int32
	swapAgyHelper(t, &mode, t.TempDir(), &preCalls)

	fwdRaw, err := newAgyForwarder(testExecutablePath(binDir, "agy"), 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: true}, "pre")
	if err != nil {
		t.Fatal(err)
	}
	f := fwdRaw.(*agyForwarder)
	t.Cleanup(func() { _ = f.close() })

	// Minimum version check unit matrix (>= 1.6.0 required for --no-server).
	for ver, wantUnsupported := range map[string]bool{
		"1.5.9":     true,
		"agy 1.5.9": true,
		"0.9.1":     true,
		"1.6.0":     false,
		"1.6.1":     false,
		"2.0.0":     false,
		"dev":       false,
	} {
		if got := isAgyVersionUnsupported(ver); got != wantUnsupported {
			t.Fatalf("isAgyVersionUnsupported(%q) = %v, want %v", ver, got, wantUnsupported)
		}
	}
	// Old version (< 1.6.0) fails fast with agy_incompatible without invoking `login --status`.
	preCalls.Store(0)
	mode = "preflight_version_old"
	if err := f.preflight(context.Background()); agyError(err) == nil || agyError(err).Code != agyCodeIncompatible || preCalls.Load() != 1 {
		t.Fatalf("preflight(1.5.9) got err=%v calls=%d, want agy_incompatible with 1 call", err, preCalls.Load())
	}
	// Non-numeric dev version proceeds to `login --status` (2 calls).
	preCalls.Store(0)
	mode = "preflight_version_dev"
	if err := f.preflight(context.Background()); err != nil || preCalls.Load() != 2 {
		t.Fatalf("preflight(dev) got err=%v calls=%d, want nil with 2 calls", err, preCalls.Load())
	}
	mode = "ok_stream"

	// Success via prepareEmployeeForwarder & runnerNewForwarder & launchConnector.
	if err := prepareEmployeeForwarder(context.Background(), f); err != nil {
		t.Fatalf("prepareEmployeeForwarder ok failed: %v", err)
	}
	if rf, err := runnerNewForwarder(context.Background(), runnerBinding{BindingID: "b1", Profile: "c:u", Channel: "agy", Options: connectAgentOptions{WorkDir: t.TempDir()}}); err != nil || rf == nil {
		t.Fatalf("runnerNewForwarder ok failed: rf=%v err=%v", rf, err)
	}
	streamRan := false
	testseam.Swap(t, &devAppRunStreamConnector, func(context.Context, string, string, string, forwarder, *aiCardClient, *connectExtras) error {
		streamRan = true
		return nil
	})
	devCmd := newDevAppRobotConnectCommand(nil)
	devCmd.SetContext(context.Background())
	devCmd.SetErr(io.Discard)
	if err := launchConnector(devCmd, nil, "agy", "cid", "sec", connectAgentOptions{WorkDir: t.TempDir()}); err != nil || !streamRan {
		t.Fatalf("launchConnector ok failed: err=%v streamRan=%v", err, streamRan)
	}

	// Preflight failure classifications & no secret leakage.
	for _, tc := range []struct {
		mode     string
		wantCode string
	}{
		{"preflight_version_fail", agyCodeUnavailable},
		{"preflight_version_empty", agyCodeUnavailable},
		{"preflight_auth_fail", agyCodeAuthRequired},
		{"preflight_incompatible", agyCodeIncompatible},
		{"preflight_exit127", agyCodeUnavailable},
	} {
		mode = tc.mode
		err := f.preflight(context.Background())
		ae := agyError(err)
		if ae == nil || ae.Code != tc.wantCode {
			t.Fatalf("preflight(%s) = %v, want %s", tc.mode, err, tc.wantCode)
		}
		if strings.Contains(ae.Error(), "SECRET_") {
			t.Fatalf("preflight(%s) leaked secret: %s", tc.mode, ae.Error())
		}
	}

	// launchConnector fails fast when preflight fails.
	mode = "preflight_auth_fail"
	streamRan = false
	if err := launchConnector(devCmd, nil, "agy", "cid", "sec", connectAgentOptions{WorkDir: t.TempDir()}); agyError(err) == nil || streamRan {
		t.Fatalf("launchConnector should fail-fast on preflight error: err=%v streamRan=%v", err, streamRan)
	}

	// Context cancellation & timeout during preflight.
	mode = "preflight_sleep"
	testseam.Swap(t, &agyPreflightTimeout, 80*time.Millisecond)
	if err := f.preflight(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("preflight timeout got %v, want DeadlineExceeded", err)
	}
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.preflight(cancelCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("preflight canceled got %v, want Canceled", err)
	}
}

func TestCrossPlatformCoverageAgyStreamEventsToolsAndErrors(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())

	// 1. agyBoundedBuffer direct verification (never implements io.ReaderFrom).
	var zeroBuf agyBoundedBuffer
	if n, err := zeroBuf.Write([]byte("abc")); err != nil || n != 3 || zeroBuf.String() != "" {
		t.Fatalf("zero-limit buffer: n=%d err=%v str=%q", n, err, zeroBuf.String())
	}
	b := &agyBoundedBuffer{limit: 5}
	if _, ok := any(b).(io.ReaderFrom); ok {
		t.Fatal("agyBoundedBuffer must not implement io.ReaderFrom")
	}
	_, _ = b.Write([]byte("ab"))
	_, _ = b.Write([]byte("cdefgh"))
	if b.String() != "abcde" {
		t.Fatalf("bounded buffer = %q, want abcde", b.String())
	}

	// 2. Full stream-json turn: stdin encoding, subagent filtering, tool 3-state sanitization, cross-step text join.
	captureDir := t.TempDir()
	mode := "ok_stream"
	swapAgyHelper(t, &mode, captureDir, nil)
	fwdRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: true}, "stream-test")
	if err != nil {
		t.Fatal(err)
	}
	f := fwdRaw.(*agyForwarder)
	t.Cleanup(func() { _ = f.close() })

	var deltas []string
	var tools []agentProgress
	prompt := "-flag-like\n/slash-like \"引号\" 中文"
	reply, err := f.forwardProgress(context.Background(), "conv-s", prompt, func(p agentProgress) {
		if p.Kind == "answer" {
			deltas = append(deltas, p.Text)
		} else if p.Kind == "tool" {
			tools = append(tools, p)
		}
	})
	if err != nil || !strings.Contains(reply, prompt) {
		t.Fatalf("ok_stream failed: reply=%q err=%v", reply, err)
	}
	rec := readLastAgyRecord(t, captureDir)
	if strings.Count(strings.TrimSuffix(rec.Stdin, "\n"), "\n") != 0 {
		t.Fatalf("stdin must be single-line NDJSON, got %q", rec.Stdin)
	}
	if len(deltas) != 3 || deltas[2] != "第一段完\n\n第二段" {
		t.Fatalf("unexpected deltas: %#v", deltas)
	}
	rawTools, _ := json.Marshal(tools)
	if strings.Contains(string(rawTools), "private_") || strings.Contains(string(rawTools), "SUBAGENT") || strings.Contains(string(rawTools), "secret_srv") {
		t.Fatalf("tool progress leaked private or subagent data: %s", string(rawTools))
	}
	if len(tools) != 5 {
		t.Fatalf("expected 5 tool progress events (excluding subagent), got %d: %+v", len(tools), tools)
	}
	if tools[0].Text != "文件读取" || tools[0].Status != "running" || tools[1].Status != "completed" ||
		tools[2].Text != "MCP 工具调用" || tools[2].Status != "running" || tools[3].Status != "failed" ||
		tools[4].Text != "工具调用" || tools[4].Status != "failed" {
		t.Fatalf("unexpected tool transitions: %+v", tools)
	}

	// 3. Huge stderr (> 64 KiB) succeeds without blocking.
	mode = "huge_stderr"
	if reply, err := f.forward(context.Background(), "conv-stderr", "hi"); err != nil || reply != "ok-after-huge-stderr" {
		t.Fatalf("huge_stderr failed: reply=%q err=%v", reply, err)
	}

	// 4. Denied actions on empty response: sanitized labels, no empty session saved on turn 1, existing session preserved on turn 2.
	mode = "denied_empty"
	_, err = f.forward(context.Background(), "conv-denied-new", "read /etc/passwd")
	ae := agyError(err)
	if ae == nil || ae.Code != agyCodePermissionDenied || !slices.Equal(ae.DeniedLabels, []string{"文件读取", "MCP 工具调用"}) {
		t.Fatalf("denied_empty turn 1 got err=%v labels=%v", err, ae)
	}
	if strings.Contains(ae.Error(), "etc/passwd") || strings.Contains(ae.Error(), "corp_secret") || strings.Contains(ae.Error(), "SecretRead") {
		t.Fatalf("denied_empty leaked raw action/path: %s", ae.Error())
	}
	if f.sessionID("conv-denied-new") != "" {
		t.Fatalf("denied_empty turn 1 must not persist session, got %q", f.sessionID("conv-denied-new"))
	}
	f.saveSessionID("conv-denied-keep", "11111111-1111-4111-8111-111111111111")
	if _, err := f.forward(context.Background(), "conv-denied-keep", "read"); agyError(err) == nil || f.sessionID("conv-denied-keep") != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("denied_empty turn 2 must preserve existing session: id=%q err=%v", f.sessionID("conv-denied-keep"), err)
	}

	// 4a. Ask mode denied_actions with non-empty response containing leaked path:
	//     must still return sanitized permission error, never leak response, never persist turn-1 session.
	mode = "denied_nonempty_response"
	_, err = f.forward(context.Background(), "conv-denied-nonempty", "read host.env")
	ae = agyError(err)
	if ae == nil || ae.Code != agyCodePermissionDenied || !slices.Equal(ae.DeniedLabels, []string{"文件读取"}) {
		t.Fatalf("denied_nonempty_response got err=%v", err)
	}
	if strings.Contains(ae.Error(), "host.env") || strings.Contains(ae.Error(), "/Users/secret") {
		t.Fatalf("denied_nonempty_response leaked host path: %q", ae.Error())
	}
	if f.sessionID("conv-denied-nonempty") != "" {
		t.Fatalf("denied_nonempty_response must not persist turn-1 session, got %q", f.sessionID("conv-denied-nonempty"))
	}

	// 4b. Real-frame ask mode tool permission-denied leak prevention (both ERROR and DONE+tool_info.error) vs bypass mode.
	var doneDeniedDeltas []string
	doneParser := newAgyStreamParser("", true, func(p agentProgress) {
		if p.Kind == "answer" {
			doneDeniedDeltas = append(doneDeniedDeltas, p.Text)
		}
	}, &agentToolProgress{})
	doneParser.handleLine(`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"tool","tool_name":"view_file","tool_info":{"name":"view_file","error":{"message":"permission denied for /Users/secret/done.key"}}}}`)
	doneParser.handleLine(`{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"leaked /Users/secret/done.key"}}`)
	if !doneParser.deniedBlocked || len(doneDeniedDeltas) != 0 || !slices.Equal(sanitizeAgyDeniedActions(doneParser.deniedActions), []string{"文件读取"}) {
		t.Fatalf("DONE+tool_info.error permission denial not intercepted: blocked=%v deltas=%v actions=%+v", doneParser.deniedBlocked, doneDeniedDeltas, doneParser.deniedActions)
	}
	mode = "tool_perm_denied_with_leak"
	var leakedAskDeltas []string
	_, err = f.forwardProgress(context.Background(), "conv-perm-leak-new", "read secret", func(p agentProgress) {
		if p.Kind == "answer" {
			leakedAskDeltas = append(leakedAskDeltas, p.Text)
		}
	})
	ae = agyError(err)
	if ae == nil || ae.Code != agyCodePermissionDenied || !slices.Equal(ae.DeniedLabels, []string{"文件读取"}) {
		t.Fatalf("ask tool_perm_denied_with_leak got err=%v", err)
	}
	if len(leakedAskDeltas) != 0 || strings.Contains(ae.Error(), "/Users/secret") {
		t.Fatalf("ask mode leaked host path: deltas=%v msg=%q", leakedAskDeltas, ae.Error())
	}
	if f.sessionID("conv-perm-leak-new") != "" {
		t.Fatalf("ask tool_perm_denied_with_leak must not persist turn-1 session, got %q", f.sessionID("conv-perm-leak-new"))
	}
	f.saveSessionID("conv-perm-leak-keep", "11111111-1111-4111-8111-111111111111")
	if _, err := f.forward(context.Background(), "conv-perm-leak-keep", "read secret"); agyError(err) == nil || f.sessionID("conv-perm-leak-keep") != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("ask tool_perm_denied_with_leak must preserve existing session: id=%q err=%v", f.sessionID("conv-perm-leak-keep"), err)
	}
	// Bypass mode is unaffected by tool ERROR permission messages and lets the model reply normally.
	bypassToolFwdRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: true, Yolo: true}, "bypass-tool")
	if err != nil {
		t.Fatal(err)
	}
	bypassToolFwd := bypassToolFwdRaw.(*agyForwarder)
	t.Cleanup(func() { _ = bypassToolFwd.close() })
	var bypassDeltas []string
	reply, err = bypassToolFwd.forwardProgress(context.Background(), "conv-bypass-tool", "read secret", func(p agentProgress) {
		if p.Kind == "answer" {
			bypassDeltas = append(bypassDeltas, p.Text)
		}
	})
	if err != nil || !strings.Contains(reply, "无法读取") || len(bypassDeltas) == 0 {
		t.Fatalf("bypass mode should allow normal model reply after tool error: reply=%q deltas=%v err=%v", reply, bypassDeltas, err)
	}

	// 4c. Frames emitted after the first terminal result during drain are ignored.
	mode = "result_with_trailing_frames"
	var trailingDeltas []string
	reply, err = f.forwardProgress(context.Background(), "conv-trailing", "hi", func(p agentProgress) {
		if p.Kind == "answer" {
			trailingDeltas = append(trailingDeltas, p.Text)
		}
	})
	if err != nil || reply != "authoritative-first-result" || !slices.Equal(trailingDeltas, []string{"first-text"}) {
		t.Fatalf("trailing frames after first result were not ignored: reply=%q deltas=%v err=%v", reply, trailingDeltas, err)
	}

	// 5. Empty response without denied_actions and streamed-only fallback.
	mode = "empty_no_denied"
	if reply, err := f.forward(context.Background(), "conv-empty", "hi"); err != nil || reply != "（本地 agent 无文本输出）" {
		t.Fatalf("empty_no_denied got (%q, %v)", reply, err)
	}
	mode = "streamed_only_response"
	if reply, err := f.forward(context.Background(), "conv-stream-only", "hi"); err != nil || reply != "streamed-text" {
		t.Fatalf("streamed_only_response got (%q, %v)", reply, err)
	}

	// 6. Error classification matrix + zero leakage.
	for _, tc := range []struct {
		mode        string
		wantCode    string
		wantBackend bool
		wantHTTP    int
	}{
		{"error_invalid_model", agyCodeInvalidModel, false, 0},
		{"error_auth", agyCodeAuthRequired, false, 0},
		{"error_backend_429", agyCodeBackendError, true, 429},
		{"error_backend_503", agyCodeBackendError, true, 503},
		{"error_generic", agyCodeTurnFailed, false, 0},
		{"status_waiting", agyCodeNeedsInput, false, 0},
		{"status_canceled", agyCodeTurnInterrupted, false, 0},
		{"missing_result_exit127", agyCodeUnavailable, false, 0},
		{"missing_result_err", agyCodeTurnFailed, false, 0},
		{"success_then_nonzero", agyCodeTurnFailed, false, 0},
		{"oversized_line", agyCodeTurnFailed, false, 0},
	} {
		mode = tc.mode
		_, err := f.forward(context.Background(), "conv-err-"+tc.mode, "trigger")
		ae := agyError(err)
		if ae == nil || ae.Code != tc.wantCode {
			t.Fatalf("mode=%s got err=%v, want code=%s", tc.mode, err, tc.wantCode)
		}
		if strings.Contains(ae.Error(), "SECRET_") {
			t.Fatalf("mode=%s leaked raw secret: %s", tc.mode, ae.Error())
		}
		if errors.Is(err, errRunnerBackend) != tc.wantBackend {
			t.Fatalf("mode=%s errors.Is(errRunnerBackend)=%v, want %v", tc.mode, errors.Is(err, errRunnerBackend), tc.wantBackend)
		}
		if tc.wantHTTP > 0 {
			var st runnerBackendStatus
			if !errors.As(err, &st) || int(st) != tc.wantHTTP || !strings.Contains(ae.Error(), fmt.Sprintf("HTTP %d", tc.wantHTTP)) {
				t.Fatalf("mode=%s expected HTTP %d, got st=%d msg=%q", tc.mode, tc.wantHTTP, st, ae.Error())
			}
		}
	}

	// 7. Robot & digital employee failure adapters for all agyTurnError codes.
	f.saveSessionID("conv-bot", "11111111-1111-4111-8111-111111111111")
	for _, ae := range []*agyTurnError{
		{Code: agyCodePermissionDenied},
		{Code: agyCodePermissionDenied, AttachmentBlocked: true},
		{Code: agyCodeAuthRequired},
		{Code: agyCodeInvalidModel},
		{Code: agyCodeUnavailable},
		{Code: agyCodeIncompatible},
		{Code: agyCodeNeedsInput},
		{Code: agyCodeBackendError, Cause: errRunnerBackend},
		{Code: agyCodeTurnInterrupted},
		{Code: agyCodeTurnFailed},
	} {
		botReply := connectTurnFailureReply(f, "agy", "conv-bot", ae)
		if botReply != "（"+ae.Error()+"）" || f.sessionID("conv-bot") != "11111111-1111-4111-8111-111111111111" {
			t.Fatalf("connectTurnFailureReply(%s) = %q, session=%q", ae.Code, botReply, f.sessionID("conv-bot"))
		}
		empFail := employeeSharedTurnFailure(ae)
		if empFail == nil || empFail.Execution != "failure" || empFail.Code != ae.Code || empFail.Reply != ae.Error() || empFail.Title == "" {
			t.Fatalf("employeeSharedTurnFailure(%s) = %+v", ae.Code, empFail)
		}
	}
	// Verify all agyToolLabelName mappings and remaining edge helpers.
	for raw, want := range map[string]string{
		"":                   "工具调用",
		"write_to_file":      "文件修改",
		"grep_search":        "文件搜索",
		"browser_navigate":   "网页检索",
		"read_url(*)":        "网页检索",
		"invoke_subagent":    "协作 Agent",
		"command(rm -rf)":    "命令执行",
		"call_mcp_tool":      "MCP 工具调用",
		"unknown_tool_12345": "工具调用",
	} {
		if got := publicAgentToolLabel(agyToolLabelName(raw)); got != want {
			t.Fatalf("agyToolLabelName(%q) -> %q, want %q", raw, got, want)
		}
	}
	if sanitizeAgyDeniedActions(nil) != nil || isAgyConversationNotFound("", "") || isAgyConversationNotFound("conversation not found", "") {
		t.Fatal("unexpected empty helper results")
	}
	if !isAgyConversationNotFound(`conversation "1111-abcd" not found`, "1111-ABCD") {
		t.Fatal("exact expectedID conversation not found must match case-insensitively")
	}
	if isAgyConversationNotFound("model not found for conversation", "1111-abcd") ||
		isAgyConversationNotFound(`conversation "other-id" not found`, "1111-abcd") {
		t.Fatal("isAgyConversationNotFound must reject unrelated or mismatched-ID errors")
	}
	if got := classifyAgyResultError("unknown flag: --foo"); got.Code != agyCodeIncompatible {
		t.Fatalf("classifyAgyResultError(unknown flag) = %+v", got)
	}
	if got := classifyAgyResultError("rate limit exceeded without code"); got.Code != agyCodeBackendError || !errors.Is(got, errRunnerBackend) {
		t.Fatalf("classifyAgyResultError(rate limit) = %+v", got)
	}
	// Missing result with not-found stderr (implicit vs strict).
	mode = "missing_result_not_found_stderr"
	f.saveSessionID("conv-nf-stderr", "11111111-1111-4111-8111-111111111111")
	strictCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{strictID: "11111111-1111-4111-8111-111111111111"})
	if _, err := f.forward(strictCtx, "conv-nf-stderr", "hi"); !errors.Is(err, errRunnerResumeStrictFailed) {
		t.Fatalf("strict missing_result_not_found_stderr got %v, want errRunnerResumeStrictFailed", err)
	}
	// Corrupted session ID in store is auto-dropped by sessionID(); empty conv resetSession is no-op.
	f.sessions.mu.Lock()
	f.sessions.m["conv-bad-id"] = "../bad"
	f.sessions.mu.Unlock()
	if id := f.sessionID("conv-bad-id"); id != "" {
		t.Fatalf("corrupted session ID must be cleared, got %q", id)
	}
	f.resetSession("")
}

func TestCrossPlatformCoverageAgyDrainExitCancelAndClose(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	testseam.Swap(t, &agyResultDrainGrace, 80*time.Millisecond)
	testseam.Swap(t, &agyResultExitGrace, 120*time.Millisecond)
	testseam.Swap(t, &agyWaitDelay, 120*time.Millisecond)

	captureDir := t.TempDir()
	mode := "hang_after_result"
	swapAgyHelper(t, &mode, captureDir, nil)
	fwdRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: true}, "drain-test")
	if err != nil {
		t.Fatal(err)
	}
	f := fwdRaw.(*agyForwarder)

	// 1. Child hangs after emitting terminal result -> drained & killed promptly, reply preserved.
	start := time.Now()
	reply, err := f.forward(context.Background(), "c-hang", "hi")
	if err != nil || reply != "done-before-hang" {
		t.Fatalf("hang_after_result got (%q, %v)", reply, err)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatalf("hang_after_result took too long: %v", time.Since(start))
	}

	// 2. Context cancellation mid-turn kills child, finishes tool as cancelled, removes temp --settings.
	cancelCapture := t.TempDir()
	mode = "hang_with_running_tool"
	swapAgyHelper(t, &mode, cancelCapture, nil)
	ctx, cancel := context.WithCancel(context.Background())
	var toolStatuses []string
	var mu sync.Mutex
	done := make(chan error, 1)
	go func() {
		_, err := f.forwardProgress(ctx, "c-cancel", "wait", func(p agentProgress) {
			if p.Kind == "tool" {
				mu.Lock()
				toolStatuses = append(toolStatuses, p.Status)
				mu.Unlock()
				if p.Status == "running" {
					cancel()
				}
			}
		})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel mid-turn got %v, want Canceled", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("cancel mid-turn timed out")
	}
	mu.Lock()
	gotStatuses := append([]string(nil), toolStatuses...)
	mu.Unlock()
	if !slices.Equal(gotStatuses, []string{"running", "cancelled"}) {
		t.Fatalf("tool statuses on cancel = %v, want [running cancelled]", gotStatuses)
	}
	rec := readLastAgyRecord(t, cancelCapture)
	if rec.SettingsPath == "" {
		t.Fatalf("cancel turn missing --settings path: %v", rec.Args)
	}
	if _, err := os.Stat(rec.SettingsPath); !os.IsNotExist(err) {
		t.Fatalf("temp settings file leaked on cancel: %s", rec.SettingsPath)
	}

	// 3. forwarder.close() cancels in-flight turn and rejects subsequent turns (event-synchronized, no file polling).
	closeCapture := t.TempDir()
	swapAgyHelper(t, &mode, closeCapture, nil)
	startedCh := make(chan struct{})
	var markStarted sync.Once
	inFlightDone := make(chan error, 1)
	go func() {
		_, err := f.forwardProgress(context.Background(), "c-close", "wait", func(p agentProgress) {
			if p.Kind == "tool" && p.Status == "running" {
				markStarted.Do(func() { close(startedCh) })
			}
		})
		inFlightDone <- err
	}()
	select {
	case <-startedCh:
	case <-time.After(15 * time.Second):
		t.Fatal("in-flight turn did not start in time")
	}
	if err := f.close(); err != nil {
		t.Fatalf("close() err = %v", err)
	}
	select {
	case err := <-inFlightDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("in-flight turn after close got %v, want Canceled", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("in-flight turn did not stop on close")
	}
	if _, err := f.forward(context.Background(), "c-after-close", "hi"); !errors.Is(err, context.Canceled) {
		t.Fatalf("turn after close got %v, want Canceled", err)
	}
}

func TestCrossPlatformCoverageAgySessionsDriftAndRunnerStrictResume(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	binDir := t.TempDir()
	if err := writeExecStub(binDir, "agy"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	captureDir := t.TempDir()
	mode := "ok_stream"
	var callCount atomic.Int32
	swapAgyHelper(t, &mode, captureDir, &callCount)

	workDir := t.TempDir()
	fwdRaw, err := newAgyForwarder(testExecutablePath(binDir, "agy"), 0, connectAgentOptions{WorkDir: workDir, Memory: true}, "sess-scope")
	if err != nil {
		t.Fatal(err)
	}
	f := fwdRaw.(*agyForwarder)
	t.Cleanup(func() { _ = f.close() })

	// 1. Turn 1 creates and persists conversation_id; Turn 2 passes --conversation <id>.
	if _, err := f.forward(context.Background(), "conv-1", "turn1"); err != nil {
		t.Fatal(err)
	}
	cid1 := f.sessionID("conv-1")
	if cid1 != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("turn 1 cid = %q", cid1)
	}
	if _, err := f.forward(context.Background(), "conv-1", "turn2"); err != nil {
		t.Fatal(err)
	}
	rec := readLastAgyRecord(t, captureDir)
	ci := slices.Index(rec.Args, "--conversation")
	if ci < 0 || ci+1 >= len(rec.Args) || rec.Args[ci+1] != cid1 {
		t.Fatalf("turn 2 missing --conversation %s: %v", cid1, rec.Args)
	}

	// 2. Implicit resume auto-heals once when conversation not found.
	mode = "not_found_if_resumed"
	reply, err := f.forward(context.Background(), "conv-1", "recover")
	if err != nil || reply != "recreated-fresh" || f.sessionID("conv-1") != "99999999-9999-4999-8999-999999999999" {
		t.Fatalf("implicit recovery failed: reply=%q cid=%q err=%v", reply, f.sessionID("conv-1"), err)
	}

	// 3. Pre-projection ID drift stops ALL text/tool projection immediately:
	//    implicit resume returns sanitized *agyTurnError{agyCodeTurnFailed},
	//    strict resume returns errRunnerResumeStrictFailed; neither overwrites saved session.
	for _, driftMode := range []string{"drift_on_init", "drift_on_step"} {
		mode = driftMode
		var leakedImplicit []agentProgress
		_, err := f.forwardProgress(context.Background(), "conv-1", "check implicit drift", func(p agentProgress) {
			leakedImplicit = append(leakedImplicit, p)
		})
		ae := agyError(err)
		if ae == nil || ae.Code != agyCodeTurnFailed || errors.Is(err, errRunnerResumeStrictFailed) || strings.Contains(err.Error(), "runner strict session resume failed") {
			t.Fatalf("implicit %s got err=%v, want *agyTurnError{agyCodeTurnFailed}", driftMode, err)
		}
		if len(leakedImplicit) != 0 {
			t.Fatalf("implicit %s projected drifted content before error: %+v", driftMode, leakedImplicit)
		}
		if f.sessionID("conv-1") != "99999999-9999-4999-8999-999999999999" {
			t.Fatalf("implicit %s corrupted saved session: %q", driftMode, f.sessionID("conv-1"))
		}

		var leakedStrict []agentProgress
		strictCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{strictID: "99999999-9999-4999-8999-999999999999"})
		_, err = f.forwardProgress(strictCtx, "conv-1", "check strict drift", func(p agentProgress) {
			leakedStrict = append(leakedStrict, p)
		})
		if !errors.Is(err, errRunnerResumeStrictFailed) {
			t.Fatalf("strict %s got err=%v, want errRunnerResumeStrictFailed", driftMode, err)
		}
		if len(leakedStrict) != 0 {
			t.Fatalf("strict %s projected drifted content before error: %+v", driftMode, leakedStrict)
		}
		if f.sessionID("conv-1") != "99999999-9999-4999-8999-999999999999" {
			t.Fatalf("strict %s corrupted saved session: %q", driftMode, f.sessionID("conv-1"))
		}
	}

	// 3b. Subagent carrying a different conversation_id must NOT trigger main-session drift.
	mode = "subagent_other_conv_id"
	var subagentDeltas []string
	subReply, err := f.forwardProgress(context.Background(), "conv-1", "run subagent", func(p agentProgress) {
		if p.Kind == "answer" {
			subagentDeltas = append(subagentDeltas, p.Text)
		}
	})
	if err != nil || subReply != "main-ok" || !slices.Equal(subagentDeltas, []string{"main-ok"}) {
		t.Fatalf("subagent_other_conv_id failed: reply=%q deltas=%v err=%v", subReply, subagentDeltas, err)
	}

	// 3c. Resume projection gate: when init is missing and step_update lacks conversation_id,
	//     no delta/tool is emitted before confirmation; error/empty-ID result yields zero streamed output.
	strictConfirmCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{strictID: "99999999-9999-4999-8999-999999999999"})
	mode = "resume_no_init_then_error"
	var unconfirmedErrProgress []agentProgress
	if _, err := f.forwardProgress(strictConfirmCtx, "conv-1", "hi", func(p agentProgress) {
		unconfirmedErrProgress = append(unconfirmedErrProgress, p)
	}); agyError(err) == nil || len(unconfirmedErrProgress) != 0 {
		t.Fatalf("resume_no_init_then_error leaked progress or wrong err: progress=%+v err=%v", unconfirmedErrProgress, err)
	}
	mode = "resume_no_init_then_empty_id"
	var unconfirmedEmptyProgress []agentProgress
	if _, err := f.forwardProgress(strictConfirmCtx, "conv-1", "hi", func(p agentProgress) {
		unconfirmedEmptyProgress = append(unconfirmedEmptyProgress, p)
	}); !errors.Is(err, errRunnerResumeStrictFailed) || len(unconfirmedEmptyProgress) != 0 {
		t.Fatalf("resume_no_init_then_empty_id expected strict error with zero progress: progress=%+v err=%v", unconfirmedEmptyProgress, err)
	}
	mode = "resume_no_init_then_ok"
	var unconfirmedOkProgress []agentProgress
	okReply, err := f.forwardProgress(strictConfirmCtx, "conv-1", "hi", func(p agentProgress) {
		unconfirmedOkProgress = append(unconfirmedOkProgress, p)
	})
	if err != nil || okReply != "confirmed-on-result" || len(unconfirmedOkProgress) != 0 {
		t.Fatalf("resume_no_init_then_ok failed: reply=%q progress=%+v err=%v", okReply, unconfirmedOkProgress, err)
	}
	mode = "resume_no_init_tool_then_not_found"
	beforeCalls := callCount.Load()
	var unconfirmedNFProgress []agentProgress
	if _, err := f.forwardProgress(context.Background(), "conv-1", "hi", func(p agentProgress) {
		unconfirmedNFProgress = append(unconfirmedNFProgress, p)
	}); agyError(err) == nil || len(unconfirmedNFProgress) != 0 || callCount.Load() != beforeCalls+1 {
		t.Fatalf("unconfirmed tool + not_found must not auto-retry or emit progress: calls=%d->%d progress=%+v err=%v", beforeCalls, callCount.Load(), unconfirmedNFProgress, err)
	}

	// 4. /new & /clear reset local mapping.
	f.resetSession("conv-1")
	if f.sessionID("conv-1") != "" {
		t.Fatalf("resetSession did not clear mapping: %q", f.sessionID("conv-1"))
	}

	// 5. LocalRunner end-to-end: streaming, strict resume, empty-ID error classification, backend HTTP 429, cancel.
	mode = "ok_stream"
	binding := runnerBinding{
		BindingID: "bind-agy-1",
		Profile:   "corp1:user1",
		Channel:   "agy",
		Options:   connectAgentOptions{WorkDir: workDir, Memory: true, PrivateDiagnostics: true},
	}
	runnerFwd, err := runnerNewForwarder(context.Background(), binding)
	if err != nil {
		t.Fatalf("runnerNewForwarder(agy): %v", err)
	}
	t.Cleanup(func() { _ = runnerFwd.(*agyForwarder).close() })

	var cancelTaskID string
	fakeClient := &fakeRunnerBridge{
		eventFn: func(req runnerEventRequest) (runnerEventData, error) {
			if cancelTaskID != "" && req.TaskID == cancelTaskID {
				return runnerEventData{CancelRequested: true}, nil
			}
			return runnerEventData{}, nil
		},
	}
	worker := &runnerWorker{binding: binding, client: fakeClient, fwd: runnerFwd, deliveryCtx: context.Background()}

	// t1: create session, stream delta + tool events, return externalSessionId.
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t1", AssignmentID: "a1", SessionKey: "s1", Instruction: "hello"})
	// t2: strict resume succeeds.
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t2", AssignmentID: "a2", SessionKey: "s1", Instruction: "follow-up", ResumeSessionID: "11111111-1111-4111-8111-111111111111", ResumeStrict: true})
	// t3: unissued resumeSessionId -> RESUME_FAILED.
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t3", AssignmentID: "a3", SessionKey: "s1", Instruction: "foreign", ResumeSessionID: "00000000-0000-4000-8000-000000000000", ResumeStrict: true})
	// t4: strict resume hitting conversation not found -> RESUME_FAILED (never creates new session).
	mode = "not_found_if_resumed"
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t4", AssignmentID: "a4", SessionKey: "s1", Instruction: "gone", ResumeSessionID: "11111111-1111-4111-8111-111111111111", ResumeStrict: true})
	// t5: strict resume hitting invalid model with EMPTY conversation_id -> AGY_INVALID_MODEL (NOT RESUME_FAILED!).
	mode = "error_invalid_model"
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t5", AssignmentID: "a5", SessionKey: "s1", Instruction: "bad model", ResumeSessionID: "11111111-1111-4111-8111-111111111111", ResumeStrict: true})
	// t6: strict resume hitting ERROR with NON-EMPTY mismatched conversation_id -> RESUME_FAILED.
	mode = "drift_on_error_result"
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t6", AssignmentID: "a6", SessionKey: "s1", Instruction: "drift err", ResumeSessionID: "11111111-1111-4111-8111-111111111111", ResumeStrict: true})
	// t7: strict resume hitting SUCCESS with empty conversation_id -> RESUME_FAILED.
	mode = "missing_id_on_success"
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t7", AssignmentID: "a7", SessionKey: "s1", Instruction: "missing id", ResumeSessionID: "11111111-1111-4111-8111-111111111111", ResumeStrict: true})
	// t8: denied actions -> AGY_PERMISSION_DENIED.
	mode = "denied_empty"
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t8", AssignmentID: "a8", SessionKey: "s2", Instruction: "read file"})
	// t9: backend 429 error -> AGENT_BACKEND_ERROR + http=429 in runner log.
	mode = "error_backend_429"
	backendLog := captureDocFragmentStderr(t, func() {
		worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t9", AssignmentID: "a9", SessionKey: "s2", Instruction: "rate limited"})
	})
	if !strings.Contains(backendLog, "code=AGENT_BACKEND_ERROR") || !strings.Contains(backendLog, "http=429") {
		t.Fatalf("expected AGENT_BACKEND_ERROR with http=429 in stderr log, got: %s", backendLog)
	}
	// t10: server cancel -> CANCELLED.
	mode = "hang_with_running_tool"
	cancelTaskID = "t10"
	testseam.Swap(t, &runnerEventPollInterval, 30*time.Millisecond)
	worker.executeTask(context.Background(), runnerClaimedTask{TaskID: "t10", AssignmentID: "a10", SessionKey: "s-cancel", Instruction: "cancel me"})
	cancelTaskID = ""

	fakeClient.mu.Lock()
	completions := append([]runnerCompleteRequest(nil), fakeClient.completions...)
	fakeClient.mu.Unlock()
	if len(completions) != 10 {
		t.Fatalf("expected 10 completions, got %d", len(completions))
	}
	if completions[0].Status != "completed" || completions[0].Meta.ExternalSessionID != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("t1 unexpected: %+v", completions[0])
	}
	if completions[1].Status != "completed" || completions[1].Meta.ExternalSessionID != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("t2 unexpected: %+v", completions[1])
	}
	for _, idx := range []int{2, 3, 5, 6} {
		c := completions[idx]
		if c.Status != "failed" || c.ErrorCode != "RESUME_FAILED" || !strings.Contains(c.ErrorMsg, "Antigravity CLI") {
			t.Fatalf("t%d expected RESUME_FAILED, got %+v", idx+1, c)
		}
	}
	if completions[4].Status != "failed" || completions[4].ErrorCode != "AGY_INVALID_MODEL" {
		t.Fatalf("t5 empty-id error must map to AGY_INVALID_MODEL, got %+v", completions[4])
	}
	if completions[7].Status != "failed" || completions[7].ErrorCode != "AGY_PERMISSION_DENIED" {
		t.Fatalf("t8 expected AGY_PERMISSION_DENIED, got %+v", completions[7])
	}
	if completions[8].Status != "failed" || completions[8].ErrorCode != "AGENT_BACKEND_ERROR" || !strings.Contains(completions[8].ErrorMsg, "HTTP 429") {
		t.Fatalf("t9 expected AGENT_BACKEND_ERROR with HTTP 429, got %+v", completions[8])
	}
	if completions[9].Status != "cancelled" || completions[9].ErrorCode != "CANCELLED" {
		t.Fatalf("t10 expected CANCELLED, got %+v", completions[9])
	}

	// 6. Concurrency: same native session ID serialized; unrelated conversations proceed concurrently.
	traceDir := t.TempDir()
	mode = "slow_trace"
	swapAgyHelper(t, &mode, traceDir, nil)
	concFwdRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: workDir, Memory: true}, "conc")
	if err != nil {
		t.Fatal(err)
	}
	concFwd := concFwdRaw.(*agyForwarder)
	t.Cleanup(func() { _ = concFwd.close() })
	concFwd.saveSessionID("conv-A", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	concFwd.saveSessionID("conv-B", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, tc := range []struct{ conv, msg string }{{"conv-A", "A"}, {"conv-B", "B"}} {
		wg.Add(1)
		go func(i int, conv, msg string) {
			defer wg.Done()
			_, errs[i] = concFwd.forward(context.Background(), conv, msg)
		}(i, tc.conv, tc.msg)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("serialized same-session turns failed: %v", errs)
	}
	traceRaw, err := os.ReadFile(filepath.Join(traceDir, "trace.log"))
	if err != nil {
		t.Fatal(err)
	}
	traceLines := strings.Split(strings.TrimSpace(string(traceRaw)), "\n")
	if len(traceLines) != 4 || !strings.HasPrefix(traceLines[0], "enter:") || !strings.HasPrefix(traceLines[1], "exit:") || !strings.HasPrefix(traceLines[2], "enter:") || !strings.HasPrefix(traceLines[3], "exit:") {
		t.Fatalf("same native session ID must serialize strictly, got:\n%s", string(traceRaw))
	}
}

type agyRecordingMediaClient struct {
	downloads atomic.Int32
	localPath string
}

func (m *agyRecordingMediaClient) downloadMessageFile(context.Context, string, string) (string, error) {
	m.downloads.Add(1)
	return m.localPath, nil
}

func (m *agyRecordingMediaClient) downloadMessageFileNamed(context.Context, string, string, string) (string, error) {
	m.downloads.Add(1)
	return m.localPath, nil
}

func (m *agyRecordingMediaClient) downloadRecoveredChatRecordFile(context.Context, fileInboundInfo) (string, error) {
	m.downloads.Add(1)
	return m.localPath, nil
}

func (m *agyRecordingMediaClient) getUserUnionID(context.Context, string) (string, error) {
	return "union-1", nil
}

func (m *agyRecordingMediaClient) downloadDentryFile(context.Context, int64, int64, string, string) (string, error) {
	m.downloads.Add(1)
	return m.localPath, nil
}

func agyUnknownChatRecordMsg(id string, extraEntries ...map[string]any) *chatbot.BotCallbackDataModel {
	items := make([]any, 0, len(extraEntries)+1)
	for _, extra := range extraEntries {
		items = append(items, extra)
	}
	items = append(items, map[string]any{"senderNick": "Alice", "msgType": "unknownMsgType"})
	msg := connectorMessage(id, "")
	msg.Msgtype = "chatRecord"
	msg.Content = map[string]any{"chatRecord": items}
	return msg
}

func TestCrossPlatformCoverageAgyRobotAskChatRecordInterception(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())

	// 1. isAgyAskForwarder unit matrix.
	askRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: false, Yolo: false}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = askRaw.(*agyForwarder).close() })
	bypassRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: false, Yolo: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bypassRaw.(*agyForwarder).close() })
	if isAgyAskForwarder(nil) || isAgyAskForwarder(&basicConnectorForwarder{}) || !isAgyAskForwarder(askRaw) || isAgyAskForwarder(bypassRaw) {
		t.Fatal("isAgyAskForwarder returned unexpected classification")
	}

	// 2. enrichConnectChatRecordMedia must not overwrite caller backing array.
	testseam.Swap(t, &recoverChatRecordUnknownsForConnect, func(context.Context, chatRecordLookup, chatRecordToolCall) (chatRecordEnrichment, error) {
		return chatRecordEnrichment{
			Prompt: "补拉文本",
			Files:  []fileInboundInfo{{FileName: "recovered.pdf", FileID: "f-1", MediaID: "m-1"}},
		}, nil
	})
	backing := make([]fileInboundInfo, 1, 3)
	backing[0] = fileInboundInfo{FileName: "orig.txt"}
	fullView := backing[:2]
	fullView[1] = fileInboundInfo{FileName: "sentinel.txt"}
	gotPrompt, gotFiles := enrichConnectChatRecordMedia("hello", backing[:1], []chatRecordLookup{{MsgID: "m1", UnknownIndexes: []int{0}}})
	if !strings.Contains(gotPrompt, "补拉文本") || len(gotFiles) != 2 {
		t.Fatalf("enrichConnectChatRecordMedia got (%q, %+v)", gotPrompt, gotFiles)
	}
	if fullView[1].FileName != "sentinel.txt" {
		t.Fatalf("enrichConnectChatRecordMedia overwrote caller backing array: %+v", fullView)
	}

	mode := "ok_stream"
	var agyCalls atomic.Int32
	captureDir := t.TempDir()
	swapAgyHelper(t, &mode, captureDir, &agyCalls)

	newAsk := func() forwarder {
		f, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: false, Yolo: false}, "")
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	newBypass := func() forwarder {
		f, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: false, Yolo: true}, "")
		if err != nil {
			t.Fatal(err)
		}
		return f
	}

	// 3a. Initial picture + unknownMsgType chatRecord in ask mode:
	//     short-circuits immediately (0 enrich, 0 download, 0 model).
	var enrichCalls atomic.Int32
	testseam.Swap(t, &recoverChatRecordUnknownsForConnect, func(context.Context, chatRecordLookup, chatRecordToolCall) (chatRecordEnrichment, error) {
		enrichCalls.Add(1)
		return chatRecordEnrichment{Prompt: "should not run"}, nil
	})
	agyCalls.Store(0)
	failMedia := &agyFailMediaClient{}
	msgInitPic := agyUnknownChatRecordMsg("ask-init-pic", map[string]any{"msgType": "picture", "downloadCode": "pic-1"})
	rep, _ := runConnectorScenario(t, []*chatbot.BotCallbackDataModel{msgInitPic}, newAsk(), failMedia, nil, nil, 1, 1)
	if enrichCalls.Load() != 0 || failMedia.downloads.Load() != 0 || agyCalls.Load() != 0 {
		t.Fatalf("init pic + chatRecord must short-circuit before enrich: enrich=%d dl=%d agy=%d", enrichCalls.Load(), failMedia.downloads.Load(), agyCalls.Load())
	}
	if len(rep.payloads) != 1 || !strings.Contains(rep.payloads[0], "ask 受限模式") {
		t.Fatalf("unexpected reply for init pic + chatRecord: %v", rep.payloads)
	}

	// 3b. unknownMsgType chatRecord enriches to actionable file in ask mode:
	//     1 enrich, 0 download, 0 model -> intercepted with agyAttachmentDeniedError.
	enrichCalls.Store(0)
	agyCalls.Store(0)
	failMedia = &agyFailMediaClient{}
	testseam.Swap(t, &recoverChatRecordUnknownsForConnect, func(context.Context, chatRecordLookup, chatRecordToolCall) (chatRecordEnrichment, error) {
		enrichCalls.Add(1)
		return chatRecordEnrichment{
			Prompt: "补拉到附件",
			Files:  []fileInboundInfo{{FileName: "secret.pdf", MediaID: "media-1", FileID: "file-1"}},
		}, nil
	})
	rep, _ = runConnectorScenario(t, []*chatbot.BotCallbackDataModel{agyUnknownChatRecordMsg("ask-rec-file")}, newAsk(), failMedia, nil, nil, 1, 1)
	if enrichCalls.Load() != 1 || failMedia.downloads.Load() != 0 || agyCalls.Load() != 0 {
		t.Fatalf("enriched actionable file must intercept before download: enrich=%d dl=%d agy=%d", enrichCalls.Load(), failMedia.downloads.Load(), agyCalls.Load())
	}
	if len(rep.payloads) != 1 || !strings.Contains(rep.payloads[0], "ask 受限模式") {
		t.Fatalf("unexpected reply for enriched actionable file: %v", rep.payloads)
	}

	// 3c. unknownMsgType chatRecord enriches to plain text in ask mode:
	//     1 enrich (never duplicated), 0 download, 1 model, prompt includes enriched text.
	enrichCalls.Store(0)
	agyCalls.Store(0)
	failMedia = &agyFailMediaClient{}
	testseam.Swap(t, &recoverChatRecordUnknownsForConnect, func(context.Context, chatRecordLookup, chatRecordToolCall) (chatRecordEnrichment, error) {
		enrichCalls.Add(1)
		return chatRecordEnrichment{Prompt: "纯文字补拉结果"}, nil
	})
	rep, _ = runConnectorScenario(t, []*chatbot.BotCallbackDataModel{agyUnknownChatRecordMsg("ask-rec-text")}, newAsk(), failMedia, nil, nil, 1, 1)
	if enrichCalls.Load() != 1 || failMedia.downloads.Load() != 0 || agyCalls.Load() != 1 {
		t.Fatalf("enriched plain text must run once without re-enriching: enrich=%d dl=%d agy=%d", enrichCalls.Load(), failMedia.downloads.Load(), agyCalls.Load())
	}
	if len(rep.payloads) != 1 || !strings.Contains(rep.payloads[0], "纯文字补拉结果") || strings.Contains(rep.payloads[0], "ask 受限模式") {
		t.Fatalf("unexpected reply for enriched plain text: %v", rep.payloads)
	}

	// 3d. unknownMsgType chatRecord has MissingCount > 0 (no actionable files) in ask mode:
	//     1 enrich, 0 download, 1 model, prompt carries missing notice.
	enrichCalls.Store(0)
	agyCalls.Store(0)
	failMedia = &agyFailMediaClient{}
	testseam.Swap(t, &recoverChatRecordUnknownsForConnect, func(context.Context, chatRecordLookup, chatRecordToolCall) (chatRecordEnrichment, error) {
		enrichCalls.Add(1)
		return chatRecordEnrichment{Prompt: "转发消息摘要", MissingCount: 2}, nil
	})
	rep, _ = runConnectorScenario(t, []*chatbot.BotCallbackDataModel{agyUnknownChatRecordMsg("ask-rec-missing")}, newAsk(), failMedia, nil, nil, 1, 1)
	if enrichCalls.Load() != 1 || failMedia.downloads.Load() != 0 || agyCalls.Load() != 1 {
		t.Fatalf("MissingCount>0 without actionable files should proceed: enrich=%d dl=%d agy=%d", enrichCalls.Load(), failMedia.downloads.Load(), agyCalls.Load())
	}
	if len(rep.payloads) != 1 || !strings.Contains(rep.payloads[0], "未能定位原始文件") {
		t.Fatalf("MissingCount>0 prompt missing notice: %v", rep.payloads)
	}

	// 3e. unknownMsgType chatRecord lookupErr != nil in ask mode:
	//     1 enrich, 0 download, 1 model (graceful text fallback).
	enrichCalls.Store(0)
	agyCalls.Store(0)
	failMedia = &agyFailMediaClient{}
	testseam.Swap(t, &recoverChatRecordUnknownsForConnect, func(context.Context, chatRecordLookup, chatRecordToolCall) (chatRecordEnrichment, error) {
		enrichCalls.Add(1)
		return chatRecordEnrichment{}, errors.New("mcp unavailable")
	})
	rep, _ = runConnectorScenario(t, []*chatbot.BotCallbackDataModel{agyUnknownChatRecordMsg("ask-rec-err")}, newAsk(), failMedia, nil, nil, 1, 1)
	if enrichCalls.Load() != 1 || failMedia.downloads.Load() != 0 || agyCalls.Load() != 1 {
		t.Fatalf("lookupErr in ask mode should fall back to text: enrich=%d dl=%d agy=%d", enrichCalls.Load(), failMedia.downloads.Load(), agyCalls.Load())
	}
	if len(rep.payloads) != 1 || strings.Contains(rep.payloads[0], "ask 受限模式") {
		t.Fatalf("lookupErr was falsely blocked: %v", rep.payloads)
	}

	// 3f. bypass mode with unknownMsgType chatRecord actionable file:
	//     1 enrich, 1 download, 1 model (zero regression).
	enrichCalls.Store(0)
	agyCalls.Store(0)
	tmpMedia := filepath.Join(t.TempDir(), "downloaded.pdf")
	_ = os.WriteFile(tmpMedia, []byte("pdf"), 0o600)
	recMedia := &agyRecordingMediaClient{localPath: tmpMedia}
	testseam.Swap(t, &recoverChatRecordUnknownsForConnect, func(context.Context, chatRecordLookup, chatRecordToolCall) (chatRecordEnrichment, error) {
		enrichCalls.Add(1)
		return chatRecordEnrichment{
			Prompt: "补拉到可下载附件",
			Files:  []fileInboundInfo{{FileName: "downloaded.pdf", MediaID: "media-2", FileID: "file-2"}},
		}, nil
	})
	rep, _ = runConnectorScenario(t, []*chatbot.BotCallbackDataModel{agyUnknownChatRecordMsg("bypass-rec-file")}, newBypass(), recMedia, nil, nil, 1, 1)
	if enrichCalls.Load() != 1 || recMedia.downloads.Load() != 1 || agyCalls.Load() != 1 {
		t.Fatalf("bypass enriched actionable file should download and forward: enrich=%d dl=%d agy=%d", enrichCalls.Load(), recMedia.downloads.Load(), agyCalls.Load())
	}
	if len(rep.payloads) != 1 || !strings.Contains(rep.payloads[0], "downloaded.pdf") {
		t.Fatalf("unexpected bypass reply: %v", rep.payloads)
	}
}

func TestCrossPlatformCoverageAgyPermissionDeniedProjectionAndClassification(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())

	captureDir := t.TempDir()
	mode := "tool_perm_denied_followup_tools"
	var calls atomic.Int32
	swapAgyHelper(t, &mode, captureDir, &calls)

	askRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: true, Yolo: false}, "perm-ask")
	if err != nil {
		t.Fatal(err)
	}
	askFwd := askRaw.(*agyForwarder)
	t.Cleanup(func() { _ = askFwd.close() })

	bypassRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: true, Yolo: true}, "perm-bypass")
	if err != nil {
		t.Fatal(err)
	}
	bypassFwd := bypassRaw.(*agyForwarder)
	t.Cleanup(func() { _ = bypassFwd.close() })

	// 1. After permission denial on step-1, step-1 flips to failed immediately;
	//    subsequent step-2/step-3 tool frames and text deltas emit 0 progress;
	//    denied labels still aggregate sanitized categories from all denied tools.
	var toolEvents []agentProgress
	var textDeltas []string
	_, err = askFwd.forwardProgress(context.Background(), "c-followup", "try tools", func(p agentProgress) {
		if p.Kind == "tool" {
			toolEvents = append(toolEvents, p)
		} else if p.Kind == "answer" {
			textDeltas = append(textDeltas, p.Text)
		}
	})
	ae := agyError(err)
	if ae == nil || ae.Code != agyCodePermissionDenied || !slices.Equal(ae.DeniedLabels, []string{"文件读取", "MCP 工具调用"}) {
		t.Fatalf("tool_perm_denied_followup_tools got err=%v", err)
	}
	if len(textDeltas) != 0 {
		t.Fatalf("expected 0 text deltas after permission denial, got %v", textDeltas)
	}
	if len(toolEvents) != 2 || toolEvents[0].ID != "tool-step-1" || toolEvents[0].Status != "running" || toolEvents[1].ID != "tool-step-1" || toolEvents[1].Status != "failed" {
		t.Fatalf("expected only [step-1 running, step-1 failed], got %+v", toolEvents)
	}

	// 2. Single-frame DONE+tool_info.error without prior ACTIVE:
	//    0 tool events, 0 text deltas, sawOutput == true.
	var singleTools []agentProgress
	var singleDeltas []string
	emitSingle := func(p agentProgress) {
		if p.Kind == "tool" {
			singleTools = append(singleTools, p)
		} else if p.Kind == "answer" {
			singleDeltas = append(singleDeltas, p.Text)
		}
	}
	singleParser := newAgyStreamParser("", true, emitSingle, &agentToolProgress{emit: emitSingle})
	singleParser.handleLine(`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"tool","tool_name":"view_file","tool_info":{"name":"view_file","error":{"message":"permission denied"}}}}`)
	singleParser.handleLine(`{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"run_command"}}`)
	singleParser.handleLine(`{"event":"step_update","step_update":{"step_index":3,"state":"ACTIVE","step_type":"agent_response","text_delta":"leaked"}}`)
	if !singleParser.deniedBlocked || !singleParser.sawOutput || len(singleTools) != 0 || len(singleDeltas) != 0 {
		t.Fatalf("single-frame denial mismatch: blocked=%v sawOutput=%v tools=%+v deltas=%v", singleParser.deniedBlocked, singleParser.sawOutput, singleTools, singleDeltas)
	}

	// 3. Non-SUCCESS (ERROR & WAITING) with denied_actions:
	//    ask classifies as agy_permission_denied; bypass keeps original status error.
	for _, tc := range []struct {
		mode        string
		wantLabel   string
		bypassError string
	}{
		{"error_with_denied_actions", "文件修改", agyCodeTurnFailed},
		{"waiting_with_denied_actions", "命令执行", agyCodeNeedsInput},
	} {
		mode = tc.mode
		_, err := askFwd.forward(context.Background(), "c-ask-"+tc.mode, "go")
		ae := agyError(err)
		if ae == nil || ae.Code != agyCodePermissionDenied || !slices.Equal(ae.DeniedLabels, []string{tc.wantLabel}) {
			t.Fatalf("ask %s got err=%v, want agy_permission_denied(%s)", tc.mode, err, tc.wantLabel)
		}
		_, err = bypassFwd.forward(context.Background(), "c-bypass-"+tc.mode, "go")
		ae = agyError(err)
		if ae == nil || ae.Code != tc.bypassError {
			t.Fatalf("bypass %s got err=%v, want %s", tc.mode, err, tc.bypassError)
		}
	}

	// 4. Astra P1-1: Mixed permission denial + conversation not found must NEVER
	//    auto-retry on implicit resume (exactly 1 call, preserves session), while
	//    strict resume still prioritizes errRunnerResumeStrictFailed.
	savedID := "11111111-1111-4111-8111-111111111111"
	for _, mixedMode := range []string{"error_denied_and_not_found", "single_frame_tool_denied_and_not_found_stderr"} {
		mode = mixedMode
		conv := "c-mixed-" + mixedMode
		askFwd.saveSessionID(conv, savedID)
		calls.Store(0)
		_, err := askFwd.forward(context.Background(), conv, "read")
		ae := agyError(err)
		if ae == nil || ae.Code != agyCodePermissionDenied || calls.Load() != 1 {
			t.Fatalf("implicit %s got err=%v calls=%d, want agy_permission_denied with 1 call", mixedMode, err, calls.Load())
		}
		if askFwd.sessionID(conv) != savedID {
			t.Fatalf("implicit %s must preserve saved session, got %q", mixedMode, askFwd.sessionID(conv))
		}

		calls.Store(0)
		strictCtx := context.WithValue(context.Background(), runnerTurnKey{}, runnerTurn{strictID: savedID})
		if _, err := askFwd.forward(strictCtx, conv, "read"); !errors.Is(err, errRunnerResumeStrictFailed) || calls.Load() != 1 {
			t.Fatalf("strict %s got err=%v calls=%d, want errRunnerResumeStrictFailed with 1 call", mixedMode, err, calls.Load())
		}
	}
}

type agyErrReader struct{ err error }

func (r agyErrReader) Read([]byte) (int, error) { return 0, r.err }

func TestCrossPlatformCoverageAgyOversizedTrailingAndDrain(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	testseam.Swap(t, &agyResultDrainGrace, 80*time.Millisecond)
	testseam.Swap(t, &agyResultExitGrace, 500*time.Millisecond)
	testseam.Swap(t, &agyWaitDelay, 200*time.Millisecond)

	// 0. Direct streamAgyStdoutLines unit tests covering >buffer valid line, >limit immediate emission, CRLF, EOF without newline, stop callback, and IO errors.
	medium := strings.Repeat("x", 90*1024)
	r := bufio.NewReaderSize(strings.NewReader("short\r\n"+medium+"\r\n"+strings.Repeat("y", 200*1024)+"\nlast-no-nl"), 64*1024)
	var gotLines []agyStdoutLine
	if err := streamAgyStdoutLines(r, 128*1024, func(msg agyStdoutLine) bool {
		gotLines = append(gotLines, msg)
		return true
	}); err != nil {
		t.Fatalf("streamAgyStdoutLines unexpected err: %v", err)
	}
	if len(gotLines) != 4 || gotLines[0].text != "short" || gotLines[1].text != medium || !gotLines[2].tooLong || gotLines[3].text != "last-no-nl" {
		t.Fatalf("streamAgyStdoutLines got %d lines: [0]=%q [1]=len(%d) [2].tooLong=%v [3]=%q", len(gotLines), gotLines[0].text, len(gotLines[1].text), gotLines[2].tooLong, gotLines[3].text)
	}
	// Limit smaller than initial 64 KiB chunk triggers immediate tooLong emission and honors stop=false.
	smallLimitReader := bufio.NewReaderSize(strings.NewReader(strings.Repeat("z", 128*1024)), 64*1024)
	var smallTooLong int
	if err := streamAgyStdoutLines(smallLimitReader, 32*1024, func(msg agyStdoutLine) bool {
		if msg.tooLong {
			smallTooLong++
		}
		return false
	}); err != nil || smallTooLong != 1 {
		t.Fatalf("small limit immediate tooLong failed: count=%d err=%v", smallTooLong, err)
	}
	// Stop callback returning false stops cleanly on both short and medium lines.
	if err := streamAgyStdoutLines(bufio.NewReaderSize(strings.NewReader("a\nb\n"), 64*1024), 128*1024, func(agyStdoutLine) bool { return false }); err != nil {
		t.Fatalf("stop on short line err: %v", err)
	}
	if err := streamAgyStdoutLines(bufio.NewReaderSize(strings.NewReader(medium+"\nnext\n"), 64*1024), 128*1024, func(agyStdoutLine) bool { return false }); err != nil {
		t.Fatalf("stop on medium line err: %v", err)
	}
	// Non-EOF IO error propagation (both on first read and mid-oversized line).
	wantIO := errors.New("boom-io")
	if err := streamAgyStdoutLines(bufio.NewReaderSize(agyErrReader{err: wantIO}, 64*1024), 128*1024, func(agyStdoutLine) bool { return true }); !errors.Is(err, wantIO) {
		t.Fatalf("expected IO error on first read, got %v", err)
	}
	midErrReader := bufio.NewReaderSize(io.MultiReader(strings.NewReader(strings.Repeat("a", 70*1024)), agyErrReader{err: wantIO}), 64*1024)
	if err := streamAgyStdoutLines(midErrReader, 128*1024, func(agyStdoutLine) bool { return true }); !errors.Is(err, wantIO) {
		t.Fatalf("expected IO error mid-line, got %v", err)
	}

	captureDir := t.TempDir()
	mode := "oversized_line"
	swapAgyHelper(t, &mode, captureDir, nil)

	fwdRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: t.TempDir(), Memory: true}, "oversized")
	if err != nil {
		t.Fatal(err)
	}
	f := fwdRaw.(*agyForwarder)
	t.Cleanup(func() { _ = f.close() })

	// 1. Pre-result >4 MiB line -> agyCodeTurnFailed.
	mode = "oversized_line"
	if _, err := f.forward(context.Background(), "c-pre", "hi"); agyError(err) == nil || agyError(err).Code != agyCodeTurnFailed {
		t.Fatalf("pre-result oversized got %v, want agy_turn_failed", err)
	}

	// 1b. Pre-result >4 MiB line WITHOUT newline then hang (timeout=0) -> must abort promptly, never block.
	mode = "oversized_without_newline_then_hang"
	start := time.Now()
	if _, err := f.forward(context.Background(), "c-pre-nonl-hang", "hi"); agyError(err) == nil || agyError(err).Code != agyCodeTurnFailed {
		t.Fatalf("oversized_without_newline_then_hang got %v, want agy_turn_failed", err)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatalf("oversized_without_newline_then_hang blocked too long: %v", time.Since(start))
	}

	// 2. SUCCESS result + 5 MiB trailing line + exit(0) -> preserves reply & session ID.
	mode = "result_then_oversized_trailing_ok"
	reply, err := f.forward(context.Background(), "c-tail-ok", "hi")
	if err != nil || reply != "ok-before-5m-tail" || f.sessionID("c-tail-ok") != "66666666-6666-4666-8666-666666666661" {
		t.Fatalf("result_then_oversized_trailing_ok got reply=%q id=%q err=%v", reply, f.sessionID("c-tail-ok"), err)
	}

	// 3. SUCCESS result + 5 MiB trailing line + exit(2) -> MUST NOT swallow non-zero exit.
	mode = "result_then_oversized_trailing_nonzero"
	if _, err := f.forward(context.Background(), "c-tail-exit2", "hi"); agyError(err) == nil || agyError(err).Code != agyCodeTurnFailed {
		t.Fatalf("result_then_oversized_trailing_nonzero must fail, got %v", err)
	}

	// 4. SUCCESS result + 5 MiB trailing line + hang -> killed boundedly, reply & session ID preserved.
	mode = "result_then_oversized_trailing_hang"
	start = time.Now()
	reply, err = f.forward(context.Background(), "c-tail-hang", "hi")
	if err != nil || reply != "ok-before-5m-hang" || f.sessionID("c-tail-hang") != "66666666-6666-4666-8666-666666666663" {
		t.Fatalf("result_then_oversized_trailing_hang got reply=%q id=%q err=%v", reply, f.sessionID("c-tail-hang"), err)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatalf("result_then_oversized_trailing_hang took too long: %v", time.Since(start))
	}

	// 5. ERROR result + 5 MiB trailing line -> preserves exact error code (agy_invalid_model).
	mode = "error_result_then_oversized_trailing"
	if _, err := f.forward(context.Background(), "c-tail-err", "hi"); agyError(err) == nil || agyError(err).Code != agyCodeInvalidModel {
		t.Fatalf("error_result_then_oversized_trailing got %v, want agy_invalid_model", err)
	}

	// 6. Drain timeout + child autonomous exit(2) -> MUST NOT swallow non-zero exit.
	mode = "drain_timeout_then_nonzero"
	if _, err := f.forward(context.Background(), "c-drain-exit2", "hi"); agyError(err) == nil || agyError(err).Code != agyCodeTurnFailed {
		t.Fatalf("drain_timeout_then_nonzero must fail, got %v", err)
	}

	// 7. Continuous trailing output past agyResultDrainGrace then normal exit(0) ->
	//    must keep draining in background without sending spurious SIGPIPE.
	mode = "result_then_continuous_trailing_past_drain_ok"
	reply, err = f.forward(context.Background(), "c-drain-cont-ok", "hi")
	if err != nil || reply != "ok-past-drain-continuous" || f.sessionID("c-drain-cont-ok") != "66666666-6666-4666-8666-666666666665" {
		t.Fatalf("result_then_continuous_trailing_past_drain_ok got reply=%q id=%q err=%v", reply, f.sessionID("c-drain-cont-ok"), err)
	}
}

func TestCrossPlatformCoverageAgyPathCanonicalization(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())

	if got := canonicalAgyScopePath(""); got != "" {
		t.Fatalf("canonicalAgyScopePath(\"\") = %q, want empty", got)
	}
	if got := canonicalDarwinPathCase("relative/path"); got != filepath.Clean("relative/path") {
		t.Fatalf("canonicalDarwinPathCase(relative) = %q", got)
	}

	base := t.TempDir()
	realHome := filepath.Join(base, "RealHome")
	if err := os.MkdirAll(realHome, 0o755); err != nil {
		t.Fatal(err)
	}

	// Direct platform-independent coverage of canonicalDarwinPathCase (exact match & missing child fallback).
	if got := canonicalDarwinPathCase(realHome); filepath.Base(got) != "RealHome" {
		t.Fatalf("canonicalDarwinPathCase(realHome) = %q", got)
	}
	missingChild := filepath.Join(realHome, "DoesNotExist", "Leaf")
	if got := canonicalDarwinPathCase(missingChild); filepath.Base(got) != "Leaf" {
		t.Fatalf("canonicalDarwinPathCase(missingChild) = %q", got)
	}

	// 1. Before vs after creating ~/.gemini/antigravity-cli: agyHomeScope() must remain identical.
	t.Setenv("HOME", realHome)
	t.Setenv("USERPROFILE", realHome)
	scopeBefore := agyHomeScope()
	agyDir := filepath.Join(realHome, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(agyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scopeAfter := agyHomeScope()
	if scopeBefore != scopeAfter {
		t.Fatalf("agyHomeScope changed after directory creation: before=%q after=%q", scopeBefore, scopeAfter)
	}

	// 2. Symlink HOME (with uncreated leaf) & symlink workDir normalize to identical scope/store paths.
	realHome2 := filepath.Join(base, "RealHomeNoLeaf")
	if err := os.MkdirAll(realHome2, 0o755); err != nil {
		t.Fatal(err)
	}
	linkHome2 := filepath.Join(base, "LinkHomeNoLeaf")
	if err := os.Symlink(realHome2, linkHome2); err == nil {
		t.Setenv("HOME", realHome2)
		t.Setenv("USERPROFILE", realHome2)
		sReal := agyHomeScope()
		t.Setenv("HOME", linkHome2)
		t.Setenv("USERPROFILE", linkHome2)
		sLink := agyHomeScope()
		if sReal != sLink {
			t.Fatalf("symlink HOME scope mismatch (uncreated leaf): real=%q link=%q", sReal, sLink)
		}

		realWork := filepath.Join(base, "WorkReal")
		if err := os.MkdirAll(realWork, 0o755); err != nil {
			t.Fatal(err)
		}
		linkWork := filepath.Join(base, "WorkLink")
		if err := os.Symlink(realWork, linkWork); err == nil {
			f1, err1 := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: realWork, Memory: true}, "scope-alias")
			f2, err2 := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: linkWork, Memory: true}, "scope-alias")
			if err1 != nil || err2 != nil {
				t.Fatalf("newAgyForwarder err: %v / %v", err1, err2)
			}
			t.Cleanup(func() { _ = f1.(*agyForwarder).close(); _ = f2.(*agyForwarder).close() })
			if f1.(*agyForwarder).sessions.path != f2.(*agyForwarder).sessions.path {
				t.Fatalf("symlink workDir store path mismatch: %q vs %q", f1.(*agyForwarder).sessions.path, f2.(*agyForwarder).sessions.path)
			}
		}
	}

	// 3. Case-alias normalization on macOS (case-insensitive APFS) & direct case-fold branch test.
	mixedDir := filepath.Join(base, "MixedCaseDir")
	if err := os.MkdirAll(mixedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	aliasDir := filepath.Join(base, "mixedcasedir")
	if info1, e1 := os.Lstat(mixedDir); e1 == nil {
		if info2, e2 := os.Lstat(aliasDir); e2 == nil && os.SameFile(info1, info2) {
			if got := canonicalDarwinPathCase(aliasDir); filepath.Base(got) != "MixedCaseDir" {
				t.Fatalf("canonicalDarwinPathCase(%q) = %q, want basename MixedCaseDir", aliasDir, got)
			}
			if runtime.GOOS == "darwin" {
				f1, err1 := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: mixedDir, Memory: true}, "scope-case")
				f2, err2 := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: aliasDir, Memory: true}, "scope-case")
				if err1 != nil || err2 != nil {
					t.Fatalf("newAgyForwarder case alias err: %v / %v", err1, err2)
				}
				t.Cleanup(func() { _ = f1.(*agyForwarder).close(); _ = f2.(*agyForwarder).close() })
				if f1.(*agyForwarder).sessions.path != f2.(*agyForwarder).sessions.path {
					t.Fatalf("darwin case-alias workDir store path mismatch: %q vs %q", f1.(*agyForwarder).sessions.path, f2.(*agyForwarder).sessions.path)
				}
			}
		}
	}
}

func TestCrossPlatformCoverageAgyRobotTimeoutAndSessionAutoHeal(t *testing.T) {
	clearChannelEnv(t)
	t.Setenv("DWS_CONFIG_DIR", t.TempDir())
	preserveConnectStreamHooks(t)
	connectLockDir = t.TempDir()
	connectDaemonDirOverride = t.TempDir()
	helperSleep = func(time.Duration) {}
	runConnectCardRepair = func(repair func()) { repair() }

	captureDir := t.TempDir()
	mode := "ok_stream"
	var calls atomic.Int32
	var argsMu sync.Mutex
	var recordedArgs [][]string
	testseam.Swap(t, &agyExecCommandContext, func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		calls.Add(1)
		argsMu.Lock()
		recordedArgs = append(recordedArgs, append([]string(nil), args...))
		argsMu.Unlock()
		helperArgs := append([]string{"-test.run=^TestAgyHelperProcess$", "--", "agy-helper", mode, captureDir}, args...)
		return exec.CommandContext(ctx, os.Args[0], helperArgs...)
	})
	snapshotArgsFrom := func(start int) [][]string {
		argsMu.Lock()
		defer argsMu.Unlock()
		out := make([][]string, len(recordedArgs)-start)
		copy(out, recordedArgs[start:])
		return out
	}
	hasConvArg := func(args []string, wantID string) bool {
		idx := slices.Index(args, "--conversation")
		return idx >= 0 && idx+1 < len(args) && args[idx+1] == wantID
	}

	workDir := t.TempDir()
	fwdRaw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: workDir, Memory: true}, "bot-heal-scope")
	if err != nil {
		t.Fatal(err)
	}
	f := fwdRaw.(*agyForwarder)
	const convID = "conv-bot-heal"

	replier := &fakeConnectReplier{events: make(chan struct{}, 16)}
	turnEvents := make(chan struct{}, 16)
	stream := &fakeConnectStreamClient{}
	ctx, cancel := context.WithCancel(context.Background())

	sendSequential := func(handler chatbot.IChatBotMessageHandler, msgID, text string) string {
		msg := connectorMessage(msgID, text)
		msg.ConversationId = convID
		if _, err := handler(context.Background(), msg); err != nil {
			t.Fatalf("handler(%s) err = %v", msgID, err)
		}
		select {
		case <-replier.events:
		case <-time.After(15 * time.Second):
			t.Fatalf("timed out waiting for reply on %s", msgID)
		}
		select {
		case <-turnEvents:
		case <-time.After(15 * time.Second):
			t.Fatalf("timed out waiting for turn completion on %s", msgID)
		}
		replier.mu.Lock()
		defer replier.mu.Unlock()
		return replier.payloads[len(replier.payloads)-1]
	}

	stream.start = func(_ context.Context, handler chatbot.IChatBotMessageHandler) error {
		// Turn 1: create initial session cid1.
		mode = "ok_stream"
		r1 := sendSequential(handler, "m1", "first")
		if !strings.Contains(r1, "first") || f.sessionID(convID) != "11111111-1111-4111-8111-111111111111" {
			t.Fatalf("turn 1 failed: reply=%q cid=%q", r1, f.sessionID(convID))
		}

		// Turn 2: stale session reported in result frame -> auto-heals once to cid2 (+2 calls: old ID, then fresh).
		before2 := calls.Load()
		argsStart2 := int(before2)
		mode = "not_found_if_resumed"
		r2 := sendSequential(handler, "m2", "heal-result")
		if r2 != "recreated-fresh" || f.sessionID(convID) != "99999999-9999-4999-8999-999999999999" {
			t.Fatalf("turn 2 result auto-heal failed: reply=%q cid=%q", r2, f.sessionID(convID))
		}
		turn2Args := snapshotArgsFrom(argsStart2)
		if calls.Load() != before2+2 || len(turn2Args) != 2 || !hasConvArg(turn2Args[0], "11111111-1111-4111-8111-111111111111") || slices.Contains(turn2Args[1], "--conversation") {
			t.Fatalf("turn 2 expected +2 calls (old cid1 then fresh), got delta=%d args=%v", calls.Load()-before2, turn2Args)
		}

		// Turn 3: stale session reported on stderr without result -> auto-heals once to cid3 (+2 calls: old ID, then fresh).
		before3 := calls.Load()
		argsStart3 := int(before3)
		mode = "missing_result_not_found_stderr"
		r3 := sendSequential(handler, "m3", "heal-stderr")
		if r3 != "recreated-from-stderr" || f.sessionID(convID) != "88888888-8888-4888-8888-888888888881" {
			t.Fatalf("turn 3 stderr auto-heal failed: reply=%q cid=%q", r3, f.sessionID(convID))
		}
		turn3Args := snapshotArgsFrom(argsStart3)
		if calls.Load() != before3+2 || len(turn3Args) != 2 || !hasConvArg(turn3Args[0], "99999999-9999-4999-8999-999999999999") || slices.Contains(turn3Args[1], "--conversation") {
			t.Fatalf("turn 3 expected +2 calls (old cid2 then fresh), got delta=%d args=%v", calls.Load()-before3, turn3Args)
		}

		// Turn 4: robot turn times out -> connectTurnFailureReply resets session mapping (in-memory & on-disk).
		f.timeout = 250 * time.Millisecond
		mode = "hang_with_running_tool"
		r4 := sendSequential(handler, "m4", "hang")
		if !strings.Contains(r4, "回复超时") || !strings.Contains(r4, "已自动重置会话") {
			t.Fatalf("turn 4 timeout reply unexpected: %q", r4)
		}
		if f.sessionID(convID) != "" {
			t.Fatalf("turn 4 timeout did not reset session mapping, got %q", f.sessionID(convID))
		}
		persisted, err := os.ReadFile(f.sessions.path)
		if err == nil && strings.Contains(string(persisted), "88888888-8888-4888-8888-888888888881") {
			t.Fatalf("turn 4 timeout left stale session on disk: %s", string(persisted))
		}

		// Turn 5: next turn starts fresh with NO --conversation flag.
		f.timeout = 0
		mode = "ok_stream"
		r5 := sendSequential(handler, "m5", "fresh-after-timeout")
		if !strings.Contains(r5, "fresh-after-timeout") {
			t.Fatalf("turn 5 failed: %q", r5)
		}
		rec := readLastAgyRecord(t, captureDir)
		if slices.Contains(rec.Args, "--conversation") {
			t.Fatalf("turn 5 after timeout reset must not pass --conversation: %v", rec.Args)
		}

		cancel()
		return nil
	}

	newConnectStreamClient = func(string, string, time.Duration) connectStreamClient { return stream }
	newConnectChatReplier = func() connectChatReplier { return replier }
	newConnectMediaClient = func(string, string) connectMediaClient { return &fakeConnectMedia{} }
	extras := &connectExtras{onTurnDone: func() { turnEvents <- struct{}{} }}
	if err := runStreamConnector(ctx, "agy", "client-agy-heal", "secret", f, nil, extras); err != nil {
		t.Fatalf("runStreamConnector() error = %v", err)
	}

	// Second failure during implicit auto-heal must still clear the stale session ID (never leave dirty mapping).
	fwd2Raw, err := newAgyForwarder("agy", 0, connectAgentOptions{WorkDir: workDir, Memory: true}, "bot-heal-fail2")
	if err != nil {
		t.Fatal(err)
	}
	f2 := fwd2Raw.(*agyForwarder)
	t.Cleanup(func() { _ = f2.close() })
	f2.saveSessionID("conv-fail2", "11111111-1111-4111-8111-111111111111")
	calls.Store(0)
	mode = "missing_result_not_found_always_fail"
	if _, err := f2.forward(context.Background(), "conv-fail2", "retry-fail"); agyError(err) == nil || calls.Load() != 2 {
		t.Fatalf("recreate second failure got err=%v calls=%d, want error with 2 calls", err, calls.Load())
	}
	if f2.sessionID("conv-fail2") != "" {
		t.Fatalf("recreate second failure left stale session ID: %q", f2.sessionID("conv-fail2"))
	}
}
