package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServerPolicyTransportNegotiatesHTTP2(t *testing.T) {
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	s.EnableHTTP2 = true
	s.StartTLS()
	defer s.Close()
	r := NewServerRuntime()
	defer r.CloseIdleConnections()
	r.transport.TLSClientConfig = s.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	c := http.Client{Transport: r.network.Transport(r.transport)}
	resp, err := c.Get(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.ProtoMajor != 2 {
		t.Fatalf("got %s", resp.Proto)
	}
}
