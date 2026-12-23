package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/runtimecontext"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageProxyBeforeHostIdentity(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ CWD string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.CWD != "" {
			t.Error("proxy must default to the server request root", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"exit_code": 2, "stderr": ""})
	}))
	defer s.Close()
	t.Setenv("DWS_SERVER_URL", s.URL)
	testseam.Swap(t, &os.Args, []string{"dws", "contact", "user"})
	testseam.Swap(t, &resolveAgentInfo, func() runtimecontext.AgentSnapshot {
		t.Fatal("proxy must not read identity")
		return runtimecontext.AgentSnapshot{}
	})
	testseam.Swap(t, &appExecute, func() (int, string, string) { t.Fatal("proxy must not construct CLI"); return 0, "", "" })
	input, e := os.Open(os.DevNull)
	if e != nil {
		t.Fatal(e)
	}
	defer input.Close()
	testseam.Swap(t, &os.Stdin, input)
	if c := run(); c != 2 {
		t.Fatal(c)
	}
}
func TestCrossPlatformCoverageProxyBypassesServeAndUnset(t *testing.T) {
	t.Setenv("DWS_SERVER_URL", "")
	if h, _ := runServerProxy([]string{"contact"}); h {
		t.Fatal("unset intercepted")
	}
	t.Setenv("DWS_SERVER_URL", "http://127.0.0.1:1")
	if h, _ := runServerProxy([]string{"--format", "json", "serve", "--help"}); h {
		t.Fatal("serve intercepted")
	}
}
