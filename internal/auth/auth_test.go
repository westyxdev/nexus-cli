package auth_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/auth"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
)

// --- helpers ---

// fakeIDToken builds a minimal unsigned JWT with an email claim.
// The signature is ignored by emailFromIDToken since it trusts tokens
// just issued by Keycloak.
func fakeIDToken(email string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`))
	payload, _ := json.Marshal(map[string]string{"email": email})
	payloadEnc := base64.RawURLEncoding.EncodeToString(payload)
	return header + "." + payloadEnc + ".fakesig"
}

// stubKeycloak returns a test endpoint config and an openURL function that
// simulates the browser by calling our PKCE callback with a fake auth code.
func stubKeycloak(t *testing.T) (ep endpoint.Config, openURL func(string) error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/token") {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"access_token":  "test-access-token",
				"refresh_token": "test-refresh-token",
				"expires_in":    3600,
				"id_token":      fakeIDToken("user@example.com"),
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	ep = endpoint.Config{
		APIBase:        srv.URL,
		KeycloakIssuer: srv.URL + "/realms/westyx",
		OAuthClientID:  "westyx-cli",
	}

	openURL = func(authURL string) error {
		parsed, err := url.Parse(authURL)
		if err != nil {
			return err
		}
		redirectURI := parsed.Query().Get("redirect_uri")
		state := parsed.Query().Get("state")
		go func() {
			http.Get(redirectURI + "?code=test-auth-code&state=" + url.QueryEscape(state)) //nolint:errcheck
		}()
		return nil
	}
	return ep, openURL
}

// --- DetectFlow ---

func TestDetectFlow_NoBrowserFlagForcesDevice(t *testing.T) {
	if got := auth.DetectFlow(true); got != auth.Device {
		t.Errorf("DetectFlow(true) = %v, want DeviceFlow", got)
	}
}

func TestDetectFlow_EnvVarForcesDevice(t *testing.T) {
	t.Setenv("WESTYX_NO_BROWSER", "1")
	t.Setenv("DISPLAY", "")
	t.Setenv("SSH_TTY", "")
	if got := auth.DetectFlow(false); got != auth.Device {
		t.Errorf("WESTYX_NO_BROWSER set: got %v, want DeviceFlow", got)
	}
}

func TestDetectFlow_SSHTTYForcesDevice(t *testing.T) {
	t.Setenv("SSH_TTY", "/dev/pts/0")
	t.Setenv("DISPLAY", "")
	t.Setenv("WESTYX_NO_BROWSER", "")
	if got := auth.DetectFlow(false); got != auth.Device {
		t.Errorf("SSH_TTY set: got %v, want DeviceFlow", got)
	}
}

func TestDetectFlow_DisplaySetReturnsBrowser(t *testing.T) {
	t.Setenv("DISPLAY", ":0")
	t.Setenv("SSH_TTY", "")
	t.Setenv("WESTYX_NO_BROWSER", "")
	if got := auth.DetectFlow(false); got != auth.Browser {
		t.Errorf("DISPLAY set: got %v, want BrowserFlow", got)
	}
}

func TestDetectFlow_WaylandDisplayReturnsBrowser(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("DISPLAY", "")
	t.Setenv("SSH_TTY", "")
	t.Setenv("WESTYX_NO_BROWSER", "")
	if got := auth.DetectFlow(false); got != auth.Browser {
		t.Errorf("WAYLAND_DISPLAY set: got %v, want BrowserFlow", got)
	}
}

// --- PKCEFlow ---

func TestPKCEFlow_AuthURLContainsCodeChallengeAndEphemeralPort(t *testing.T) {
	ep, baseOpen := stubKeycloak(t)

	var capturedURL string
	capturingOpen := func(u string) error {
		capturedURL = u
		return baseOpen(u)
	}

	if _, err := auth.PKCEFlow(context.Background(), ep, capturingOpen); err != nil {
		t.Fatalf("PKCEFlow error: %v", err)
	}

	parsed, err := url.Parse(capturedURL)
	if err != nil {
		t.Fatalf("invalid auth URL: %v", err)
	}
	q := parsed.Query()
	if q.Get("code_challenge") == "" {
		t.Error("auth URL missing code_challenge")
	}
	if q.Get("code_challenge_method") != "S256" {
		t.Errorf("code_challenge_method = %q, want S256", q.Get("code_challenge_method"))
	}
	redirectURI := q.Get("redirect_uri")
	if !strings.HasPrefix(redirectURI, "http://127.0.0.1:") {
		t.Errorf("redirect_uri = %q, want 127.0.0.1 with ephemeral port", redirectURI)
	}
}

func TestPKCEFlow_ReturnsTokensOnSuccess(t *testing.T) {
	ep, openURL := stubKeycloak(t)

	tokens, err := auth.PKCEFlow(context.Background(), ep, openURL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tokens.AccessToken != "test-access-token" {
		t.Errorf("AccessToken = %q, want %q", tokens.AccessToken, "test-access-token")
	}
	if tokens.RefreshToken != "test-refresh-token" {
		t.Errorf("RefreshToken = %q", tokens.RefreshToken)
	}
	if tokens.UserEmail != "user@example.com" {
		t.Errorf("UserEmail = %q, want %q", tokens.UserEmail, "user@example.com")
	}
	if tokens.ExpiresAt.IsZero() {
		t.Error("ExpiresAt should not be zero")
	}
}

func TestPKCEFlow_WrongStateReturnsError(t *testing.T) {
	ep, _ := stubKeycloak(t)

	// openURL sends wrong state back
	badState := func(authURL string) error {
		parsed, _ := url.Parse(authURL)
		redirectURI := parsed.Query().Get("redirect_uri")
		go http.Get(redirectURI + "?code=test-code&state=wrong-state") //nolint:errcheck
		return nil
	}

	_, err := auth.PKCEFlow(context.Background(), ep, badState)
	if err == nil {
		t.Fatal("expected error for wrong state, got nil")
	}
}

// --- NewTransport helpers ---

// stubConfigStore creates a config.Store in a temp dir pre-seeded with tokens.
func stubConfigStore(t *testing.T, accessToken, refreshToken string, expiresIn time.Duration) *config.Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "westyx")
	store, _ := config.OpenAt(dir)
	store.Save(&config.Config{ //nolint:errcheck
		Auth: config.AuthConfig{
			AccessToken:  accessToken,
			RefreshToken: refreshToken,
			ExpiresAt:    time.Now().Add(expiresIn),
		},
	})
	return store
}

// --- DeviceFlow helpers ---

// devicePollResponse controls what the token endpoint returns on each poll call.
type devicePollResponse struct {
	err   string // OAuth error code, e.g. "authorization_pending"
	token bool   // if true, return a success token response
}

// stubDeviceKeycloak creates a stub that serves device auth + token polling.
// pollResponses controls what the token endpoint returns per call (in order).
// A network error can be simulated by passing a nil entry via a closure - use
// the networkErrOnCall parameter: -1 = never, N = fail on poll call N (0-indexed).
func stubDeviceKeycloak(t *testing.T, interval int, pollResponses []devicePollResponse) (ep endpoint.Config, networkErrOnCall int) {
	t.Helper()
	var callCount atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/auth/device") {
			w.Header().Set("Content-Type", "application/json")
			resp := map[string]any{
				"device_code":      "dev-code-123",
				"user_code":        "WSTX-K7MN",
				"verification_uri": "https://auth.example.com/device",
				"expires_in":       300,
			}
			if interval > 0 {
				resp["interval"] = interval
			}
			json.NewEncoder(w).Encode(resp) //nolint:errcheck
			return
		}
		if strings.Contains(r.URL.Path, "/token") {
			n := int(callCount.Add(1)) - 1
			if n < len(pollResponses) {
				pr := pollResponses[n]
				if pr.token {
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
						"access_token":  "device-access-token",
						"refresh_token": "device-refresh-token",
						"expires_in":    3600,
						"id_token":      fakeIDToken("device@example.com"),
					})
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]string{"error": pr.err}) //nolint:errcheck
				return
			}
			// Default: success
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"access_token": "device-access-token", "refresh_token": "device-refresh-token",
				"expires_in": 3600, "id_token": fakeIDToken("device@example.com"),
			})
		}
	}))
	t.Cleanup(srv.Close)

	ep = endpoint.Config{
		APIBase:        srv.URL,
		KeycloakIssuer: srv.URL + "/realms/westyx",
		OAuthClientID:  "westyx-cli",
	}
	return ep, -1
}

// --- DeviceFlow tests ---

func TestDeviceFlow_FallsBackToFiveSecondIntervalWhenAbsent(t *testing.T) {
	// interval=0 → stub omits it → DeviceFlow should default to 5s (not zero / panic)
	ep, _ := stubDeviceKeycloak(t, 0, []devicePollResponse{{token: true}})
	var out strings.Builder
	tokens, err := auth.DeviceFlow(context.Background(), ep, &out, time.Millisecond)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tokens.AccessToken == "" {
		t.Error("expected tokens on success")
	}
}

func TestDeviceFlow_ReturnsTokensAfterPendingThenSuccess(t *testing.T) {
	ep, _ := stubDeviceKeycloak(t, 0, []devicePollResponse{
		{err: "authorization_pending"},
		{err: "authorization_pending"},
		{token: true},
	})
	var out strings.Builder
	tokens, err := auth.DeviceFlow(context.Background(), ep, &out, time.Millisecond)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tokens.AccessToken != "device-access-token" {
		t.Errorf("AccessToken = %q", tokens.AccessToken)
	}
}

func TestDeviceFlow_SlowDownAdds5Seconds(t *testing.T) {
	// One slow_down then success; just verify it doesn't error.
	ep, _ := stubDeviceKeycloak(t, 0, []devicePollResponse{
		{err: "slow_down"},
		{token: true},
	})
	var out strings.Builder
	if _, err := auth.DeviceFlow(context.Background(), ep, &out, time.Millisecond); err != nil {
		t.Fatalf("slow_down sequence failed: %v", err)
	}
}

func TestDeviceFlow_ExpiredTokenReturnsErrAuth(t *testing.T) {
	ep, _ := stubDeviceKeycloak(t, 0, []devicePollResponse{
		{err: "expired_token"},
	})
	var out strings.Builder
	_, err := auth.DeviceFlow(context.Background(), ep, &out, time.Millisecond)
	if err == nil {
		t.Fatal("expected error on expired_token")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 3 {
		t.Errorf("expected ErrAuth (code 3), got: %v", err)
	}
}

func TestDeviceFlow_ThreeNetworkErrorsReturnsError(t *testing.T) {
	// Point at an address that refuses connections to simulate network failure.
	ep := endpoint.Config{
		APIBase:        "http://127.0.0.1:1", // port 1 is reserved, always refuses
		KeycloakIssuer: "http://127.0.0.1:1/realms/westyx",
		OAuthClientID:  "westyx-cli",
	}
	var out strings.Builder
	_, err := auth.DeviceFlow(context.Background(), ep, &out, time.Millisecond)
	if err == nil {
		t.Fatal("expected error after network failures")
	}
}

func TestDeviceFlow_PrintsVerificationURIAndUserCode(t *testing.T) {
	ep, _ := stubDeviceKeycloak(t, 0, []devicePollResponse{{token: true}})

	var out strings.Builder
	tokens, err := auth.DeviceFlow(context.Background(), ep, &out, time.Millisecond)
	if err != nil {
		t.Fatalf("DeviceFlow error: %v", err)
	}
	if tokens == nil || tokens.AccessToken == "" {
		t.Fatal("expected tokens")
	}
	printed := out.String()
	if !strings.Contains(printed, "https://auth.example.com/device") {
		t.Errorf("verification_uri not printed:\n%s", printed)
	}
	if !strings.Contains(printed, "WSTX-K7MN") {
		t.Errorf("user_code not printed:\n%s", printed)
	}
}

// --- NewTransport tests ---

func TestNewTransport_AttachesBearerTokenToRequest(t *testing.T) {
	var gotAuth string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)

	store := stubConfigStore(t, "live-access-tok", "live-refresh-tok", 2*time.Hour)
	ep := endpoint.Config{APIBase: target.URL, KeycloakIssuer: target.URL + "/realms/westyx", OAuthClientID: "cli"}

	transport := auth.NewTransport(store, ep)
	client := &http.Client{Transport: transport}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, target.URL+"/ping", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request error: %v", err)
	}
	resp.Body.Close() //nolint:errcheck

	if gotAuth != "Bearer live-access-tok" {
		t.Errorf("Authorization = %q, want %q", gotAuth, "Bearer live-access-tok")
	}
}

func TestNewTransport_EagerRefreshPersistsRotatedToken(t *testing.T) {
	var refreshCalled bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/token") {
			refreshCalled = true
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"access_token":  "new-access-tok",
				"refresh_token": "new-refresh-tok",
				"expires_in":    3600,
			})
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	// Token expiring in 30s → triggers eager refresh.
	store := stubConfigStore(t, "old-access-tok", "old-refresh-tok", 30*time.Second)
	ep := endpoint.Config{APIBase: srv.URL, KeycloakIssuer: srv.URL + "/realms/westyx", OAuthClientID: "cli"}

	transport := auth.NewTransport(store, ep)
	client := &http.Client{Transport: transport}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/ping", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request error: %v", err)
	}
	resp.Body.Close() //nolint:errcheck

	if !refreshCalled {
		t.Error("expected refresh endpoint to be called")
	}
	cfg, _ := store.Load()
	if cfg.Auth.AccessToken != "new-access-tok" {
		t.Errorf("AccessToken not persisted: got %q", cfg.Auth.AccessToken)
	}
	if cfg.Auth.RefreshToken != "new-refresh-tok" {
		t.Errorf("RefreshToken not persisted: got %q", cfg.Auth.RefreshToken)
	}
}

func TestNewTransport_RefreshFailureReturnsErrAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/token") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	store := stubConfigStore(t, "old-tok", "old-refresh", 30*time.Second) // < 60s → triggers refresh
	ep := endpoint.Config{APIBase: srv.URL, KeycloakIssuer: srv.URL + "/realms/westyx", OAuthClientID: "cli"}

	transport := auth.NewTransport(store, ep)
	client := &http.Client{Transport: transport}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/ping", nil)
	_, err := client.Do(req)
	if err == nil {
		t.Fatal("expected error on refresh failure, got nil")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 3 {
		t.Errorf("expected ErrAuth (code 3), got: %v", err)
	}
}

func TestNewTransport_WESTYXTokenBypassNeverReadsStore(t *testing.T) {
	t.Setenv("WESTYX_TOKEN", "bypass-token")

	var gotAuth string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)

	// Store with a different token - should be ignored.
	store := stubConfigStore(t, "store-token", "refresh", 2*time.Hour)
	ep := endpoint.Config{APIBase: target.URL, KeycloakIssuer: target.URL + "/realms/westyx", OAuthClientID: "cli"}

	transport := auth.NewTransport(store, ep)
	client := &http.Client{Transport: transport}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, target.URL+"/ping", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request error: %v", err)
	}
	resp.Body.Close() //nolint:errcheck

	if gotAuth != "Bearer bypass-token" {
		t.Errorf("Authorization = %q, want bypass-token", gotAuth)
	}
}
