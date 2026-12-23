package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/netpolicy"
)

func TestCrossPlatformCoverageGatewaySkillAndEventControl(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gateway/skill":
			w.WriteHeader(http.StatusNoContent)
		case "/gateway/control":
			w.Header().Set("X-Echo", "fixture")
			w.Write([]byte(`{"echo":"fixture"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gateway.Close()
	file := filepath.Join(t.TempDir(), "map.json")
	if err := os.WriteFile(file, []byte(`{"api.example":"`+gateway.URL+`/gateway"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_DOMAIN_MAP_FILE", file)
	t.Setenv("DWS_DOMAIN_MAP_ENABLED", "1")
	t.Setenv("DWS_DOMAIN_MAP_STRICT", "1")
	req, err := http.NewRequest("GET", "https://api.example/skill", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := skillHTTPDo(&http.Client{}, req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatal(resp.StatusCode)
	}
	req.URL.Path = "/control"
	client := &http.Client{Transport: runtimeTokenControlTransport{base: http.DefaultTransport, token: "fixture"}}
	resp, err = netpolicy.Do(client, req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 200 || strings.Contains(string(body)+resp.Header.Get("X-Echo"), "fixture") {
		t.Fatal("control response redaction failed")
	}
}
