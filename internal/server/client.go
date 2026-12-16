package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ClientOptions is supplied only by the CLI process boundary. This client never
// reads process environment, profiles, keychains, or the server runtime.
type ClientOptions struct {
	URL            string
	Args           []string
	CWD            string
	Env            func(string) string
	Stdin          io.Reader
	ReadStdin      bool
	Stdout, Stderr io.Writer
	// HTTPClient is optional for embedders with a trusted TLS configuration.
	HTTPClient *http.Client
}

const clientRequestLimit = 4 << 20
const clientResponseLimit = 2*16<<20 + 1<<20

// IsServeInvocation conservatively skips flag values before the command. It
// recognizes the existing root flags with values without building a Cobra tree.
func IsServeInvocation(args []string) bool {
	values := map[string]bool{"--token": true, "--access-token": true, "--client-id": true, "--client-secret": true, "--clientId": true, "--clientSecret": true, "--profile": true, "--format": true, "-f": true, "--fields": true, "--jq": true, "--output": true, "--timeout": true, "--agent": true, "-o": true, "--proxy": true, "--no-proxy": true, "--delegator-user-id": true, "--delegator-corp-id": true, "--delegator-open-dingtalk-id": true}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return i+1 < len(args) && args[i+1] == "serve"
		}
		if strings.HasPrefix(a, "-") {
			if values[a] {
				i++
			}
			continue
		}
		return a == "serve"
	}
	return false
}

