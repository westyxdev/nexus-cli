package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/api"
)

func TestCreateTenant_OmitsTenantHeaderAndDecodesResponse(t *testing.T) {
	var gotTenantHeader string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/admin/me/tenants" {
			http.NotFound(w, r)
			return
		}
		gotTenantHeader = r.Header.Get(api.HeaderTenantID)
		json.NewDecoder(r.Body).Decode(&gotBody) //nolint:errcheck
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"id":               "t-new-1",
			"name":             gotBody["name"],
			"tenant_role":      "owner",
			"billing_currency": "EUR",
		})
	}))
	defer srv.Close()

	c := api.NewClient(srv.URL, srv.Client())
	c.SetTenantID("a1b2c3d4-e5f6-7890-abcd-ef1234567890")

	got, err := c.CreateTenant(context.Background(), api.CreateTenantRequest{
		Name:            "Acme EU",
		BillingCurrency: "EUR",
	})
	if err != nil {
		t.Fatalf("CreateTenant error: %v", err)
	}
	if gotTenantHeader != "" {
		t.Errorf("expected no %s header on /v1/admin/me/tenants, got %q", api.HeaderTenantID, gotTenantHeader)
	}
	if got.ID != "t-new-1" || got.Name != "Acme EU" || got.Role != "owner" {
		t.Errorf("unexpected tenant: %+v", got)
	}
}

func TestUpdateProjectAuthMode(t *testing.T) {
	var gotMode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/v1/admin/projects/proj-1/auth-mode" {
			http.NotFound(w, r)
			return
		}
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body) //nolint:errcheck
		gotMode = body["auth_mode"]
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "wif_service_count": 2}) //nolint:errcheck
	}))
	defer srv.Close()

	c := api.NewClient(srv.URL, srv.Client())
	res, err := c.UpdateProjectAuthMode(context.Background(), "proj-1", "wif")
	if err != nil {
		t.Fatalf("UpdateProjectAuthMode error: %v", err)
	}
	if gotMode != "wif" || !res.OK || res.WIFServiceCount != 2 {
		t.Errorf("unexpected result: mode=%q res=%+v", gotMode, res)
	}
}

func newTrustPolicyTestServer(t *testing.T, paths *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		writeTrustPolicyFixture(w, r)
	}))
}

func writeTrustPolicyFixture(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/trust-policies"):
		json.NewEncoder(w).Encode([]api.TrustPolicy{{ID: "tp-1", Provider: "gcp", Subject: "sub-1"}}) //nolint:errcheck
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/trust-policies/tp-1"):
		json.NewEncoder(w).Encode(api.TrustPolicy{ID: "tp-1", Provider: "gcp", Subject: "sub-1"}) //nolint:errcheck
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/trust-policies"):
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(api.TrustPolicy{ID: "tp-2", Provider: "aws_iam", Subject: "arn:aws:iam::123:role/app"}) //nolint:errcheck
	case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/trust-policies/tp-1"):
		json.NewEncoder(w).Encode(api.TrustPolicy{ID: "tp-1", Provider: "gcp", Subject: "sub-updated"}) //nolint:errcheck
	case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/trust-policies/tp-1"):
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func TestTrustPolicyCRUD_ServiceAndProjectScopes(t *testing.T) {
	var paths []string
	srv := newTrustPolicyTestServer(t, &paths)
	defer srv.Close()

	c := api.NewClient(srv.URL, srv.Client())
	ctx := context.Background()

	list, err := c.ListTrustPolicies(ctx, api.TrustPolicyScopeService, "svc-1")
	if err != nil || len(list) != 1 {
		t.Fatalf("ListTrustPolicies(service): len=%d err=%v", len(list), err)
	}
	got, err := c.GetTrustPolicy(ctx, api.TrustPolicyScopeProject, "proj-1", "tp-1")
	if err != nil || got.ID != "tp-1" {
		t.Fatalf("GetTrustPolicy(project): got=%+v err=%v", got, err)
	}
	created, err := c.CreateTrustPolicy(ctx, api.TrustPolicyScopeService, "svc-1", api.TrustPolicyRequest{
		Provider: "aws_iam",
		Subject:  "arn:aws:iam::123:role/app",
	})
	if err != nil || created.ID != "tp-2" {
		t.Fatalf("CreateTrustPolicy: got=%+v err=%v", created, err)
	}
	updated, err := c.UpdateTrustPolicy(ctx, api.TrustPolicyScopeService, "svc-1", "tp-1", api.TrustPolicyRequest{Subject: "sub-updated"})
	if err != nil || updated.Subject != "sub-updated" {
		t.Fatalf("UpdateTrustPolicy: got=%+v err=%v", updated, err)
	}
	if err := c.DeleteTrustPolicy(ctx, api.TrustPolicyScopeProject, "proj-1", "tp-1"); err != nil {
		t.Fatalf("DeleteTrustPolicy: %v", err)
	}

	assertPathsEqual(t, paths, []string{
		"GET /v1/admin/services/svc-1/trust-policies",
		"GET /v1/admin/projects/proj-1/trust-policies/tp-1",
		"POST /v1/admin/services/svc-1/trust-policies",
		"PATCH /v1/admin/services/svc-1/trust-policies/tp-1",
		"DELETE /v1/admin/projects/proj-1/trust-policies/tp-1",
	})
}

func assertPathsEqual(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("paths=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("path[%d]=%q want=%q", i, got[i], want[i])
		}
	}
}

