package upgrade

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCrossPlatformCoverageMetadataGateway(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.URL.Path == "/api/data") != (r.Header.Get("Authorization") != "") {
			t.Error("credential boundary")
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer gateway.Close()
	file := filepath.Join(t.TempDir(), "map.json")
	if err := os.WriteFile(file, []byte(`{"api.github.com":"`+gateway.URL+`/api","cdn.example":"`+gateway.URL+`/cdn"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_DOMAIN_MAP_FILE", file)
	t.Setenv("DWS_DOMAIN_MAP_ENABLED", "1")
	t.Setenv("DWS_DOMAIN_MAP_STRICT", "1")
	client := &Client{anonymous: true, httpClient: &http.Client{Transport: githubMetadataTransport{base: http.DefaultTransport, token: "fixture"}}}
	for _, host := range []string{"api.github.com", "cdn.example"} {
		var data map[string]bool
		if err := client.getJSON("https://"+host+"/data", &data); err != nil || !data["ok"] {
			t.Fatalf("metadata: %v", err)
		}
	}
}
