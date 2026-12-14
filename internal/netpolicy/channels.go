package netpolicy

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/url"

	"github.com/gorilla/websocket"
)

func Sender(client *http.Client) func(*http.Request) (*http.Response, error) {
	return func(req *http.Request) (*http.Response, error) {
		return Do(client, req)
	}
}

type pinnedTransport struct{ http.RoundTripper }

func (direct pinnedTransport) WithNetworkPolicy(policy *Policy) http.RoundTripper {
	if policy.domainMap == nil {
		return direct
	}
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		_, action, _ := policy.domainMap.Evaluate(req.URL)
		if action == "mapped" || action == "blocked" {
			return policy.RoundTripper(nil).RoundTrip(req)
		}
		return direct.RoundTrip(req)
	})
}

func PinnedSender(client *http.Client) func(*http.Request) (*http.Response, error) {
	if client.Transport == nil {
		return Sender(client)
	}
	copy := *client
	copy.Transport = pinnedTransport{client.Transport}
	return Sender(&copy)
}

func DialWebSocket(ctx context.Context, base *websocket.Dialer, raw string, headers http.Header) (*websocket.Conn, *http.Response, error) {
	policy, err := Current(ctx)
	if err != nil {
		return nil, nil, err
	}
	target, err := url.Parse(raw)
	if err != nil || target.Hostname() == "" || target.User != nil || (target.Scheme != "wss" && target.Scheme != "ws") {
		return nil, nil, errors.New("network: invalid WebSocket endpoint")
	}
	dialer := *base
	dialer.Proxy = policy.Proxy
	if policy.roots != nil {
		dialer.NetDialTLSContext = nil
		dialer.TLSClientConfig = dialer.TLSClientConfig.Clone()
		if dialer.TLSClientConfig == nil {
			dialer.TLSClientConfig = &tls.Config{}
		}
		dialer.TLSClientConfig.RootCAs = policy.roots.Clone()
	}
	return dialer.DialContext(ctx, target.String(), headers)
}
