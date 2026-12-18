package cmd_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/auth"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
)

// --- test harness ---

type loginHarness struct {
	configDir string
	ep        endpoint.Config
	doAuth    cmd.AuthFn
}

func newLoginHarness(t *testing.T, tenants, projects []map[string]any) *loginHarness {
	t.Helper()
	h := &loginHarness{configDir: filepath.Join(t.TempDir(), "westyx")}

	keycloak := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/token") {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"access_token":  "tok-access",
				"refresh_token": "tok-refresh",
				"expires_in":    3600,
				"id_token":      fakeIDToken("dev@example.com"),
			})
		}
	}))
	t.Cleanup(keycloak.Close)

	nexus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/admin/tenants":
			json.NewEncoder(w).Encode(tenants) //nolint:errcheck
		case "/v1/admin/projects":
			json.NewEncoder(w).Encode(projects) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(nexus.Close)

	h.ep = endpoint.Config{
		APIBase:        nexus.URL,
		KeycloakIssuer: keycloak.URL + "/realms/westyx",
		OAuthClientID:  "westyx-cli",
	}
	openURL := func(authURL string) error {
		parsed, _ := url.Parse(authURL)
		redirectURI := parsed.Query().Get("redirect_uri")
		state := parsed.Query().Get("state")
		go http.Get(redirectURI + "?code=auth-code&state=" + url.QueryEscape(state)) //nolint:errcheck
		return nil
	}
	h.doAuth = func(ctx context.Context, ep endpoint.Config) (*auth.Tokens, error) {
		return auth.PKCEFlow(ctx, ep, openURL)
	}
	return h
}

func (h *loginHarness) store(t *testing.T) *config.Store {
	t.Helper()
	s, _ := config.OpenAt(h.configDir)
	return s
}

func (h *loginHarness) run(t *testing.T, force bool) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	loginErr := cmd.RunLogin(context.Background(), h.ep, h.doAuth, h.configDir, &out, &errOut, force)
	return out.String(), errOut.String(), loginErr
}

