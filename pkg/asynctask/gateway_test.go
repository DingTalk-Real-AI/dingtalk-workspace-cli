package asynctask

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCrossPlatformCoverageResultGateway(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/tasks/result?q=a%2Fb" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("result"))
	}))
	defer gateway.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "map.json")
	if err := os.WriteFile(file, []byte(`{"jobs.example":"`+gateway.URL+`/tasks"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_DOMAIN_MAP_FILE", file)
	t.Setenv("DWS_DOMAIN_MAP_ENABLED", "1")
	t.Setenv("DWS_DOMAIN_MAP_STRICT", "1")
	dst := filepath.Join(dir, "result")
	if err := Download(t.Context(), "https://jobs.example/result?q=a%2Fb", dst); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "result" {
		t.Fatalf("download: %v", err)
	}
}
