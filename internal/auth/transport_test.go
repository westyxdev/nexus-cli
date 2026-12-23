package auth_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/auth"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNewTransportWithBase_UsesProvidedBaseForBypassAndRefresh(t *testing.T) {
	t.Run("bypass", func(t *testing.T) {
		t.Setenv("WESTYX_TOKEN", "env-tok")
		var called bool
		base := rtFunc(func(r *http.Request) (*http.Response, error) {
			called = true
			if got := r.Header.Get("Authorization"); got != "Bearer env-tok" {
				t.Errorf("Authorization = %q", got)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}, nil
		})
		tr := auth.NewTransportWithBase(nil, endpoint.Config{}, base)
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://api.example.com/v1/x", nil)
		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatalf("RoundTrip: %v", err)
		}
		_ = resp.Body.Close()
		if !called {
			t.Fatal("expected custom base transport to be called in bypass mode")
		}
	})

	t.Run("refresh", func(t *testing.T) {
		t.Setenv("WESTYX_TOKEN", "")
		store, err := config.OpenAt(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		_ = store.Save(&config.Config{Auth: config.AuthConfig{
			AccessToken:  "old",
			RefreshToken: "ref",
			ExpiresAt:    time.Now().Add(-time.Minute),
		}})
		var paths []string
		base := rtFunc(func(r *http.Request) (*http.Response, error) {
			paths = append(paths, r.URL.String())
			if strings.HasSuffix(r.URL.Path, "/token") {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"access_token":"new-tok","refresh_token":"new-ref","expires_in":3600}`)),
					Header:     make(http.Header),
				}, nil
			}
			if got := r.Header.Get("Authorization"); got != "Bearer new-tok" {
				t.Errorf("Authorization = %q, want Bearer new-tok", got)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}, nil
		})
		ep := endpoint.Config{KeycloakIssuer: "https://sso.internal/realms/r", OAuthClientID: "cid"}
		tr := auth.NewTransportWithBase(store, ep, base)
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://api.internal/v1/x", nil)
		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatalf("RoundTrip: %v", err)
		}
		_ = resp.Body.Close()
		if len(paths) != 2 {
			t.Fatalf("expected refresh + api call via base transport, got %v", paths)
		}
	})
}
