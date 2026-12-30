// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0

package minutes

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	_ "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/shortcut/smart" // +transcript and +detail
)

func TestCrossPlatformCoverageMinutesTranscriptTail(t *testing.T) {
	const tool = "minutes/get_minutes_transcription"
	for _, cmd := range []string{"+transcript", "+detail", "+export-pack"} {
		t.Run(cmd, func(t *testing.T) {
			caller := &minutesE2ECaller{responses: map[string][]string{tool: {
				`{"result":{"paragraphList":[{"paragraphId":"p1"}],"nextToken":"n2"}}`,
				`{"result":{"paragraphList":[{"paragraphId":"p2"}]}}`,
			}}}
			args := []string{"minutes", cmd, "--id", "u1"}
			if cmd != "+transcript" {
				args = append(args, "--artifacts", "transcript")
			}
			if cmd == "+export-pack" {
				t.Chdir(t.TempDir())
				args = append(args, "--output", "pack")
			}
			data, raw, err := runMinutesAlignmentCLI(t, caller, args...)
			if err != nil || data["complete"] != true || caller.counts[tool] != 2 || caller.arguments[tool][1]["nextToken"] != "n2" {
				t.Fatalf("data=%v calls=%v err=%v", data, caller.arguments, err)
			}
			var transcript map[string]any
			switch cmd {
			case "+transcript":
				transcript = data
				if meta := minutesPaginationFromOutput(t, raw); meta["endpoint_exhausted"] != true || meta["next_token"] != nil {
					t.Fatalf("pagination=%v", meta)
				}
			case "+detail":
				transcript, _ = data["transcript"].(map[string]any)
			case "+export-pack":
				body, err := os.ReadFile("pack/transcript.json")
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(body, &transcript); err != nil {
					t.Fatal(err)
				}
			}
			if transcript["complete"] != true || transcript["paragraphCount"] != float64(2) || transcript["stopReason"] != "complete" {
				t.Fatalf("transcript=%v", transcript)
			}
		})
	}
}

func TestCrossPlatformCoverageMinutesTranscriptFailures(t *testing.T) {
	const tool = "minutes/get_minutes_transcription"
	caller := &minutesE2ECaller{responses: map[string][]string{tool: {`{"success":false,"code":"PAT_NO_PERMISSION"}`}}}
	_, raw, err := runMinutesAlignmentCLI(t, caller, "minutes", "+transcript", "--id", "u1")
	var permission apperrors.RawStderrError
	var failure *helpers.PagedReadFailure
	if !errors.As(err, &permission) || apperrors.ExitCode(err) != apperrors.ExitCodePermission || errors.As(err, &failure) || raw != "" || caller.counts[tool] != 1 {
		t.Fatalf("first page permission failure: output=%q err=%v", raw, err)
	}
	var body map[string]any
	if json.Unmarshal([]byte(permission.RawStderr()), &body) != nil || body["code"] != "PAT_NO_PERMISSION" {
		t.Fatalf("permission error changed: %v", err)
	}

	interrupted := apperrors.NewAPI("interrupted")
	caller = &minutesE2ECaller{
		responses:  map[string][]string{tool: {`{"result":{"paragraphList":[{"paragraphId":"p1"}],"hasNext":true,"nextToken":"n2"}}`}},
		failAt:     map[string]int{tool: 2},
		failErrors: map[string]error{tool: interrupted},
	}
	_, raw, err = runMinutesAlignmentCLI(t, caller, "minutes", "+transcript", "--id", "u1")
	if !errors.Is(err, interrupted) || !errors.As(err, &failure) || apperrors.ExitCode(err) != 1 || raw != "" {
		t.Fatalf("second page failure: output=%q err=%v", raw, err)
	}
	partial := failure.PartialResult
	if partial["complete"] != false || partial["paragraphCount"] != 1 || partial["nextToken"] != "n2" || partial["failurePage"] != 2 {
		t.Fatalf("partialResult=%v", partial)
	}
}
