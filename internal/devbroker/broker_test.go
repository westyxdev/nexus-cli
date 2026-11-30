package devbroker_test

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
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
