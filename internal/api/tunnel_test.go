package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/api"
)

func TestMintTunnelToken_SuccessAndTenantHeader(t *testing.T) {
	wantExp := time.Date(2026, 12, 23, 12, 5, 0, 0, time.UTC)
	const tenantID = "11111111-1111-1111-1111-111111111111"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/admin/tunnel/token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if got := r.Header.Get(api.HeaderTenantID); got != tenantID {
			t.Errorf("X-Nexus-Tenant-ID = %q, want %q", got, tenantID)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.TunnelTokenResponse{
			Token:        "hub-ticket-abc",
			ExpiresAt:    wantExp,
			AllowedSlugs: []string{"payments-prod"},
		})
	}))
	defer srv.Close()

	c := api.NewClient(srv.URL, srv.Client())
	c.SetTenantID(tenantID)

	tok, exp, err := c.MintTunnelToken(context.Background())
	if err != nil {
		t.Fatalf("MintTunnelToken: %v", err)
	}
	if tok != "hub-ticket-abc" {
		t.Errorf("token = %q, want hub-ticket-abc", tok)
	}
	if !exp.Equal(wantExp) {
		t.Errorf("expiresAt = %v, want %v", exp, wantExp)
	}
}

func TestMintTunnelToken_RejectsEmptyToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"  "}`))
	}))
	defer srv.Close()

	c := api.NewClient(srv.URL, srv.Client())
	if _, _, err := c.MintTunnelToken(context.Background()); err == nil {
		t.Fatal("expected error for empty token")
	}
}

func TestMintTunnelToken_MapsUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	c := api.NewClient(srv.URL, srv.Client())
	if _, _, err := c.MintTunnelToken(context.Background()); err == nil {
		t.Fatal("expected error on 401")
	}
}