func fakeIDToken(email string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`))
	payload, _ := json.Marshal(map[string]string{"email": email})
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

// --- tests ---

func TestLogin_WritesTokensAndContextOnSuccess(t *testing.T) {
	h := newLoginHarness(t,
		[]map[string]any{{"id": "t-1", "name": "Acme Digital", "tenant_role": "owner"}},
		[]map[string]any{{"id": "p-1", "name": "backend-api", "tier": "s"}},
	)

	stdout, _, err := h.run(t, false)
	if err != nil {
		t.Fatalf("login error: %v", err)
	}

	cfg, _ := h.store(t).Load()
	if cfg.Auth.AccessToken != "tok-access" {
		t.Errorf("AccessToken = %q, want tok-access", cfg.Auth.AccessToken)
	}
	if cfg.Context.Tenant.ID != "t-1" {
		t.Errorf("Tenant.ID = %q, want t-1", cfg.Context.Tenant.ID)
	}
	if cfg.Context.Project.ID != "p-1" {
		t.Errorf("Project.ID = %q, want p-1", cfg.Context.Project.ID)
	}
	if !strings.Contains(stdout, "Logged in as dev@example.com") {
		t.Errorf("success message missing from stdout:\n%s", stdout)
	}
}

func TestLogin_PreservesActiveTenantIfStillAccessible(t *testing.T) {
	h := newLoginHarness(t,
		[]map[string]any{
			{"id": "t-1", "name": "Acme Digital", "tenant_role": "owner"},
			{"id": "t-2", "name": "Startup Inc", "tenant_role": "member"},
		},
		[]map[string]any{{"id": "p-1", "name": "backend", "tier": "s"}},
	)
	// Pre-seed context only (no auth tokens → no overwrite prompt).
	h.store(t).Save(&config.Config{Context: config.ContextConfig{ //nolint:errcheck
		Tenant: config.NamedRef{ID: "t-2", Name: "Startup Inc"},
	}})

	if _, _, err := h.run(t, false); err != nil {
		t.Fatalf("login error: %v", err)
	}

	cfg, _ := h.store(t).Load()
	if cfg.Context.Tenant.ID != "t-2" {
		t.Errorf("expected preserved tenant t-2, got %q", cfg.Context.Tenant.ID)
	}
}

func TestLogin_AlphabeticalFallbackWhenNoActiveTenant(t *testing.T) {
	h := newLoginHarness(t,
		[]map[string]any{
			{"id": "t-z", "name": "Zebra Corp", "tenant_role": "owner"},
			{"id": "t-a", "name": "Alpha Ltd", "tenant_role": "owner"},
		},
		[]map[string]any{},
	)

	if _, _, err := h.run(t, false); err != nil {
		t.Fatalf("login error: %v", err)
	}

	cfg, _ := h.store(t).Load()
	if cfg.Context.Tenant.ID != "t-a" {
		t.Errorf("expected alphabetically-first tenant t-a, got %q", cfg.Context.Tenant.ID)
	}
}

func TestLogin_ZeroTenants_WritesTokensNoContext(t *testing.T) {
	h := newLoginHarness(t, []map[string]any{}, []map[string]any{})

	_, stderr, err := h.run(t, false)
	if err != nil {
		t.Fatalf("login error: %v", err)
	}

	cfg, _ := h.store(t).Load()
	if cfg.Auth.AccessToken == "" {
		t.Error("expected access token to be written")
	}
	if cfg.Context.Tenant.ID != "" {
		t.Errorf("expected no active tenant, got %q", cfg.Context.Tenant.ID)
	}
	if !strings.Contains(stderr, "don't belong to any tenant") {
		t.Errorf("expected zero-tenant warning on stderr:\n%s", stderr)
	}
}

func TestLogin_ExistingTokens_ForceSkipsPrompt(t *testing.T) {
	h := newLoginHarness(t,
		[]map[string]any{{"id": "t-1", "name": "Acme", "tenant_role": "owner"}},
		[]map[string]any{},
	)
	h.store(t).Save(&config.Config{Auth: config.AuthConfig{AccessToken: "old-token"}}) //nolint:errcheck

	if _, _, err := h.run(t, true); err != nil { // --force
		t.Fatalf("login with --force error: %v", err)
	}

	cfg, _ := h.store(t).Load()
	if cfg.Auth.AccessToken != "tok-access" {
		t.Errorf("expected new token after --force, got %q", cfg.Auth.AccessToken)
	}
}

func TestLogin_DeviceFlow_WritesTokensOnSuccess(t *testing.T) {
	// Construct a device-flow harness: Keycloak handles /auth/device + /token;
	// Nexus handles tenant + project endpoints.
	keycloak := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/auth/device") {
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"device_code": "dev-code", "user_code": "WSTX-TEST",
				"verification_uri": "https://auth.example.com/device",
				"expires_in":       300, "interval": 0,
			})
			return
		}
		if strings.Contains(r.URL.Path, "/token") {
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"access_token":  "device-tok",
				"refresh_token": "device-refresh",
				"expires_in":    3600,
				"id_token":      fakeIDToken("device@example.com"),
			})
		}
	}))
	t.Cleanup(keycloak.Close)

	nexus := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/admin/tenants":
			json.NewEncoder(w).Encode([]map[string]any{{"id": "t-d", "name": "DevTenant", "tenant_role": "owner"}}) //nolint:errcheck
		case "/v1/admin/projects":
			json.NewEncoder(w).Encode([]map[string]any{}) //nolint:errcheck
		}
	}))
	t.Cleanup(nexus.Close)

	ep := endpoint.Config{
		APIBase:        nexus.URL,
		KeycloakIssuer: keycloak.URL + "/realms/westyx",
		OAuthClientID:  "westyx-cli",
	}
	configDir := filepath.Join(t.TempDir(), "westyx")
	doAuth := func(ctx context.Context, epArg endpoint.Config) (*auth.Tokens, error) {
		return auth.DeviceFlow(ctx, epArg, &bytes.Buffer{}, time.Millisecond)
	}

	var out, errOut bytes.Buffer
	if err := cmd.RunLogin(context.Background(), ep, doAuth, configDir, &out, &errOut, false); err != nil {
		t.Fatalf("device flow login error: %v", err)
	}

	store, _ := config.OpenAt(configDir)
	cfg, _ := store.Load()
	if cfg.Auth.AccessToken != "device-tok" {
		t.Errorf("AccessToken = %q, want device-tok", cfg.Auth.AccessToken)
	}
	if cfg.Context.Tenant.ID != "t-d" {
		t.Errorf("Tenant.ID = %q, want t-d", cfg.Context.Tenant.ID)
	}
}

func TestLogin_PersistsEndpointOnlyWhenExplicit(t *testing.T) {
	t.Run("explicit --endpoint persists trimmed URL", func(t *testing.T) {
		h := newLoginHarness(t,
			[]map[string]any{{"id": "t-1", "name": "Acme", "tenant_role": "owner"}},
			[]map[string]any{},
		)

		var out, errOut bytes.Buffer
		err := cmd.RunLoginWithOptions(context.Background(), cmd.LoginOptions{
			Endpoint:        h.ep,
			DoAuth:          h.doAuth,
			ConfigDir:       h.configDir,
			Out:             &out,
			ErrOut:          &errOut,
			PersistEndpoint: "https://nexus.corp.internal/",
		})
		if err != nil {
			t.Fatalf("RunLoginWithOptions error: %v", err)
		}

		cfg, err := h.store(t).Load()
		if err != nil {
			t.Fatalf("Load config: %v", err)
		}
		if cfg.Endpoint != "https://nexus.corp.internal" {
			t.Errorf("cfg.Endpoint = %q, want https://nexus.corp.internal", cfg.Endpoint)
		}
	})

	t.Run("temporary env override does not overwrite persisted endpoint", func(t *testing.T) {
		h := newLoginHarness(t,
			[]map[string]any{{"id": "t-1", "name": "Acme", "tenant_role": "owner"}},
			[]map[string]any{},
		)
		if err := h.store(t).Save(&config.Config{Endpoint: "https://saved.corp.internal"}); err != nil {
			t.Fatalf("seed config: %v", err)
		}

		var out, errOut bytes.Buffer
		err := cmd.RunLoginWithOptions(context.Background(), cmd.LoginOptions{
			Endpoint:  h.ep,
			DoAuth:    h.doAuth,
			ConfigDir: h.configDir,
			Out:       &out,
			ErrOut:    &errOut,
		})
		if err != nil {
			t.Fatalf("RunLoginWithOptions error: %v", err)
		}

		cfg, err := h.store(t).Load()
		if err != nil {
			t.Fatalf("Load config: %v", err)
		}
		if cfg.Endpoint != "https://saved.corp.internal" {
			t.Errorf("cfg.Endpoint = %q, want preserved https://saved.corp.internal", cfg.Endpoint)
		}
	})
}

func TestLogin_ExplicitProfilePreservesActiveAndIsolatesTokens(t *testing.T) {
	h := newLoginHarness(t,
		[]map[string]any{{"id": "t-work", "name": "WorkTenant", "tenant_role": "owner"}},
		[]map[string]any{},
	)
	// Seed existing active default profile.
	defStore, err := config.OpenAtProfile(h.configDir, "default")
	if err != nil {
		t.Fatal(err)
	}
	if err := defStore.Save(&config.Config{
		Auth: config.AuthConfig{AccessToken: "def-tok", RefreshToken: "def-ref", UserEmail: "def@example.com"},
	}); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	err = cmd.RunLoginWithOptions(context.Background(), cmd.LoginOptions{
		Endpoint:        h.ep,
		DoAuth:          h.doAuth,
		ConfigDir:       h.configDir,
		Out:             &out,
		ErrOut:          &errOut,
		Profile:         "work",
		ExplicitProfile: true,
	})
	if err != nil {
		t.Fatalf("RunLoginWithOptions error: %v", err)
	}

	// Active profile must remain default, and hint must be printed.
	active, _ := defStore.ActiveProfile()
	if active != "default" {
		t.Errorf("ActiveProfile = %q, want default", active)
	}
	if !strings.Contains(out.String(), "Run 'westyx profile use work' to make it default") {
		t.Errorf("expected profile switch hint in output, got: %q", out.String())
	}

	// Default tokens remain untouched; work tokens saved separately.
	defCfg, _ := defStore.Load()
	if defCfg.Auth.AccessToken != "def-tok" {
		t.Errorf("default token overwritten: %q", defCfg.Auth.AccessToken)
	}
	workStore, _ := config.OpenAtProfile(h.configDir, "work")
	workCfg, _ := workStore.Load()
	if workCfg.Context.Tenant.ID != "t-work" {
		t.Errorf("work tenant = %q, want t-work", workCfg.Context.Tenant.ID)
	}
}

// Compile-time check that RunLogin is exported with expected signature.
var _ = cmd.RunLogin
var _ io.Writer
