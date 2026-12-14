package helpers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCrossPlatformCoverageGatewayDownloads(t *testing.T) {
	dir := t.TempDir()
	if os.Getenv("DWS_TEST_DOWNLOAD_GATEWAY") != "1" {
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.RequestURI() {
			case "/files/board":
				w.Write([]byte("board"))
			case "/files/range?demo=a%2Fb":
				http.ServeContent(w, r, "data", time.Time{}, strings.NewReader("abcd"))
			default:
				http.NotFound(w, r)
			}
		}))
		defer gateway.Close()
		file := filepath.Join(dir, "map.json")
		if err := os.WriteFile(file, []byte(`{"assets.example":"`+gateway.URL+`/files"}`), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DWS_DOMAIN_MAP_FILE", file)
		t.Setenv("DWS_DOMAIN_MAP_ENABLED", "1")
		t.Setenv("DWS_DOMAIN_MAP_STRICT", "1")
		t.Setenv("DWS_DOMAIN_MAP_BYPASS", "")
	}
	dst := filepath.Join(dir, "board")
	if err := os.WriteFile(dst, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := downloadWhiteboardExportHTTP(t.Context(), "https://assets.example/board", nil, dst); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "board" {
		t.Fatalf("board download: %q %v", data, err)
	}
	if err := downloadWhiteboardExportHTTP(t.Context(), "https://10.0.0.1/board", nil, dst); err == nil {
		t.Fatal("accepted private literal")
	}
	creds := &driveCredentialState{url: "https://assets.example/range?demo=a%2Fb"}
	total, resp, err := probeRangeSupport(t.Context(), creds)
	if err != nil || total != 4 || resp != nil {
		t.Fatalf("probe: %d %v", total, err)
	}
	part, err := os.Create(filepath.Join(dir, "part"))
	if err != nil {
		t.Fatal(err)
	}
	defer part.Close()
	if err := fetchRangeInto(t.Context(), creds.url, nil, part, driveDownloadPart{offset: 1, length: 3}, total); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 3)
	if _, err := part.ReadAt(data, 1); err != nil || string(data) != "bcd" {
		t.Fatalf("part: %q %v", data, err)
	}
	t.Setenv("DWS_DOMAIN_MAP_ENABLED", "0")
	if err := downloadWhiteboardExportHTTP(t.Context(), "https://localhost/board", nil, dst); err == nil || !strings.Contains(err.Error(), "非公网") {
		t.Fatalf("direct dial: %v", err)
	}
}