func TestAuthMigrationEndpoints(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/v1/admin/services/svc-1/auth-migration":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(api.AuthMigrationStatus{AuthMode: "both", Source: "api_key", Target: "wif", DaysRemaining: 14}) //nolint:errcheck
		case "/v1/admin/services/svc-1/auth-migration/start",
			"/v1/admin/services/svc-1/auth-migration/complete",
			"/v1/admin/services/svc-1/auth-migration/cancel",
			"/v1/admin/services/svc-1/auth-migration/extend":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := api.NewClient(srv.URL, srv.Client())
	ctx := context.Background()

	st, err := c.GetAuthMigration(ctx, "svc-1")
	if err != nil || st.AuthMode != "both" || st.DaysRemaining != 14 {
		t.Fatalf("GetAuthMigration: st=%+v err=%v", st, err)
	}
	if err := c.StartAuthMigration(ctx, "svc-1", "wif"); err != nil {
		t.Fatalf("StartAuthMigration: %v", err)
	}
	if err := c.ExtendAuthMigration(ctx, "svc-1", 7); err != nil {
		t.Fatalf("ExtendAuthMigration: %v", err)
	}
	if err := c.CompleteAuthMigration(ctx, "svc-1", api.AuthMigrationFinalizeRequest{
		CleanupServiceTrustPolicies: true,
		AcknowledgeMissingAPIKey:    true,
	}); err != nil {
		t.Fatalf("CompleteAuthMigration: %v", err)
	}
	if err := c.CancelAuthMigration(ctx, "svc-1", api.AuthMigrationFinalizeRequest{}); err != nil {
		t.Fatalf("CancelAuthMigration: %v", err)
	}
	if len(seen) != 5 {
		t.Fatalf("expected 5 calls, got %v", seen)
	}
}

func TestAuthMigrationFinalize_FlagsAnd412MissingAPIKey(t *testing.T) {
	var gotBody api.AuthMigrationFinalizeRequest
	return412 := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&gotBody) //nolint:errcheck
		if return412 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPreconditionFailed)
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"error":                       "missing_active_api_key",
				"missing_api_key_service_ids": []string{"svc-1"},
			})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := api.NewClient(srv.URL, srv.Client())
	ctx := context.Background()

	err := c.CompleteAuthMigration(ctx, "svc-1", api.AuthMigrationFinalizeRequest{
		CleanupServiceTrustPolicies: true,
		AcknowledgeMissingAPIKey:    true,
	})
	if err != nil {
		t.Fatalf("CompleteAuthMigration: %v", err)
	}
	if !gotBody.CleanupServiceTrustPolicies || !gotBody.AcknowledgeMissingAPIKey {
		t.Fatalf("expected both finalize flags in body, got %+v", gotBody)
	}

	return412 = true
	err = c.CancelAuthMigration(ctx, "svc-1", api.AuthMigrationFinalizeRequest{})
	if !errors.Is(err, api.ErrMissingActiveAPIKey) {
		t.Fatalf("expected ErrMissingActiveAPIKey on 412, got %v", err)
	}
}

func TestTrustPolicy_JWKSErrorMapping(t *testing.T) {
	codes := []struct {
		code string
		want string
	}{
		{"invalid_jwks_provider", "--provider kubernetes"},
		{"jwks_mutually_exclusive", "mutually exclusive"},
		{"invalid_jwks_url", "valid HTTPS URL"},
		{"invalid_static_jwks", "1-10 public RSA keys"},
	}

	for _, tc := range codes {
		t.Run(tc.code, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]string{"error": tc.code}) //nolint:errcheck
			}))
			defer srv.Close()

			c := api.NewClient(srv.URL, srv.Client())
			_, err := c.CreateTrustPolicy(context.Background(), api.TrustPolicyScopeService, "svc-1", api.TrustPolicyRequest{
				Provider: "kubernetes",
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), tc.code) {
				t.Fatalf("expected error containing %q and %q, got: %v", tc.want, tc.code, err)
			}
		})
	}
}
