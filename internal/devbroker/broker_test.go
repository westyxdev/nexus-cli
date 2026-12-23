package devbroker_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/devbroker"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

const endpoint = "https://neon-ocean.westyx.dev"

var now = time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)

func entry(token string, expires time.Time) []devcreds.Entry {
	return []devcreds.Entry{{ServiceName: "web", Endpoint: endpoint + "/", Token: token, ExpiresAt: expires}}
}

func start(t *testing.T, lookup func() ([]devcreds.Entry, error)) *devbroker.Broker {
	t.Helper()
	b, err := devbroker.Start("web", endpoint, lookup, func() time.Time { return now })
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func get(t *testing.T, method, url string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Empty(t, resp.Header.Values("Access-Control-Allow-Origin"), "the broker sends no CORS headers")
	return resp, string(body)
}

func TestBroker_ServesTheSession(t *testing.T) {
	expires := now.Add(8 * time.Hour)
	b := start(t, func() ([]devcreds.Entry, error) { return entry("session-1", expires), nil })

	resp, body := get(t, http.MethodGet, b.URL()+"/__westyx/session")

	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	var got map[string]string
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	assert.Equal(t, map[string]string{
		"endpoint": endpoint, "token": "session-1", "expires_at": expires.Format(time.RFC3339),
	}, got)
}

func TestBroker_RefusesASessionAboutToExpire(t *testing.T) {
	tests := []struct {
		name    string
		entries []devcreds.Entry
	}{
		{"expires within the margin", entry("s", now.Add(4*time.Minute))},
		{"no token", entry("", now.Add(time.Hour))},
		{"no entry", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := start(t, func() ([]devcreds.Entry, error) { return tt.entries, nil })
			resp, body := get(t, http.MethodGet, b.URL()+"/__westyx/session")
			require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
			assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
			assert.JSONEq(t, `{"error":"developer_session_expired","message":"run 'westyx dev setup --service=web'"}`, body)
		})
	}
}

func TestBroker_UnknownRequestsAreNotFound(t *testing.T) {
	b := start(t, func() ([]devcreds.Entry, error) { return entry("s", now.Add(time.Hour)), nil })
	base := strings.TrimSuffix(b.URL(), "/"+b.URL()[strings.LastIndex(b.URL(), "/")+1:])
	tests := []struct{ name, method, url string }{
		{"no secret", http.MethodGet, base + "/__westyx/session"},
		{"wrong secret", http.MethodGet, base + "/not-the-secret/__westyx/session"},
		{"other path", http.MethodGet, b.URL() + "/__westyx/other"},
		{"uncleaned path", http.MethodGet, b.URL() + "/./__westyx/session"},
		{"post", http.MethodPost, b.URL() + "/__westyx/session"},
		{"options", http.MethodOptions, b.URL() + "/__westyx/session"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := get(t, tt.method, tt.url)
			assert.Equal(t, http.StatusNotFound, resp.StatusCode)
			assert.Empty(t, body)
		})
	}
}

func TestBroker_LooksUpTheCredentialOnEveryRequest(t *testing.T) {
	var token atomic.Value
	token.Store("first")
	b := start(t, func() ([]devcreds.Entry, error) { return entry(token.Load().(string), now.Add(time.Hour)), nil })

	_, body := get(t, http.MethodGet, b.URL()+"/__westyx/session")
	assert.Contains(t, body, `"token":"first"`)
	token.Store("second")
	_, body = get(t, http.MethodGet, b.URL()+"/__westyx/session")
	assert.Contains(t, body, `"token":"second"`)
}

func TestBroker_ListensOnLoopbackWithASecret(t *testing.T) {
	b := start(t, func() ([]devcreds.Entry, error) { return nil, nil })
	other := start(t, func() ([]devcreds.Entry, error) { return nil, nil })

	assert.True(t, strings.HasPrefix(b.URL(), "http://127.0.0.1:"))
	secret := b.URL()[strings.LastIndex(b.URL(), "/")+1:]
	assert.Len(t, secret, 43, "32 random bytes, base64 raw URL")
	assert.NotEqual(t, secret, other.URL()[strings.LastIndex(other.URL(), "/")+1:])
}

func TestBroker_CloseReleasesThePort(t *testing.T) {
	b, err := devbroker.Start("web", endpoint, func() ([]devcreds.Entry, error) { return nil, nil }, time.Now)
	require.NoError(t, err)
	addr := strings.TrimPrefix(b.URL(), "http://")
	addr = addr[:strings.Index(addr, "/")]
	require.NoError(t, b.Close())

	l, err := net.Listen("tcp", addr)
	require.NoError(t, err, "the port must be free after Close")
	_ = l.Close()
}

func TestBroker_UnreadableCredentialsAreAServerError(t *testing.T) {
	b := start(t, func() ([]devcreds.Entry, error) { return nil, errors.New("permission denied") })
	resp, body := get(t, http.MethodGet, b.URL()+"/__westyx/session")
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.JSONEq(t, `{"error":"developer_credentials_unreadable","message":"permission denied"}`, body)
}

