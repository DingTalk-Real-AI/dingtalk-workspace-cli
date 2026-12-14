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
