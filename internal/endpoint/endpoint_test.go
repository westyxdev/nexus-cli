package endpoint_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/endpoint"
)

func TestResolve_OverrideReplacesAPIBaseOnlyWhenDiscoveryUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	defaults, _ := endpoint.Resolve("")
	custom, err := endpoint.Resolve(srv.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if custom.APIBase != srv.URL {
		t.Errorf("APIBase = %q, want %q", custom.APIBase, srv.URL)
	}
	if custom.KeycloakIssuer != defaults.KeycloakIssuer {
		t.Errorf("KeycloakIssuer changed: got %q, want %q", custom.KeycloakIssuer, defaults.KeycloakIssuer)
	}
	if custom.OAuthClientID != defaults.OAuthClientID {
		t.Errorf("OAuthClientID changed: got %q, want %q", custom.OAuthClientID, defaults.OAuthClientID)
	}
}

func TestResolve_DiscoversKeycloakIssuerFromVersionEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/version" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"v1.0.0","keycloak_issuer":"https://sso.selfhosted.local/realms/custom","oauth_client_id":"custom-cli"}`))
	}))
	defer srv.Close()

	cfg, err := endpoint.Resolve(srv.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.KeycloakIssuer != "https://sso.selfhosted.local/realms/custom" {
		t.Errorf("KeycloakIssuer = %q, want discovered issuer", cfg.KeycloakIssuer)
	}
	if cfg.OAuthClientID != "custom-cli" {
		t.Errorf("OAuthClientID = %q, want custom-cli", cfg.OAuthClientID)
	}
}

func TestResolve_EnvVarsOverrideDiscovery(t *testing.T) {
	t.Setenv("WESTYX_KEYCLOAK_ISSUER", "https://override.local/realms/r1/")
	t.Setenv("WESTYX_OAUTH_CLIENT_ID", "override-client")

	cfg, err := endpoint.Resolve("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.KeycloakIssuer != "https://override.local/realms/r1" {
		t.Errorf("KeycloakIssuer = %q, want override", cfg.KeycloakIssuer)
	}
	if cfg.OAuthClientID != "override-client" {
		t.Errorf("OAuthClientID = %q, want override-client", cfg.OAuthClientID)
	}
}

func TestResolve_DefaultsReturnHardcodedConstants(t *testing.T) {
	cfg, err := endpoint.Resolve("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.APIBase == "" {
		t.Error("APIBase should not be empty")
	}
	if cfg.KeycloakIssuer == "" {
		t.Error("KeycloakIssuer should not be empty")
	}
	if cfg.OAuthClientID == "" {
		t.Error("OAuthClientID should not be empty")
	}
}

func TestResolveWithClient_UsesProvidedTransport(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"keycloak_issuer":"https://custom-sso.local/realms/r","oauth_client_id":"cid"}`))
	}))
	defer srv.Close()

	var used bool
	hc := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		used = true
		return http.DefaultTransport.RoundTrip(req)
	})}
	cfg, err := endpoint.ResolveWithClient(srv.URL, hc)
	if err != nil {
		t.Fatalf("ResolveWithClient: %v", err)
	}
	if !used {
		t.Fatal("expected custom client transport to be used")
	}
	if cfg.KeycloakIssuer != "https://custom-sso.local/realms/r" {
		t.Errorf("KeycloakIssuer = %q", cfg.KeycloakIssuer)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