func TestBroker_TunnelProxyAllowlistOriginsHeadersAndSSE(t *testing.T) {
	var seenHost, seenOrigin, seenCookie, seenReferer string
	sseReady := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHost = r.Host
		seenOrigin = r.Header.Get("Origin")
		seenCookie = r.Header.Get("Cookie")
		seenReferer = r.Header.Get("Referer")
		switch r.URL.Path {
		case "/v1/sync":
			w.Header().Set("ETag", `"v1"`)
			_, _ = io.WriteString(w, `{"ok":true}`)
		case "/v1/flags/evaluate-ab":
			w.Header().Set("Retry-After", "5")
			_, _ = io.WriteString(w, `{"variant":"A"}`)
		case "/v1/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			_, _ = io.WriteString(w, "data: hello\n\n")
			flusher.Flush()
			close(sseReady)
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	tr := http.DefaultTransport.(*http.Transport).Clone()
	b, err := devbroker.StartWithOptions(devbroker.Options{
		ServiceName: "web",
		Endpoint:    upstream.URL,
		Lookup: func() ([]devcreds.Entry, error) {
			return []devcreds.Entry{{ServiceName: "web", Endpoint: upstream.URL, Token: "sess-t", ExpiresAt: now.Add(time.Hour)}}, nil
		},
		Now:            func() time.Time { return now },
		TunnelUpstream: tr,
	})
	require.NoError(t, err)
	defer b.Close() //nolint:errcheck

	// Session returns relative /__westyx/api without exposing broker secret.
	secret := b.URL()[strings.LastIndex(b.URL(), "/")+1:]
	resp, body := get(t, http.MethodGet, b.URL()+"/__westyx/session")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotContains(t, body, secret)
	var sess map[string]string
	require.NoError(t, json.Unmarshal([]byte(body), &sess))
	assert.Equal(t, "/__westyx/api", sess["endpoint"])

	// GET /v1/sync succeeds with loopback Origin, strips Origin/Cookie/Referer, preserves Host and headers.
	req, _ := http.NewRequest(http.MethodGet, b.URL()+"/__westyx/api/v1/sync", nil)
	req.Header.Set("Origin", "http://127.0.0.1:5173")
	req.Header.Set("Cookie", "sid=1")
	req.Header.Set("Referer", "http://127.0.0.1:5173/app")
	syncResp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = syncResp.Body.Close()
	assert.Equal(t, http.StatusOK, syncResp.StatusCode)
	assert.Equal(t, "no-store", syncResp.Header.Get("Cache-Control"))
	assert.Equal(t, "ETag, Retry-After", syncResp.Header.Get("Access-Control-Expose-Headers"))
	assert.Equal(t, strings.TrimPrefix(upstream.URL, "http://"), seenHost)
	assert.Empty(t, seenOrigin)
	assert.Empty(t, seenCookie)
	assert.Empty(t, seenReferer)

	// POST /v1/flags/evaluate-ab succeeds.
	postResp, err := http.Post(b.URL()+"/__westyx/api/v1/flags/evaluate-ab", "application/json", strings.NewReader(`{}`))
	require.NoError(t, err)
	_ = postResp.Body.Close()
	assert.Equal(t, http.StatusOK, postResp.StatusCode)
	assert.Equal(t, "ETag, Retry-After", postResp.Header.Get("Access-Control-Expose-Headers"))

	// Disallowed paths, wrong methods, and encoded RawPath return bare 404.
	for _, tc := range []struct{ method, url string }{
		{http.MethodGet, b.URL() + "/__westyx/api/v1/admin/tenants"},
		{http.MethodGet, b.URL() + "/__westyx/api/v1/secrets"},
		{http.MethodPost, b.URL() + "/__westyx/api/v1/sync"},
		{http.MethodGet, b.URL() + "/__westyx/api/v1/flags/evaluate-ab"},
		{http.MethodGet, b.URL() + "/__westyx/api/v1%2Fsync"},
	} {
		r, body := get(t, tc.method, tc.url)
		assert.Equal(t, http.StatusNotFound, r.StatusCode, tc.method+" "+tc.url)
		assert.Empty(t, body)
	}

	// Non-loopback or malformed Origins return 403.
	for _, badOrigin := range []string{
		"https://evil.example.com",
		"http://localhost:5173/path",
		"http://user@127.0.0.1:5173",
		"http://localhost:5173?q=1",
		"ftp://localhost:5173",
	} {
		badReq, _ := http.NewRequest(http.MethodGet, b.URL()+"/__westyx/api/v1/sync", nil)
		badReq.Header.Set("Origin", badOrigin)
		badResp, err := http.DefaultClient.Do(badReq)
		require.NoError(t, err)
		_ = badResp.Body.Close()
		assert.Equal(t, http.StatusForbidden, badResp.StatusCode, badOrigin)
	}

	// SSE streams immediately with X-Accel-Buffering: no, and Close() terminates it without a 2s hang.
	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, b.URL()+"/__westyx/api/v1/stream", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	require.NoError(t, err)
	defer sseResp.Body.Close() //nolint:errcheck
	assert.Equal(t, "no", sseResp.Header.Get("X-Accel-Buffering"))
	line, err := bufio.NewReader(sseResp.Body).ReadString('\n')
	require.NoError(t, err)
	assert.Equal(t, "data: hello\n", line)
	<-sseReady

	startClose := time.Now()
	require.NoError(t, b.Close())
	assert.Less(t, time.Since(startClose), 500*time.Millisecond, "Close must cancel active SSE streams immediately")
}
