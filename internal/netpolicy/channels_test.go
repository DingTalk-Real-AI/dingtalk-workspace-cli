package netpolicy

import (
	"crypto/tls"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestCrossPlatformCoveragePinnedSenderRouting(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.RequestURI() != "/files/a%2Fb" {
			t.Error("mapped path lost")
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer gateway.Close()
	file := filepath.Join(t.TempDir(), "map.json")
	if err := os.WriteFile(file, []byte(`{"assets.example":"`+gateway.URL+`/files"}`), 0600); err != nil {
		t.Fatal(err)
	}
	pinned := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "assets.example" {
			t.Error("unexpected direct connection")
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	})
	send := PinnedSender(&http.Client{Transport: pinned})
	for _, tc := range []struct {
		name, enabled, bypass, host string
		status                      int
	}{
		{"disabled", "0", "", "assets.example", 204},
		{"bypassed", "1", "assets.example", "assets.example", 204},
		{"mapped", "1", "", "assets.example", 201},
		{"denied", "1", "", "unknown.example", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy, err := Resolve(Settings{}, Overrides{}, Environment{
				"DWS_PROXY": "direct", "DWS_DOMAIN_MAP_ENABLED": tc.enabled, "DWS_DOMAIN_MAP_FILE": file,
				"DWS_DOMAIN_MAP_STRICT": "1", "DWS_DOMAIN_MAP_BYPASS": tc.bypass,
			})
			if err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequestWithContext(WithPolicy(t.Context(), policy), "GET", "https://"+tc.host+"/a%2Fb", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := send(req)
			if tc.status == 0 {
				if err == nil || !strings.Contains(err.Error(), "strict denied") {
					t.Fatalf("unexpected denial: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tc.status || req.URL.Host != tc.host {
				t.Fatalf("route %v, status %d", req.URL, resp.StatusCode)
			}
		})
	}
}

func TestCrossPlatformCoverageWebSocketGateway(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/events/a%2Fb?x=1" || r.Header.Get("X-Test") != "ok" {
			http.NotFound(w, r)
			return
		}
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	})
	secure := httptest.NewTLSServer(handler)
	defer secure.Close()
	plain := httptest.NewServer(handler)
	defer plain.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "map.json")
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: secure.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DWS_DOMAIN_MAP_ENABLED", "1")
	t.Setenv("DWS_DOMAIN_MAP_STRICT", "1")
	t.Setenv("DWS_DOMAIN_MAP_FILE", file)
	t.Setenv("DWS_CA_BUNDLE", ca)
	t.Setenv("DWS_DOMAIN_MAP_BYPASS", "")
	base := &websocket.Dialer{}
	for _, gateway := range []string{secure.URL, plain.URL} {
		if err := os.WriteFile(file, []byte(`{"stream.example":"`+gateway+`/events"}`), 0600); err != nil {
			t.Fatal(err)
		}
		conn, _, err := DialWebSocket(t.Context(), base, "wss://stream.example/a%2Fb?x=1", http.Header{"X-Test": {"ok"}})
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
		if base.TLSClientConfig != nil || base.Proxy != nil {
			t.Fatal("mutated caller dialer")
		}
	}
	for _, raw := range []string{"http://invalid.example", "wss://unknown.example", "ws://unknown.example"} {
		if _, _, err := DialWebSocket(t.Context(), base, raw, nil); err == nil {
			t.Fatal(raw)
		}
	}
	t.Setenv("DWS_CA_BUNDLE", "")
	t.Setenv("DWS_DOMAIN_MAP_BYPASS", "stream.example")
	base.TLSClientConfig = &tls.Config{ServerName: "stream.example"}
	policy, err := Current(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", "wss://stream.example/a", nil)
	if target, err := policy.domainMap.Rewrite(req.URL); err != nil || target != req.URL {
		t.Fatal("bypass")
	}
	if _, err := PinnedSender(&http.Client{})(req); err == nil {
		t.Fatal("HTTP accepted wss")
	}
	t.Setenv("DWS_DOMAIN_MAP_ENABLED", "invalid")
	if _, _, err := DialWebSocket(t.Context(), base, "wss://stream.example", nil); err == nil || !strings.Contains(err.Error(), "invalid domain map") {
		t.Fatalf("config: %v", err)
	}
}
