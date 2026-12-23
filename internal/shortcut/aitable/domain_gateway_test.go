package aitable

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/testseam"
)

func TestCrossPlatformCoverageImportGatewayPinning(t *testing.T) {
	const host = "alidocs-notable.cn-zhangjiakou.oss.aliyuncs.com"
	const path = "/notable/mcp_import_temp/0123456789abcdef0123456789abcdef/data.xlsx"
	const raw = "https://" + host + path
	if err := validateImportUploadURL(raw); err != nil {
		t.Fatal(err)
	}
	testseam.Swap(t, &importUploadLookupIPAddr, func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.IPv4(10, 0, 0, 1)}}, nil
	})
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" || r.URL.Path != "/oss"+path {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(204)
	}))
	defer gateway.Close()
	file := filepath.Join(t.TempDir(), "map.json")
	if err := os.WriteFile(file, []byte(`{"`+host+`":"`+gateway.URL+`/oss"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_DOMAIN_MAP_FILE", file)
	t.Setenv("DWS_DOMAIN_MAP_ENABLED", "1")
	t.Setenv("DWS_DOMAIN_MAP_BYPASS", "")
	req, err := http.NewRequest("PUT", raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := importHTTPDo(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatal(resp.StatusCode)
	}
	t.Setenv("DWS_DOMAIN_MAP_BYPASS", host)
	for _, enabled := range []string{"1", "0"} {
		t.Setenv("DWS_DOMAIN_MAP_ENABLED", enabled)
		if _, err := importHTTPDo(req); err == nil || !strings.Contains(err.Error(), "non-public") {
			t.Fatalf("pinning: %v", err)
		}
	}
}
