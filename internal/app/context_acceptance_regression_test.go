package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/transport"
)

func TestCrossPlatformCoverageContextAcceptanceScopedWaitAcceptsPublishedSource(t *testing.T) {
	for _, root := range []string{"READY", "LEARNING"} {
		t.Run(root, func(t *testing.T) {
			source := contextReadySourceForTest()
			source["algorithmStatus"] = "SUCCEEDED"
			source["sourceScopeId"] = "source-1"
			r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"status": root, "sources": []any{source}, "hasMore": false}), nil
				}}, nil
			}}
			result, err := r.waitSourceStatus(context.Background(), learningSetID, []string{"source-1"}, time.Millisecond)
			if err != nil {
				t.Fatal(err)
			}
			if result.Outcome() != output.OutcomeSuccess {
				t.Fatalf("published source did not converge: %v", result)
			}
		})
	}
}

func TestCrossPlatformCoverageContextAcceptanceMarkdownUsesStableMIME(t *testing.T) {
	for _, ext := range []string{"md", "markdown", "MD"} {
		t.Run(ext, func(t *testing.T) {
			name := filepath.Join(t.TempDir(), "fixture."+ext)
			if err := os.WriteFile(name, []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
			transferred := false
			r := &contextRuntime{transfer: func(_ context.Context, input contextUploadInput, _ map[string]any) error {
				if input.ContentType != "text/markdown" {
					t.Fatalf("unexpected transfer MIME %q", input.ContentType)
				}
				transferred = true
				return nil
			}, sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(_ context.Context, tool string, args map[string]any) (transport.ToolCallResult, error) {
					switch tool {
					case "context_file_capabilities":
						return contextTestResult(t, map[string]any{"uploadAvailable": true, "learningAvailable": true, "maxFileBytes": 1024, "formatLimits": []any{map[string]any{"extensions": []any{ext}, "uploadAvailable": true, "maxBytes": 1024}}}), nil
					case "context_file_upload_init":
						if args["declaredContentType"] != "text/markdown" {
							t.Fatalf("MIME rejected by real file contract: %v", args["declaredContentType"])
						}
						return contextTestResult(t, map[string]any{"uploadId": "u_1", "operationId": "op_1"}), nil
					case "context_file_upload_complete":
						if !transferred {
							t.Fatal("submitted before transfer")
						}
						return contextTestResult(t, map[string]any{"operationId": "op_2", "phase": "PENDING"}), nil
					default:
						t.Fatalf("unexpected tool %s", tool)
						return transport.ToolCallResult{}, nil
					}
				}}, nil
			}}
			if _, err := r.uploadContextFile(context.Background(), map[string]any{"contextSetId": learningSetID, "file": name}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextAcceptanceUploadReportsSafeTransferFailure(t *testing.T) {
	name := filepath.Join(t.TempDir(), "fixture.txt")
	if err := os.WriteFile(name, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
		return contextSession{invoke: func(_ context.Context, tool string, _ map[string]any) (transport.ToolCallResult, error) {
			if tool == "context_file_capabilities" {
				return contextTestResult(t, contextTestCapabilities()), nil
			}
			if tool != "context_file_upload_init" {
				t.Fatalf("unconfirmed transfer submitted %s", tool)
			}
			meta := contextUploadMeta()
			meta["uploadId"] = "u_1"
			meta["operationId"] = "op_1"
			meta["uploadType"] = "UNSUPPORTED"
			return contextTestResult(t, meta), nil
		}}, nil
	}}
	_, err := r.uploadContextFile(context.Background(), map[string]any{"contextSetId": learningSetID, "file": name})
	if err == nil || !strings.Contains(err.Error(), "upload protocol unavailable") {
		t.Fatalf("safe transfer cause lost: %v", err)
	}
	var typed *apperrors.Error
	if !errors.As(err, &typed) || !strings.Contains(typed.Hint, "协议") {
		t.Fatalf("missing protocol recovery: %+v", err)
	}
}

func TestCrossPlatformCoverageContextAcceptanceNativeEndpointWithoutScheme(t *testing.T) {
	meta := contextUploadMeta()
	meta["uploadType"] = "STS_SIGNATURE"
	meta["cloudUploadInfo"] = map[string]any{"stsSignatureInfo": map[string]any{"endPoint": "oss-cn-zhangjiakou.aliyuncs.com", "bucket": "bucket", "objectKey": "dir/object", "accessKeyId": "ak", "accessKeySecret": "secret", "accessToken": "sts"}}
	called := false
	err := contextTransferUpload(context.Background(), contextUploadInput{Reader: strings.NewReader("x"), Size: 1, ContentType: "text/plain"}, meta, func(req *http.Request) (*http.Response, error) {
		called = true
		if req.URL.Scheme != "https" || req.URL.Host != "bucket.oss-cn-zhangjiakou.aliyuncs.com" || req.URL.Path != "/dir/object" {
			t.Fatalf("incorrect native endpoint %s", req.URL)
		}
		if !strings.HasPrefix(req.Header.Get("Authorization"), "OSS ak:") {
			t.Fatal("missing native signature")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if err != nil || !called {
		t.Fatalf("native host-only endpoint failed: %v", err)
	}
}

func TestCrossPlatformCoverageContextAcceptanceScopedWaitKeepsIncompleteAndSpaceWaitPending(t *testing.T) {
	for _, scenario := range []string{"source unpublished", "space still building", "requested source missing"} {
		t.Run(scenario, func(t *testing.T) {
			source := contextReadySourceForTest()
			source["sourceScopeId"] = "source-1"
			source["algorithmStatus"] = "SUCCEEDED"
			filter := []string(nil)
			if scenario == "source unpublished" {
				source["progressSteps"].([]any)[4].(map[string]any)["status"] = "RUNNING"
				filter = []string{"source-1"}
			}
			if scenario == "requested source missing" {
				filter = []string{"source-1", "missing-source"}
			}
			r := &contextRuntime{sessionFn: func(context.Context, string, []string) (contextSession, error) {
				return contextSession{invoke: func(context.Context, string, map[string]any) (transport.ToolCallResult, error) {
					return contextTestResult(t, map[string]any{"status": "LEARNING", "sources": []any{source}, "hasMore": false}), nil
				}}, nil
			}}
			result, err := r.waitSourceStatus(context.Background(), learningSetID, filter, time.Millisecond)
			if err != nil || result.Outcome() != output.OutcomePending {
				t.Fatalf("premature completion: %v %v", result, err)
			}
		})
	}
}

func TestCrossPlatformCoverageContextAcceptanceNativeEndpointRejectsInsecureAndEmpty(t *testing.T) {
	for _, endpoint := range []string{"", "http://oss-cn-zhangjiakou.aliyuncs.com", "https://user:password@oss-cn-zhangjiakou.aliyuncs.com", "https://oss-cn-zhangjiakou.aliyuncs.com/#fragment"} {
		meta := contextUploadMeta()
		meta["uploadType"] = "STS_SIGNATURE"
		meta["cloudUploadInfo"] = map[string]any{"stsSignatureInfo": map[string]any{"endPoint": endpoint, "bucket": "bucket", "objectKey": "dir/object", "accessKeyId": "ak", "accessKeySecret": "secret", "accessToken": "sts"}}
		if err := contextTransferUpload(context.Background(), contextUploadInput{}, meta, func(*http.Request) (*http.Response, error) { t.Fatal("unsafe metadata sent bytes"); return nil, nil }); err == nil {
			t.Fatalf("unsafe endpoint accepted: %q", endpoint)
		}
	}
}
