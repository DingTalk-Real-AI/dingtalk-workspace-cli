// Copyright 2026 Alibaba Group
// Licensed under the Apache License, Version 2.0 (the "License");

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/helpers"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
	"github.com/spf13/cobra"
)

func TestCrossPlatformCoverageContextCompleteManifestReferences(t *testing.T) {
	for _, source := range []string{
		`{"sourceType":"DOCUMENT","platform":"DINGTALK","externalSourceId":"doc"}`,
		`{"sourceType":"KNOWLEDGE_BASE","platform":"DINGTALK","externalSourceId":"space"}`,
		`{"sourceType":"DOCUMENT_DIRECTORY","platform":"DINGTALK","externalSourceId":"root","selection":{"workspaceKey":"space"}}`,
		`{"sourceType":"IM","platform":"DINGTALK","externalSourceId":"cid"}`,
		`{"sourceType":"FLASH_NOTE","platform":"DINGTALK","memberIds":["transcript"]}`,
		`{"sourceType":"TODO","platform":"DINGTALK","memberIds":["123"]}`,
		`{"sourceType":"MAIL","platform":"DINGTALK","externalSourceId":"box","selection":{"folderIds":"[\"folder\"]"}}`,
		`{"sourceType":"CALENDAR","platform":"DINGTALK","calendarEvents":[{"calendarId":"c","eventId":"e"}]}`,
		`{"sourceType":"APPROVAL","platform":"DINGTALK","approvalInstances":[{"processInstanceId":"instance"}]}`,
		`{"sourceType":"DOCUMENT","platform":"BUSINESS_SYSTEM","externalSourceId":"business"}`,
		`{"sourceType":"DOCUMENT","platform":"DINGTALK","accessMode":"PUBLIC_PUBLISHED","publicLink":{"url":"https://published.example/doc"}}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"WIKI","resources":[{"id":"wiki"}]}}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"DOCUMENT","resources":[{"id":"doc","documentType":"docx"}]}}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"CHAT","resources":[{"id":"chat","chatType":"GROUP"}]}}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"MINUTES","resources":[{"id":"minute"}]}}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"CALENDAR","resources":[{"id":"event","calendarId":"calendar"}]}}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"CALENDAR","calendarRanges":[{"calendarId":"c","startDateTime":"2026-01-01T00:00:00Z","endDateTime":"2026-02-01T00:00:00Z"}]}}`,
	} {
		t.Run(source, func(t *testing.T) {
			refs, err := contextReadSources(contextManifest(t, "["+source+"]"))
			if err != nil || len(refs) != 1 {
				t.Fatal(refs, err)
			}
			var expected map[string]any
			_ = json.Unmarshal([]byte(source), &expected)
			got, _ := json.Marshal(refs[0])
			want, _ := json.Marshal(expected)
			if !bytes.Equal(got, want) {
				t.Fatalf("changed source: %s", got)
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteFeishuMissingReferenceIsNotLocallyValid(t *testing.T) {
	for _, source := range []string{
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"WIKI","resources":[{}]}}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"CALENDAR","resources":[{"id":"event"}]}}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"CALENDAR","calendarRanges":[{}]}}`,
		`{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU","feishuArchive":{"resourceDomain":"DOCUMENT|WIKI","resources":[{"id":"resource"}]}}`,
	} {
		t.Run(source, func(t *testing.T) {
			if _, err := contextReadSources(contextManifest(t, "["+source+"]")); err == nil {
				t.Fatal("missing reference accepted")
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteManifestRejectsInvalidInput(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{}`, `[null]`, `[{}]`, `[] {}`, `[{"sourceType":"IM","sourceType":"MAIL"}]`, `[{"sourceType":"IM","platform":"DINGTALK","externalSourceId":"c","uid":123}]`, `[{"sourceType":"IM","platform":"DINGTALK","externalSourceId":"c","objects":[{}]}]`, `[{"sourceType":"IM","platform":"DINGTALK","externalSourceId":"c","selection":{"accessToken":"secret"}}]`, `[{"sourceType":"IM","platform":"LOCAL","externalSourceId":"c"}]`, `[{"sourceType":"FEISHU_ARCHIVE","platform":"FEISHU"}]`, `[{"sourceType":"LOCAL_FILE","platform":"LOCAL"}]`, `[{"sourceType":"DOCUMENT","platform":"BUSINESS_SYSTEM","externalSourceId":"b"},{"sourceType":"IM","platform":"DINGTALK","externalSourceId":"c"}]`, `[{"sourceType":"IM","platform":"DINGTALK","externalSourceId":"c"},{"sourceType":"IM","platform":"DINGTALK","externalSourceId":"c"}]`, strings.Repeat(" ", 4<<20+1)} {
		t.Run(raw[:min(len(raw), 90)], func(t *testing.T) {
			if _, err := contextReadSources(contextManifest(t, raw)); err == nil {
				t.Fatal("invalid source accepted")
			}
		})
	}
	if _, err := contextReadSources(t.TempDir()); err == nil {
		t.Fatal("directory accepted")
	}
	if _, err := contextReadSources("/missing/context-sources.json"); err == nil {
		t.Fatal("missing file accepted")
	}
}

func contextUploadMeta() map[string]any {
	return map[string]any{"credentialsAvailable": true, "expiresAt": 1 << 60, "uploadType": "OSS_PRESIGNED_PUT", "uploadUrl": "https://sh-dualstack.trans.dingtalk.com/object?signature=secret", "uploadHeaders": map[string]any{"Content-Type": "text/plain"}}
}

func TestCrossPlatformCoverageContextNativeUploadBareEndpoint(t *testing.T) {
	for _, endpoint := range []string{"oss-cn-zhangjiakou.aliyuncs.com", "bucket.oss-cn-zhangjiakou.aliyuncs.com"} {
		t.Run(endpoint, func(t *testing.T) {
			meta := contextUploadMeta()
			meta["uploadType"] = "STS_SIGNATURE"
			meta["cloudUploadInfo"] = map[string]any{"stsSignatureInfo": map[string]any{
				"endPoint": endpoint, "bucket": "bucket", "objectKey": "dir/object",
				"accessKeyId": "ak", "accessKeySecret": "key", "accessToken": "sts",
			}}
			called := false
			err := contextTransferUpload(context.Background(), contextUploadInput{
				Reader: strings.NewReader("# Fixture"), Size: 9, Name: "fixture.md", ContentType: "text/markdown",
			}, meta, func(req *http.Request) (*http.Response, error) {
				called = true
				body, err := io.ReadAll(req.Body)
				if err != nil || string(body) != "# Fixture" || req.URL.Scheme != "https" || req.URL.Host != "bucket.oss-cn-zhangjiakou.aliyuncs.com" || req.URL.Path != "/dir/object" {
					t.Fatalf("native upload URL/body incorrect: %v, %q, %v", req.URL, body, err)
				}
				if !strings.HasPrefix(req.Header.Get("Authorization"), "OSS ak:") || req.Header.Get("x-oss-security-token") != "sts" || req.Header.Get("Content-Type") != "text/markdown" {
					t.Fatal("native upload lost OSS signing or MIME")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			if err != nil || !called {
				t.Fatalf("native bare endpoint upload: %v; dispatched = %v", err, called)
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteUploadTransportModes(t *testing.T) {
	for _, mode := range []string{"OSS_PRESIGNED_PUT", "OSS_POST", "STS_SIGNATURE"} {
		t.Run(mode, func(t *testing.T) {
			meta := contextUploadMeta()
			meta["uploadType"] = mode
			if mode == "OSS_POST" {
				meta["uploadFields"] = map[string]any{"key": "object", "Signature": "secret"}
			}
			if mode == "STS_SIGNATURE" {
				meta["cloudUploadInfo"] = map[string]any{"stsSignatureInfo": map[string]any{"endPoint": "https://oss-cn-zhangjiakou.aliyuncs.com", "bucket": "bucket", "objectKey": "dir/object", "accessKeyId": "ak", "accessKeySecret": "key", "accessToken": "sts"}}
			}
			err := contextTransferUpload(context.Background(), contextUploadInput{Reader: strings.NewReader("hello"), Size: 5, Name: "local.txt", ContentType: "text/plain"}, meta, func(req *http.Request) (*http.Response, error) {
				if req.Header.Get("Cookie") != "" || strings.HasPrefix(req.Header.Get("Authorization"), "Bearer ") {
					t.Fatal("business credentials leaked")
				}
				if mode == "OSS_POST" {
					_, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
					if err != nil {
						t.Fatal(err)
					}
					reader := multipart.NewReader(req.Body, params["boundary"])
					form, err := reader.ReadForm(1024)
					if err != nil {
						t.Fatal(err)
					}
					defer form.RemoveAll()
					if form.Value["Signature"][0] != "secret" {
						t.Fatal(form.Value)
					}
					f, err := form.File["file"][0].Open()
					if err != nil {
						t.Fatal(err)
					}
					defer f.Close()
					b, _ := io.ReadAll(f)
					if string(b) != "hello" {
						t.Fatal(string(b))
					}
				} else {
					b, _ := io.ReadAll(req.Body)
					if string(b) != "hello" || req.ContentLength != 5 {
						t.Fatal(string(b), req.ContentLength)
					}
				}
				if mode == "STS_SIGNATURE" && (req.URL.Host != "bucket.oss-cn-zhangjiakou.aliyuncs.com" || !strings.HasPrefix(req.Header.Get("Authorization"), "OSS ak:") || req.Header.Get("x-oss-security-token") != "sts") {
					t.Fatal("bad native signature")
				}
				return &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextUploadDestinationDomains(t *testing.T) {
	for _, tc := range []struct {
		host    string
		allowed bool
	}{
		{"dingtalk.com", true},
		{"sh-dualstack.trans.dingtalk.com", true},
		{"aliyuncs.com", true},
		{"new-bucket.oss-cn-shanghai.aliyuncs.com", true},
		{"OSS-CN-SHANGHAI.ALIYUNCS.COM.", true},
		{"dingtalk.com.example", false},
		{"notaliyuncs.com", false},
		{"127.0.0.1", false},
		{"[::1]", false},
	} {
		for _, mode := range []string{"OSS_PRESIGNED_PUT", "OSS_POST", "STS_SIGNATURE"} {
			t.Run(mode+"/"+tc.host, func(t *testing.T) {
				meta := contextUploadMeta()
				meta["uploadType"] = mode
				meta["uploadUrl"] = "https://" + tc.host + "/object?signature=synthetic"
				switch mode {
				case "OSS_POST":
					meta["uploadFields"] = map[string]string{"key": "object", "Signature": "synthetic"}
				case "STS_SIGNATURE":
					// STS expects a DNS endpoint that can be combined with a bucket.
					if strings.HasPrefix(tc.host, "[") {
						return
					}
					meta["cloudUploadInfo"] = map[string]any{"stsSignatureInfo": map[string]any{
						"endPoint": tc.host, "bucket": "new-bucket", "objectKey": "object",
						"accessKeyId": "synthetic-ak", "accessKeySecret": "synthetic-secret", "accessToken": "synthetic-token",
					}}
				}
				called := false
				input := contextUploadInput{Reader: strings.NewReader("x"), Size: 1, Name: "file.txt", ContentType: "text/plain"}
				err := contextTransferUpload(context.Background(), input, meta, func(req *http.Request) (*http.Response, error) {
					called = true
					if !tc.allowed {
						t.Fatal("sent a request to a disallowed domain")
					}
					if mode != "STS_SIGNATURE" && req.URL.RawQuery != "signature=synthetic" {
						t.Fatal("signature query was changed")
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
				})
				if tc.allowed {
					if err != nil || !called {
						t.Fatalf("trusted destination rejected: %v", err)
					}
				} else if err != contextUploadFailure("upload endpoint domain not allowed") || called {
					t.Fatalf("expected domain rejection, got: %v", err)
				}
			})
		}
	}
}

func TestCrossPlatformCoverageContextCompleteUploadTransportRejectsUnsafeResponses(t *testing.T) {
	for _, change := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"missing credentials", func(m map[string]any) { delete(m, "credentialsAvailable") }},
		{"expired", func(m map[string]any) { m["expiresAt"] = 1 }},
		{"insecure url", func(m map[string]any) { m["uploadUrl"] = "http://upload.example" }},
		{"url userinfo", func(m map[string]any) { m["uploadUrl"] = "https://user:password@upload.example" }},
		{"url fragment", func(m map[string]any) { m["uploadUrl"] = "https://upload.example/#fragment" }},
		{"malformed url", func(m map[string]any) { m["uploadUrl"] = "%" }},
		{"unknown protocol", func(m map[string]any) { m["uploadType"] = "UNKNOWN" }},
		{"missing form", func(m map[string]any) { m["uploadType"] = "OSS_POST" }},
		{"cookie", func(m map[string]any) { m["uploadHeaders"] = map[string]string{"Cookie": "secret"} }},
		{"native missing", func(m map[string]any) { m["uploadType"] = "STS_SIGNATURE" }},
		{"native bad endpoint", func(m map[string]any) {
			m["uploadType"] = "STS_SIGNATURE"
			m["cloudUploadInfo"] = map[string]any{"stsSignatureInfo": map[string]any{"endPoint": "%"}}
		}},
		{"native missing object", func(m map[string]any) {
			m["uploadType"] = "STS_SIGNATURE"
			m["cloudUploadInfo"] = map[string]any{"stsSignatureInfo": map[string]any{"endPoint": "https://oss-cn-zhangjiakou.aliyuncs.com"}}
		}},
		{"native missing key", func(m map[string]any) {
			m["uploadType"] = "STS_SIGNATURE"
			m["cloudUploadInfo"] = map[string]any{"stsSignatureInfo": map[string]any{"endPoint": "https://bucket.oss-cn-zhangjiakou.aliyuncs.com", "bucket": "bucket", "objectKey": "object"}}
		}},
	} {
		t.Run(change.name, func(t *testing.T) {
			m := contextUploadMeta()
			change.mutate(m)
			err := contextTransferUpload(context.Background(), contextUploadInput{}, m, func(*http.Request) (*http.Response, error) {
				t.Fatal("invalid metadata submitted bytes")
				return nil, nil
			})
			if err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatal(err)
			}
		})
	}
	for _, status := range []int{302, 403, 500} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			err := contextTransferUpload(context.Background(), contextUploadInput{}, contextUploadMeta(), func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("secret"))}, nil
			})
			if err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatal(err)
			}
		})
	}
	if err := contextTransferUpload(context.Background(), contextUploadInput{}, contextUploadMeta(), func(*http.Request) (*http.Response, error) { return nil, errors.New("secret URL") }); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal(err)
	}
	if err := contextTransferUpload(context.Background(), contextUploadInput{}, contextUploadMeta(), func(*http.Request) (*http.Response, error) { return nil, nil }); err == nil {
		t.Fatal("nil response accepted")
	}
}

func TestContextUploadClientTimeout(t *testing.T) {
	previous := helpers.FilePutClientTimeout()
	t.Cleanup(func() { helpers.SetFilePutClientTimeout(previous) })

	for _, tc := range []struct {
		seconds string
		want    time.Duration
	}{
		{"", 30 * time.Minute},
		{"600", 30 * time.Minute},
		{"1800", 30 * time.Minute},
		{"3600", time.Hour},
		{"90000", 24 * time.Hour},
	} {
		root := newRootCommandWithAssembly(nil, nil, func(root *cobra.Command) {
			root.AddCommand(&cobra.Command{Use: "ec-upload-probe", Run: func(*cobra.Command, []string) {}})
		})
		args := []string{"ec-upload-probe"}
		if tc.seconds != "" {
			args = append(args, "--timeout", tc.seconds)
		}
		root.SetArgs(args)
		if _, err := corecmd.ExecuteCForTest(root); err != nil {
			t.Fatal(err)
		}
		for _, tr := range []http.RoundTripper{nil, &http.Transport{MaxIdleConnsPerHost: 5}} {
			client := newContextUploadClient(tr)
			if client.Timeout != tc.want || client.Transport != tr {
				t.Fatalf("args %v, transport %T: got timeout %v, transport %T; want %v and original transport", args, tr, client.Timeout, client.Transport, tc.want)
			}
		}
	}
}

func TestCrossPlatformCoverageContextCompleteDefaultUploaderDoesNotFollowRedirects(t *testing.T) {
	calls := 0
	testseam.Swap(t, &http.DefaultTransport, http.RoundTripper(apiRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://other.example/"}}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	})))
	if err := contextSendUpload(context.Background(), contextUploadInput{Reader: strings.NewReader("x"), Size: 1}, contextUploadMeta()); err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
}

func TestCrossPlatformCoverageContextCompleteCapabilitiesAndOperationCommands(t *testing.T) {
	for _, which := range []string{"capabilities", "operation"} {
		t.Run(which, func(t *testing.T) {
			r := &contextRuntime{sessionFn: func(_ context.Context, _ string, scope []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					if which == "capabilities" {
						if tool != "context_file_capabilities" || len(args) != 0 {
							t.Fatal(tool, args)
						}
						return contextTestResult(t, contextTestCapabilities()), nil
					}
					if tool != "context_file_operation_get" || args["operationId"] != "op_1" {
						t.Fatal(tool, args)
					}
					return contextTestResult(t, map[string]any{"operationId": "op_1", "phase": "RUNNING"}), nil
				}}, nil
			}}
			c := newContextFileCapabilitiesCommand(r)
			if which == "operation" {
				c = newContextFileOperationCommand(r)
				c.SetArgs([]string{"--operation-id", "op_1"})
			}
			if err := corecmd.ExecuteForTest(c); err != nil {
				t.Fatal(err)
			}
			var b bytes.Buffer
			c.SetOut(&b)
			_, _, _ = output.EmitStoredResult(c)
			if !strings.Contains(b.String(), `"result"`) {
				t.Fatal(b.String())
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteFileOperationFailureIsNotSuccess(t *testing.T) {
	for _, result := range []map[string]any{{}, {"operationId": "op; injected command", "phase": "PENDING"}, {"operationId": "op", "phase": "FAILED", "errorCode": "CONVERT_FAILED"}} {
		t.Run(stringMapValue(result, "phase"), func(t *testing.T) {
			if _, err := contextFileOperationResult(result); err == nil {
				t.Fatal("failure accepted")
			}
		})
	}
}

func TestCrossPlatformCoverageContextCompleteFileOperationTerminatesWithoutClaimingLearningReady(t *testing.T) {
	result, err := contextFileOperationResult(map[string]any{"operationId": "op-done", "phase": "SUCCEEDED"})
	if err != nil || result.Outcome() != "success" {
		t.Fatalf("completed file operation must stop polling: %v, %v", result, err)
	}
	data := result.Data().(map[string]any)
	if data["learningReady"] != false {
		t.Fatalf("upload operation must not claim learning READY: %v", data)
	}
	if _, err := contextFileOperationResult(map[string]any{"operationId": "op-unknown", "phase": "unrecognized"}); err == nil {
		t.Fatal("unknown phase must not become a pollable operation")
	}
}

func TestCrossPlatformCoverageContextCompleteAdmissionRejectsUnavailableAndLimits(t *testing.T) {
	for _, mutate := range []func(map[string]any){
		func(m map[string]any) { m["uploadAvailable"] = false },
		func(m map[string]any) { m["learningAvailable"] = false },
		func(m map[string]any) { m["maxFileBytes"] = 1 },
	} {
		m := contextTestCapabilities()
		mutate(m)
		if err := contextFileAdmission(m, contextUploadInput{Name: "local.txt", Size: 10}); err == nil {
			t.Fatal(m)
		}
	}
	for _, mutate := range []func(map[string]any){
		func(m map[string]any) { delete(m, "formatLimits") },
		func(m map[string]any) { m["formatLimits"] = []any{} },
		func(m map[string]any) { m["formatLimits"] = []any{"bad", map[string]any{"extensions": []any{"pdf"}}} },
		func(m map[string]any) {
			m["formatLimits"] = []any{map[string]any{"extensions": []any{"txt"}, "maxBytes": 2, "uploadAvailable": false}}
		},
	} {
		m := contextTestCapabilities()
		mutate(m)
		if err := contextFileAdmission(m, contextUploadInput{Name: "local.txt", Size: 10}); err != nil {
			t.Fatalf("format capability field must not block upload admission: %v (%v)", err, m)
		}
	}
}

func TestCrossPlatformCoverageContextCompleteLocalFilesRejectNonFiles(t *testing.T) {
	for _, path := range []string{t.TempDir(), "/missing/file"} {
		t.Run(path, func(t *testing.T) {
			_, err := (&contextRuntime{}).uploadContextFile(context.Background(), map[string]any{"file": path})
			if err == nil {
				t.Fatal("invalid file accepted")
			}
		})
	}
	p := contextManifest(t, "")
	_, err := (&contextRuntime{}).uploadContextFile(context.Background(), map[string]any{"file": p})
	if err == nil {
		t.Fatal("empty file accepted")
	}
}

func TestCrossPlatformCoverageContextCompleteOptionalScopeIsPassed(t *testing.T) {
	r := &contextRuntime{sessionFn: func(_ context.Context, _ string, scope []string) (contextSession, error) {
		if len(scope) != 1 || scope[0] != "cs_example" {
			t.Fatal(scope)
		}
		return contextSession{invoke: func(_ context.Context, _ string, args map[string]any) (transport.ToolCallResult, error) {
			if args["contextSetId"] != "cs_example" {
				t.Fatal(args)
			}
			return contextTestResult(t, contextTestCapabilities()), nil
		}}, nil
	}}
	c := newContextFileCapabilitiesCommand(r)
	c.SetArgs([]string{"--context-set", "cs_example"})
	if err := corecmd.ExecuteForTest(c); err != nil {
		t.Fatal(err)
	}
}

func TestCrossPlatformCoverageContextCompleteUnknownMimePreviewDoesNotUseNetwork(t *testing.T) {
	path := contextManifest(t, "contents")
	newPath := path + ".unknown"
	if err := os.Rename(path, newPath); err != nil {
		t.Fatal(err)
	}
	result, err := (&contextRuntime{flags: &GlobalFlags{DryRun: true}}).uploadContextFile(context.Background(), map[string]any{"file": newPath})
	if err != nil || result == nil {
		t.Fatal(result, err)
	}
}

func TestCrossPlatformCoverageContextCompleteTransportRejectsInvalidContext(t *testing.T) {
	if err := contextTransferUpload(nil, contextUploadInput{}, contextUploadMeta(), func(*http.Request) (*http.Response, error) { t.Fatal("invalid context submitted"); return nil, nil }); err == nil {
		t.Fatal("nil context accepted")
	}
}

func TestCrossPlatformCoverageContextCompleteCreateCommandPropagatesManifestFailure(t *testing.T) {
	c := newContextSetCreateCommand(&contextRuntime{})
	c.SetIn(strings.NewReader("yes\n"))
	c.SetArgs([]string{"--name", "Missing", "--sources-file", "missing"})
	if err := corecmd.ExecuteForTest(c); err == nil {
		t.Fatal("invalid manifest reached create")
	}
}
