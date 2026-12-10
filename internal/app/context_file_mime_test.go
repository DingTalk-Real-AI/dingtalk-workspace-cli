// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextFileUploadDeclaredMIME(t *testing.T) {
	for _, tc := range []struct{ name, contentType string }{
		{"fixture.md", "text/markdown"},
		{"fixture.markdown", "text/markdown"},
		{"fixture.MD", "text/markdown"},
		{"fixture.txt", "text/plain"},
		{"fixture.pdf", "application/pdf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(path, []byte("synthetic fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			transferred, completed := false, false
			r := &contextRuntime{
				transfer: func(_ context.Context, input contextUploadInput, _ map[string]any) error {
					body, err := io.ReadAll(input.Reader)
					if err != nil || string(body) != "synthetic fixture" || input.ContentType != tc.contentType {
						t.Fatalf("transfer type=%q body=%q err=%v", input.ContentType, body, err)
					}
					transferred = true
					return nil
				},
				sessionFn: func(context.Context, string, []string) (contextSession, error) {
					return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
						switch tool {
						case "context_file_capabilities":
							caps := contextTestCapabilities()
							caps["formatLimits"].([]any)[0].(map[string]any)["extensions"] = []any{strings.TrimPrefix(strings.ToLower(filepath.Ext(tc.name)), ".")}
							return contextTestResult(t, caps), nil
						case "context_file_upload_init":
							if args["declaredContentType"] != tc.contentType {
								t.Fatalf("declaredContentType=%q; backend requires %q", args["declaredContentType"], tc.contentType)
							}
							return contextTestResult(t, map[string]any{"uploadId": "u_mime", "operationId": "op_mime", "credentialsAvailable": true}), nil
						case "context_file_upload_complete":
							if !transferred {
								t.Fatal("completed before transfer")
							}
							completed = true
							return contextTestResult(t, map[string]any{"operationId": "op_mime", "phase": "SUCCEEDED"}), nil
						default:
							t.Fatalf("unexpected call %s", tool)
							return transport.ToolCallResult{}, nil
						}
					}}, nil
				},
			}
			cmd := newContextFileUploadCommand(r)
			cmd.SetIn(strings.NewReader("yes\n"))
			cmd.SetArgs([]string{"--context-set", "cs_mime_fixture", "--file", path})
			if err := corecmd.ExecuteForTest(cmd); err != nil {
				t.Fatal(err)
			}
			if !transferred || !completed {
				t.Fatal("upload did not complete")
			}
		})
	}
}

func TestCrossPlatformCoverageContextFileUploadSafeTransferDiagnostic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.txt")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
			if tool == "context_file_capabilities" {
				return contextTestResult(t, contextTestCapabilities()), nil
			}
			if tool != "context_file_upload_init" {
				t.Fatal("must not complete an unconfirmed upload", tool)
			}
			return contextTestResult(t, map[string]any{
				"uploadId": "u_diagnostic", "operationId": "op_diagnostic", "credentialsAvailable": true,
				"expiresAt": 1 << 60, "uploadType": "STS_SIGNATURE",
				"cloudUploadInfo": map[string]any{"stsSignatureInfo": map[string]any{"endPoint": "https://user:secret-never-print@", "accessKeySecret": "secret-never-print"}},
			}), nil
		}}, nil
	}}
	_, err := r.uploadContextFile(context.Background(), map[string]any{"contextSetId": "cs_diagnostic", "file": path})
	if err == nil || !strings.Contains(err.Error(), "native upload endpoint invalid") || !strings.Contains(err.Error(), "op_diagnostic") || strings.Contains(err.Error(), "secret-never-print") {
		t.Fatalf("missing safe diagnostic or leaked credentials: %v", err)
	}
}

func TestCrossPlatformCoverageContextFileSTSEndpoint(t *testing.T) {
	for _, tc := range []struct {
		endpoint string
		valid    bool
	}{
		{"oss-cn-hangzhou.aliyuncs.com", true},
		{"https://oss-cn-hangzhou.aliyuncs.com", true},
		{"https://bucket.oss-cn-hangzhou.aliyuncs.com/", true},
		{"http://oss-cn-hangzhou.aliyuncs.com", false},
		{"https://user:secret@oss-cn-hangzhou.aliyuncs.com", false},
		{"https://oss-cn-hangzhou.aliyuncs.com/path", false},
		{"https://oss-cn-hangzhou.aliyuncs.com?secret=value", false},
		{"https://oss-cn-hangzhou.aliyuncs.com#secret", false},
		{"", false},
	} {
		t.Run(tc.endpoint, func(t *testing.T) {
			meta := map[string]any{
				"credentialsAvailable": true, "expiresAt": 1 << 60, "uploadType": "STS_SIGNATURE",
				"cloudUploadInfo": map[string]any{"stsSignatureInfo": map[string]any{
					"endPoint": tc.endpoint, "bucket": "bucket", "objectKey": "dir/fixture.txt",
					"accessKeyId": "synthetic-ak", "accessKeySecret": "synthetic-secret", "accessToken": "synthetic-sts",
				}},
			}
			called := false
			err := contextTransferUpload(context.Background(), contextUploadInput{Reader: strings.NewReader("fixture"), Name: "fixture.txt", Size: 7, ContentType: "text/plain"}, meta, func(req *http.Request) (*http.Response, error) {
				called = true
				if !tc.valid || req.URL.String() != "https://bucket.oss-cn-hangzhou.aliyuncs.com/dir/fixture.txt" || req.Header.Get("x-oss-security-token") != "synthetic-sts" || !strings.HasPrefix(req.Header.Get("Authorization"), "OSS synthetic-ak:") {
					t.Fatalf("unexpected native upload request: %s", req.URL.Redacted())
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			if (err == nil) != tc.valid || called != tc.valid {
				t.Fatalf("called=%v err=%v valid=%v", called, err, tc.valid)
			}
		})
	}
}