// RunClient restores command streams and exit status. Diagnostics deliberately
// omit URLs, transport errors and credential values, including redirect bodies.
func RunClient(ctx context.Context, o ClientOptions) int {
	if o.Stdout == nil {
		o.Stdout = io.Discard
	}
	if o.Stderr == nil {
		o.Stderr = io.Discard
	}
	fail := func(code int, msg string) int { fmt.Fprintln(o.Stderr, "dws server client: "+msg); return code }
	env := o.Env
	if env == nil {
		env = func(string) string { return "" }
	}
	header := http.Header{}
	token := env("DWS_TOKEN")
	if token == "" {
		token = env("DWS_ACCESS_TOKEN")
	}
	id, secret := env("DWS_CLIENT_ID"), env("DWS_CLIENT_SECRET")
	timeout := env("DWS_SERVER_TIMEOUT")
	var argv []string
	cliToken, cliApp := false, false
	for i := 0; i < len(o.Args); i++ {
		a := o.Args[i]
		if a == "--" { // Credential-looking positionals must not be transported in argv.
			for _, v := range o.Args[i+1:] {
				if sensitiveClientArg(v) {
					return fail(3, "credential flags after -- are not supported")
				}
			}
			argv = append(argv, o.Args[i:]...)
			break
		}
		name, value, equal := strings.Cut(a, "=")
		var dest *string
		switch name {
		case "--token", "--access-token":
			cliToken = true
			dest = &token
		case "--client-id", "--clientId":
			cliApp = true
			dest = &id
		case "--client-secret", "--clientSecret":
			cliApp = true
			dest = &secret
		case "--timeout":
			dest = &timeout
		}
		if dest == nil {
			argv = append(argv, a)
			continue
		}
		if !equal {
			if i+1 >= len(o.Args) || strings.HasPrefix(o.Args[i+1], "--") {
				return fail(3, "missing credential or timeout flag value")
			}
			i++
			value = o.Args[i]
		}
		if value == "" {
			return fail(3, "empty credential or timeout flag value")
		}
		*dest = value
	}
	if cliApp && !cliToken {
		token = ""
	}
	budget := 30 * time.Second
	if timeout != "" {
		d, e := time.ParseDuration(timeout)
		if e != nil {
			seconds, err := strconv.ParseFloat(timeout, 64)
			if err != nil || seconds <= 0 || seconds > 300 {
				return fail(3, "timeout must be positive seconds or a duration, at most 5m")
			}
			d = time.Duration(seconds * float64(time.Second))
		}
		if d < time.Millisecond || d > 5*time.Minute {
			return fail(3, "timeout must be between 1ms and 5m")
		}
		budget = d
	}
	kind := env("DWS_AUTH_TYPE")
	if kind == "" {
		kind = "user"
	}
	if token != "" {
		header.Set("Authorization", "Bearer "+token)
	} else if id != "" || secret != "" {
		if id == "" || secret == "" {
			return fail(2, "both client ID and client secret are required")
		}
		kind = "app"
	}
	if kind != "user" && kind != "oauth" && kind != "pat" && kind != "app" {
		return fail(3, "invalid DWS_AUTH_TYPE")
	}
	header.Set("X-Dws-Auth-Type", kind)
	if token == "" {
		header.Set("X-Dws-Client-Id", id)
		header.Set("X-Dws-Client-Secret", secret)
	}
	for k, h := range map[string]string{"DWS_CORP_ID": "X-Dws-Corp-Id", "DWS_USER_ID": "X-Dws-User-Id", "DWS_LOGIN_REGION": "X-Dws-Login-Region"} {
		header.Set(h, env(k))
	}
	req := Request{Argv: argv, CWD: o.CWD, TimeoutMS: budget.Milliseconds()}
	if o.ReadStdin && o.Stdin != nil {
		b, e := io.ReadAll(io.LimitReader(o.Stdin, clientRequestLimit+1))
		if e != nil {
			return fail(5, "cannot read stdin")
		}
		if len(b) > clientRequestLimit {
			return fail(3, "stdin exceeds 4 MiB limit")
		}
		req.Stdin = string(b)
	}
	payload, e := json.Marshal(req)
	if e != nil || len(payload) > clientRequestLimit {
		return fail(3, "request exceeds 4 MiB limit")
	}
	endpoint, transport, e := clientEndpoint(o.URL)
	if e != nil {
		return fail(3, "invalid DWS_SERVER_URL; use http(s)://host or unix:///absolute/socket")
	}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport}
	if o.HTTPClient != nil {
		client = *o.HTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// A small response grace allows the engine to return captured stderr on 504.
	client.Timeout = budget + 2*time.Second
	httpReq, e := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(payload))
	if e != nil {
		return fail(3, "invalid request")
	}
	httpReq.Header = header
	header.Set("Content-Type", "application/json")
	resp, e := client.Do(httpReq)
	if e != nil {
		if errors.Is(e, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fail(4, "request timed out")
		}
		return fail(5, "cannot connect to server or request failed (check DWS_SERVER_URL and service readiness)")
	}
	defer resp.Body.Close()
	data, e := io.ReadAll(io.LimitReader(resp.Body, clientResponseLimit+1))
	if e != nil || len(data) > clientResponseLimit {
		return fail(5, "invalid or oversized server response")
	}
	var result Response
	var fields map[string]json.RawMessage
	valid := json.Unmarshal(data, &fields) == nil && len(fields["exit_code"]) > 0 && string(fields["exit_code"]) != "null" && json.Unmarshal(data, &result) == nil
	if resp.StatusCode != 200 {
		code := 3
		if valid && result.ExitCode > 0 && result.ExitCode <= 5 {
			code = result.ExitCode
		}
		if resp.StatusCode >= 500 || resp.StatusCode == 429 {
			code = 5
		}
		if resp.StatusCode == 504 {
			code = 4
		}
		if valid && resp.StatusCode == 504 && result.Stderr != "" {
			fmt.Fprint(o.Stderr, redactClientText(result.Stderr, token, secret))
		}
		return fail(code, fmt.Sprintf("HTTP %d: request rejected or unavailable", resp.StatusCode))
	}
	if !valid {
		return fail(5, "HTTP 200: invalid JSON response")
	}
	if result.ExitCode < 0 || result.ExitCode > 255 {
		return fail(5, "invalid server exit code")
	}
	if _, e = io.WriteString(o.Stdout, result.Stdout); e != nil {
		return fail(5, "cannot write stdout")
	}
	if _, e = io.WriteString(o.Stderr, result.Stderr); e != nil {
		return 5
	}
	if result.StdoutTruncated || result.StderrTruncated {
		fmt.Fprintln(o.Stderr, "dws server client: server output truncated")
	}
	return result.ExitCode
}
func sensitiveClientArg(a string) bool {
	n, _, _ := strings.Cut(a, "=")
	switch n {
	case "--token", "--access-token", "--client-secret", "--clientSecret", "--client-id", "--clientId":
		return true
	}
	return false
}
func redactClientText(s string, values ...string) string {
	for _, v := range values {
		if v != "" {
			s = strings.ReplaceAll(s, v, "[REDACTED]")
		}
	}
	return s
}
func clientEndpoint(raw string) (string, *http.Transport, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	// The explicit service target is authoritative. Do not hand credentials to an
	// ambient HTTP proxy, and never follow redirects to another credential sink.
	tr.Proxy = nil
	u, e := url.Parse(raw)
	if e != nil {
		return "", tr, e
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", tr, errors.New("unsupported endpoint components")
	}
	switch u.Scheme {
	case "unix":
		if u.Host != "" || !filepath.IsAbs(u.Path) {
			return "", tr, errors.New("absolute socket required")
		}
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", u.Path)
		}
		return "http://unix/v1/exec", tr, nil
	case "http", "https":
		if u.Host == "" || u.Opaque != "" {
			return "", tr, errors.New("host required")
		}
		u.Path = strings.TrimRight(u.Path, "/") + "/v1/exec"
		return u.String(), tr, nil
	default:
		return "", tr, errors.New("unsupported scheme")
	}
}
