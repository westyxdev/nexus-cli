package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

func stubNexus(t *testing.T, handler http.HandlerFunc) *api.Client {
	t.Helper()
	client, _ := stubNexusURL(t, handler)
	return client
}

// stubNexusURL also returns the stub's base URL, which token-exchange needs:
// it posts to the service's own host rather than to the configured API base.
func stubNexusURL(t *testing.T, handler http.HandlerFunc) (*api.Client, string) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return api.NewClient(srv.URL, srv.Client()), srv.URL
}

func TestGetTenants_ReturnsSliceOn200(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/admin/tenants" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{ //nolint:errcheck
			{"id": "t-1", "name": "Acme", "tenant_role": "owner"},
			{"id": "t-2", "name": "Startup", "tenant_role": "member"},
		})
	})

	tenants, err := client.GetTenants(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tenants) != 2 {
		t.Fatalf("len = %d, want 2", len(tenants))
	}
	if tenants[0].ID != "t-1" || tenants[0].Name != "Acme" || tenants[0].Role != "owner" {
		t.Errorf("tenants[0] = %+v", tenants[0])
	}
}

func TestGetTenants_ErrAuthOn401(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := client.GetTenants(context.Background())
	assertErrAuth(t, err)
}

func TestGetTenants_ErrAuthOn403(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	_, err := client.GetTenants(context.Background())
	assertErrAuth(t, err)
}

func TestGetTenants_Exit1On5xx(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	_, err := client.GetTenants(context.Background())
	if err == nil {
		t.Fatal("expected error on 5xx")
	}
	var cliErr *clierror.CLIError
	if errors.As(err, &cliErr) {
		t.Errorf("expected non-CLIError (exit 1), got CLIError code %d", cliErr.Code)
	}
}

// --- ResolveArg ---

func TestResolveArg_MatchesByUUID(t *testing.T) {
	items := []api.Tenant{
		{ID: "a1b2c3d4-e5f6-7890-abcd-ef1234567890", Name: "Acme"},
		{ID: "b2c3d4e5-f6a7-8901-bcde-f12345678901", Name: "Startup"},
	}
	got, err := api.ResolveArg("a1b2c3d4-e5f6-7890-abcd-ef1234567890", items)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.GetID() != "a1b2c3d4-e5f6-7890-abcd-ef1234567890" {
		t.Errorf("got %q", got.GetID())
	}
}

func TestResolveArg_MatchesCaseInsensitivelyByName(t *testing.T) {
	items := []api.Tenant{
		{ID: "t-1", Name: "Acme Digital"},
	}
	got, err := api.ResolveArg("acme digital", items)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.GetName() != "Acme Digital" {
		t.Errorf("got %q", got.GetName())
	}
}

func TestResolveArg_ErrUsageOnZeroMatches(t *testing.T) {
	items := []api.Tenant{{ID: "t-1", Name: "Acme"}}
	_, err := api.ResolveArg("unknown", items)
	assertErrUsage(t, err)
}

func TestResolveArg_ErrUsageOnMultipleNameMatches(t *testing.T) {
	items := []api.Tenant{
		{ID: "t-1", Name: "Acme"},
		{ID: "t-2", Name: "acme"}, // same name, different case
	}
	_, err := api.ResolveArg("acme", items)
	assertErrUsage(t, err)
	if clierror.ShouldShowUsage(err) {
		t.Error("the argument was spelled correctly - the usage block answers nothing here")
	}
}

// --- GetProjects ---

func TestGetProjects_ReturnsSliceOn200(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		wantPath, wantQuery := "/v1/admin/projects", "tenant_id=t-123"
		if r.URL.Path != wantPath || r.URL.RawQuery != wantQuery {
			t.Errorf("request = %q, want %q?%s", r.URL.String(), wantPath, wantQuery)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{ //nolint:errcheck
			{"id": "p-1", "name": "backend-api", "tier": "s"},
		})
	})

	projects, err := client.GetProjects(context.Background(), "t-123")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(projects) != 1 {
		t.Fatalf("len = %d, want 1", len(projects))
	}
	if projects[0].ID != "p-1" || projects[0].Name != "backend-api" || projects[0].Tier != "s" {
		t.Errorf("projects[0] = %+v", projects[0])
	}
}

func TestGetProjects_ErrAuthOn401(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := client.GetProjects(context.Background(), "t-1")
	assertErrAuth(t, err)
}

func TestGetProjects_Exit1On5xx(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	_, err := client.GetProjects(context.Background(), "t-1")
	if err == nil {
		t.Fatal("expected error on 5xx")
	}
	var cliErr *clierror.CLIError
	if errors.As(err, &cliErr) {
		t.Errorf("expected non-CLIError (exit 1), got code %d", cliErr.Code)
	}
}

// --- GetService ---

func TestGetService_ByID(t *testing.T) {
	svcID := "a1b2c3d4-e5f6-7890-abcd-ef1234567890"
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/admin/services/"+svcID {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"id": svcID, "name": "payments", "kind": "backend",
			"slug": "swift-ocean-a5rx7", "endpoint": "https://swift-ocean-a5rx7.westyx.dev",
			"is_umbrella": false,
		})
	})
	svc, err := client.GetService(context.Background(), svcID, "p-1", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if svc.ID != svcID || svc.Name != "payments" {
		t.Errorf("unexpected service: %+v", svc)
	}
}

func TestGetService_ByName_ListsAndResolves(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/admin/services" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]map[string]any{ //nolint:errcheck
				{"id": "s-1", "name": "payments", "kind": "backend",
					"slug": "swift-ocean", "endpoint": "https://a.westyx.dev", "is_umbrella": false},
			})
			return
		}
		http.NotFound(w, r)
	})
	svc, err := client.GetService(context.Background(), "payments", "p-1", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if svc.Name != "payments" {
		t.Errorf("unexpected service name: %q", svc.Name)
	}
}

func TestGetService_ErrAuthOn401(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := client.GetService(context.Background(), "s-1", "p-1", "")
	assertErrAuth(t, err)
}

// --- TokenExchange ---

func TestTokenExchange_Success(t *testing.T) {
	client, base := stubNexusURL(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/auth/token-exchange" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// The backend's developer-exchange response, key for key
		// (handleDeveloperTokenExchange). A stub that invents its own keys
		// is how a token-less credential shipped.
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"session_token":        "session-token-123",
			"token_type":           "Bearer",
			"expires_in":           28800,
			"service_kind":         "backend",
			"wif_provider":         "developer",
			"allowed_environments": []string{"develop", "test"},
		})
	})
	result, err := client.TokenExchange(context.Background(), base, "svc-1", nil, "keycloak-jwt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Token != "session-token-123" {
		t.Errorf("unexpected token: %q", result.Token)
	}
	if len(result.AllowedEnvironments) != 2 {
		t.Errorf("unexpected environments: %v", result.AllowedEnvironments)
	}
	if result.ExpiresAt.IsZero() {
		t.Error("expected non-zero ExpiresAt")
	}
}

func TestTokenExchange_MapsServerErrors(t *testing.T) {
	tests := []struct {
		status  int
		code    string
		wantMsg string
	}{
		{http.StatusForbidden, "developer_wif_disabled", "Developer WIF is disabled"},
		{http.StatusForbidden, "developer_wif_role_insufficient", "Developer WIF role list"},
		{http.StatusForbidden, "developer_wif_not_authorized", "not a member of this service's project"},
		{http.StatusBadRequest, "frontend_cannot_use_wif", "frontend services cannot use Developer WIF"},
		{http.StatusBadRequest, "mobile_cannot_use_wif", "mobile services cannot use"},
		{http.StatusBadRequest, "service_endpoint_required", "wrong host"},
		{http.StatusUnauthorized, "wif_token_exchange_failed", "login"},
		{http.StatusNotFound, "not found", "no service answers"},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			client, base := stubNexusURL(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				json.NewEncoder(w).Encode(map[string]any{"error": tt.code}) //nolint:errcheck
			})
			_, err := client.TokenExchange(context.Background(), base, "svc-1", nil, "jwt")
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error %q does not contain %q", err.Error(), tt.wantMsg)
			}
			if tt.status == http.StatusUnauthorized || tt.status == http.StatusForbidden {
				assertErrAuth(t, err)
			}
		})
	}
}

func TestTokenExchange_UnknownCodeNamesCodeAndStatus(t *testing.T) {
	client, base := stubNexusURL(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		json.NewEncoder(w).Encode(map[string]any{"error": "some_new_code"}) //nolint:errcheck
	})
	_, err := client.TokenExchange(context.Background(), base, "svc-1", nil, "jwt")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "some_new_code") || !strings.Contains(err.Error(), "418") {
		t.Errorf("error %q must name both the code and the status", err.Error())
	}
}

func TestTokenExchange_PostsToServiceEndpointNotAPIBase(t *testing.T) {
	apiBase := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("token exchange reached the API base at %s", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer apiBase.Close()

	var gotHost, gotPath string
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost, gotPath = r.Host, r.URL.Path
		json.NewEncoder(w).Encode(map[string]any{"session_token": "t", "expires_in": 60}) //nolint:errcheck
	}))
	defer svc.Close()

	client := api.NewClient(apiBase.URL, svc.Client())
	if _, err := client.TokenExchange(context.Background(), svc.URL, "svc-1", nil, "jwt"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotPath != "/v1/auth/token-exchange" {
		t.Errorf("path = %q", gotPath)
	}
	if want := strings.TrimPrefix(svc.URL, "http://"); gotHost != want {
		t.Errorf("host = %q, want %q", gotHost, want)
	}
}

func TestTokenExchange_RejectsEmptyEndpoint(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("no request may be sent without a service endpoint")
	})
	if _, err := client.TokenExchange(context.Background(), "", "svc-1", nil, "jwt"); err == nil {
		t.Fatal("expected an error for an empty endpoint")
	}
}

// --- ListServices ---

func TestListServices_ReturnsSliceOn200(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/admin/services" || r.URL.Query().Get("project_id") != "p-1" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{ //nolint:errcheck
			{"id": "s-1", "name": "payments", "kind": "backend", "slug": "swift-ocean-a5rx7",
				"endpoint": "https://swift-ocean-a5rx7.westyx.dev", "is_umbrella": false},
		})
	})
	svcs, err := client.ListServices(context.Background(), "p-1", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(svcs) != 1 || svcs[0].ID != "s-1" || svcs[0].Endpoint != "https://swift-ocean-a5rx7.westyx.dev" {
		t.Errorf("unexpected services: %+v", svcs)
	}
}

func TestListServices_WithEnvironment_SendsEnvQueryParam(t *testing.T) {
	var gotQuery string
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{}) //nolint:errcheck
	})
	_, err := client.ListServices(context.Background(), "p-1", "develop")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(gotQuery, "env=develop") {
		t.Errorf("expected query to contain env=develop, got %q", gotQuery)
	}
}

func TestListServices_WithoutEnvironment_OmitsEnvQueryParam(t *testing.T) {
	var gotQuery string
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{}) //nolint:errcheck
	})
	_, err := client.ListServices(context.Background(), "p-1", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(gotQuery, "env=") {
		t.Errorf("expected no env param, got query %q", gotQuery)
	}
}

func TestListServices_ErrAuthOn401(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := client.ListServices(context.Background(), "p-1", "")
	assertErrAuth(t, err)
}

// --- ListResources ---

func TestListResources_ReturnsSliceOn200(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/admin/services/s-1/secrets" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{ //nolint:errcheck
			{"kind": "secret", "key": "db_password", "value": "hunter2", "service_id": "s-1"},
			{"kind": "secret", "key": "api_key", "value": "xyz", "service_id": "s-1"},
			{"kind": "secret", "key": "token", "value": "abc", "service_id": "s-1"},
		})
	})
	resources, err := client.ListResources(context.Background(), "s-1", "secrets")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resources) != 3 {
		t.Fatalf("len = %d, want 3", len(resources))
	}
}

func TestListResources_DecodesTypedJSONConfigValues(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/admin/services/s-1/configs" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"key": "str", "value": "go"},
			{"key": "num", "value": 20},
			{"key": "bigint", "value": 9007199254740993},
			{"key": "bool", "value": true},
			{"key": "obj", "value": {"runtime": "go1.26", "port": 4103}},
			{"key": "arr", "value": ["a", 1, false]},
			{"key": "nilval", "value": null}
		]`))
	})

	resources, err := client.ListResources(context.Background(), "s-1", "configs")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]string{
		"str":    "go",
		"num":    "20",
		"bigint": "9007199254740993",
		"bool":   "true",
		"obj":    `{"runtime":"go1.26","port":4103}`,
		"arr":    `["a",1,false]`,
		"nilval": "null",
	}
	if len(resources) != len(want) {
		t.Fatalf("len = %d, want %d", len(resources), len(want))
	}
	for _, r := range resources {
		if r.Kind != "config" {
			t.Errorf("key %q: Kind = %q, want config", r.Key, r.Kind)
		}
		if got := r.Value; got != want[r.Key] {
			t.Errorf("key %q: Value = %q, want %q", r.Key, got, want[r.Key])
		}
	}
}

func TestDoJSONList_SurfacesArrayElementDecodeError(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[{"id": 12345}]`)) //nolint:errcheck
	})
	_, err := client.ListServices(context.Background(), "p-1", "")
	if err == nil {
		t.Fatal("expected decode error, got nil")
	}
	if strings.Contains(err.Error(), "map[string]") {
		t.Fatalf("error should report array element decode error, not map fallback: %v", err)
	}
}

func TestListResources_ErrAuthOn401(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := client.ListResources(context.Background(), "s-1", "secrets")
	assertErrAuth(t, err)
}

// --- shared request/decode core (refactor A) ---

func TestStatusError_CanonicalFormatFromRequest(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("boom")) //nolint:errcheck
	})
	_, err := client.ListServices(context.Background(), "p-1", "")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	// method + path derived from the request; body included; no query string.
	if got := err.Error(); got != "GET /v1/admin/services: server returned 500: boom" {
		t.Errorf("canonical error = %q", got)
	}
}

func TestDoJSON_DecodeErrorOnMalformedBody(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("{not json")) //nolint:errcheck
	})
	_, err := client.ListServices(context.Background(), "p-1", "")
	if err == nil || !strings.Contains(err.Error(), "decode") {
		t.Errorf("expected decode error, got: %v", err)
	}
}

// --- statusTransport 401 vs 403 split (#32) ---

func TestStatusTransport_401SaysRunLogin(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := client.ListResources(context.Background(), "s-1", "secrets")
	assertErrAuth(t, err)
	if !strings.Contains(err.Error(), "login") {
		t.Errorf("401 error should mention login, got: %v", err)
	}
}

func TestStatusTransport_403MapsKnownReason(t *testing.T) {
	cases := []struct {
		code string
		want string
	}{
		{"role_insufficient", "role"},
		{"insufficient_key_scope", "scope"},
		{"tier_excludes_flag_writes", "tier"},
		{"addon_required", "addon"},
		{"tenant_access_denied", "tenant"},
		{"sse_not_supported_for_mobile_service", "mobile"},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusForbidden)
				json.NewEncoder(w).Encode(map[string]string{"error": tc.code}) //nolint:errcheck
			})
			_, err := client.ListResources(context.Background(), "s-1", "secrets")
			assertErrAuth(t, err) // still exit 3
			if strings.Contains(err.Error(), "login") {
				t.Errorf("403 error must not say 'login', got: %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("403 %q should mention %q, got: %v", tc.code, tc.want, err)
			}
		})
	}
}

func TestStatusTransport_403UnknownReasonFallsBackToRaw(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]string{"error": "some_new_code"}) //nolint:errcheck
	})
	_, err := client.ListResources(context.Background(), "s-1", "secrets")
	assertErrAuth(t, err)
	if !strings.Contains(err.Error(), "some_new_code") {
		t.Errorf("unknown 403 reason should surface raw code, got: %v", err)
	}
}

func TestStatusError_MapsMobileBadRequestReasons(t *testing.T) {
	cases := []struct {
		name     string
		errCode  string
		call     func(*api.Client) error
		wantMsgs []string
	}{
		{
			name:    "mobile_cannot_use_secrets",
			errCode: "mobile_cannot_use_secrets",
			call: func(c *api.Client) error {
				return c.CreateSecret(context.Background(), "svc-1", "API_SECRET", "val")
			},
			wantMsgs: []string{"POST /v1/admin/services/svc-1/secrets:", "mobile_cannot_use_secrets", "cannot store secrets"},
		},
		{
			name:    "mobile_cannot_use_wif",
			errCode: "mobile_cannot_use_wif",
			call: func(c *api.Client) error {
				_, err := c.CreateService(context.Background(), api.NewServiceRequest{Name: "ios", Kind: "mobile", AuthMode: "wif"})
				return err
			},
			wantMsgs: []string{"POST /v1/admin/services:", "mobile_cannot_use_wif", "WIF"},
		},
		{
			name:    "mobile_cannot_use_sk_key",
			errCode: "mobile_cannot_use_sk_key",
			call: func(c *api.Client) error {
				_, err := c.CreateAPIKey(context.Background(), "proj-1", api.CreateAPIKeyRequest{Scope: "service", ServiceID: "svc-1", Capability: "backend"})
				return err
			},
			wantMsgs: []string{"POST /v1/admin/projects/proj-1/keys:", "mobile_cannot_use_sk_key", "wxp_"},
		},
		{
			name:    "unknown 400 keeps canonical statusError",
			errCode: "invalid_description",
			call: func(c *api.Client) error {
				_, err := c.CreateService(context.Background(), api.NewServiceRequest{Name: "ios", Kind: "mobile"})
				return err
			},
			wantMsgs: []string{"server returned 400", "invalid_description"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]string{"error": tc.errCode}) //nolint:errcheck
			})
			err := tc.call(client)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			for _, want := range tc.wantMsgs {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err.Error(), want)
				}
			}
		})
	}
}

// helpers

func assertErrAuth(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 3 {
		t.Errorf("expected ErrAuth (code 3), got: %v", err)
	}
}

func assertErrUsage(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Errorf("expected ErrUsage (code 2), got: %v", err)
	}
}

// A 200 that carries no session_token - including one using any other key -
// must fail rather than let dev setup write a credential the SDK will skip.
func TestTokenExchange_RefusesA200WithoutASessionToken(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"no token at all": {"expires_in": 60},
		"a different key": {"token": "t", "expires_in": 60},
		"an empty token":  {"session_token": "", "expires_in": 60},
	} {
		t.Run(name, func(t *testing.T) {
			client, base := stubNexusURL(t, func(w http.ResponseWriter, _ *http.Request) {
				json.NewEncoder(w).Encode(body) //nolint:errcheck
			})
			if _, err := client.TokenExchange(context.Background(), base, "svc-1", nil, "jwt"); err == nil {
				t.Fatal("expected an error for a response without a session_token")
			}
		})
	}
}

func TestSetTenantID_ScopesAdminCallsExceptGetTenantsAndTokenExchange(t *testing.T) {
	const tid = "22222222-2222-2222-2222-222222222222"
	var gotProjectsHeader, gotTenantsHeader, gotExchangeHeader string

	client, base := stubNexusURL(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/admin/tenants":
			gotTenantsHeader = r.Header.Get(api.HeaderTenantID)
			w.Write([]byte(`[]`)) //nolint:errcheck
		case "/v1/admin/projects":
			gotProjectsHeader = r.Header.Get(api.HeaderTenantID)
			w.Write([]byte(`[]`)) //nolint:errcheck
		case "/v1/auth/token-exchange":
			gotExchangeHeader = r.Header.Get(api.HeaderTenantID)
			w.Write([]byte(`{"session_token":"tok","expires_in":3600}`)) //nolint:errcheck
		}
	})

	client.SetTenantID("not-a-uuid")
	_, _ = client.GetProjects(context.Background(), tid)
	if gotProjectsHeader != "" {
		t.Fatalf("non-UUID tenant must not be sent as header; got %q", gotProjectsHeader)
	}

	client.SetTenantID(tid)
	_, err := client.GetTenants(context.Background())
	if err != nil || gotTenantsHeader != "" {
		t.Fatalf("GetTenants must omit X-Nexus-Tenant-ID: header=%q err=%v", gotTenantsHeader, err)
	}
	_, err = client.GetProjects(context.Background(), tid)
	if err != nil || gotProjectsHeader != tid {
		t.Fatalf("GetProjects must carry X-Nexus-Tenant-ID=%s: got %q err=%v", tid, gotProjectsHeader, err)
	}
	_, err = client.TokenExchange(context.Background(), base, "svc-1", nil, "jwt")
	if err != nil || gotExchangeHeader != "" {
		t.Fatalf("TokenExchange must omit X-Nexus-Tenant-ID: got %q err=%v", gotExchangeHeader, err)
	}
}

func TestConfigJSON_PreservesTypedAndLargeIntWireFormat(t *testing.T) {
	var postBody, patchBody string
	client, _ := stubNexusURL(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch r.Method {
		case http.MethodPost:
			postBody = string(raw)
			w.WriteHeader(http.StatusCreated)
		case http.MethodPatch:
			patchBody = string(raw)
			w.WriteHeader(http.StatusOK)
		}
	})

	err := client.CreateConfigJSON(context.Background(), "svc-1", "ui.typed_sample", json.RawMessage(`{"bigIntValue":9007199254740993,"ok":true}`))
	if err != nil {
		t.Fatalf("CreateConfigJSON failed: %v", err)
	}
	if !strings.Contains(postBody, `"bigIntValue":9007199254740993`) || !strings.Contains(postBody, `"ok":true`) {
		t.Fatalf("CreateConfigJSON lost typed JSON precision: %s", postBody)
	}

	err = client.UpdateConfigJSON(context.Background(), "svc-1", "ui.refresh_interval_ms", json.RawMessage(`10000`))
	if err != nil {
		t.Fatalf("UpdateConfigJSON failed: %v", err)
	}
	if strings.TrimSpace(patchBody) != `{"value":10000}` {
		t.Fatalf("UpdateConfigJSON body = %s, want {\"value\":10000}", patchBody)
	}
}

func TestFormatSDKHeader(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"0.4.0", "cli/0.4.0"},
		{"v0.4.0", "cli/0.4.0"},
		{"V1.2.3-rc.1+abc123", "cli/1.2.3-rc.1"},
		{"dev", "cli/0.0.0-dev"},
		{"", "cli/0.0.0-dev"},
		{"  dirty-build ", "cli/0.0.0-dev"},
	}
	for _, tc := range cases {
		if got := api.FormatSDKHeader(tc.in); got != tc.want {
			t.Errorf("FormatSDKHeader(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSDKHeader_SentOnAdminAndTokenExchange(t *testing.T) {
	var gotProjectsHeader, gotExchangeHeader string
	client, base := stubNexusURL(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/admin/projects":
			gotProjectsHeader = r.Header.Get(api.HeaderSDK)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		case "/v1/auth/token-exchange":
			gotExchangeHeader = r.Header.Get(api.HeaderSDK)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"session_token":"s","expires_in":3600}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	// Default before SetVersion is cli/0.0.0-dev.
	if _, err := client.GetProjects(context.Background(), "t-1"); err != nil {
		t.Fatalf("GetProjects default failed: %v", err)
	}
	if gotProjectsHeader != "cli/0.0.0-dev" {
		t.Fatalf("default X-Nexus-SDK = %q, want cli/0.0.0-dev", gotProjectsHeader)
	}

	client.SetVersion("v0.5.0")
	if _, err := client.GetProjects(context.Background(), "t-1"); err != nil {
		t.Fatalf("GetProjects failed: %v", err)
	}
	if gotProjectsHeader != "cli/0.5.0" {
		t.Fatalf("admin X-Nexus-SDK = %q, want cli/0.5.0", gotProjectsHeader)
	}

	if _, err := client.TokenExchange(context.Background(), base, "svc-1", nil, "jwt"); err != nil {
		t.Fatalf("TokenExchange failed: %v", err)
	}
	if gotExchangeHeader != "cli/0.5.0" {
		t.Fatalf("token-exchange X-Nexus-SDK = %q, want cli/0.5.0", gotExchangeHeader)
	}
}

func TestDeleteResources_SuccessNotFoundAndConflict(t *testing.T) {
	t.Parallel()
	ver2 := 2
	cases := []struct {
		name         string
		call         func(*api.Client) error
		wantMethod   string
		wantPath     string
		wantQuery    string
		status       int
		body         map[string]string
		wantErrIs    string
		wantConflict bool
	}{
		{
			name:       "delete secret all versions",
			call:       func(c *api.Client) error { return c.DeleteSecret(context.Background(), "svc-1", "DB_PASS", nil) },
			wantMethod: http.MethodDelete,
			wantPath:   "/v1/admin/services/svc-1/secrets/DB_PASS",
			status:     http.StatusOK,
		},
		{
			name:       "delete secret specific version",
			call:       func(c *api.Client) error { return c.DeleteSecret(context.Background(), "svc-1", "DB_PASS", &ver2) },
			wantMethod: http.MethodDelete,
			wantPath:   "/v1/admin/services/svc-1/secrets/DB_PASS",
			wantQuery:  "version=2",
			status:     http.StatusOK,
		},
		{
			name:       "delete config 200",
			call:       func(c *api.Client) error { return c.DeleteConfig(context.Background(), "svc-1", "APP_PORT") },
			wantMethod: http.MethodDelete,
			wantPath:   "/v1/admin/services/svc-1/configs/APP_PORT",
			status:     http.StatusOK,
		},
		{
			name:       "delete flag 204",
			call:       func(c *api.Client) error { return c.DeleteFlag(context.Background(), "svc-1", "new_checkout") },
			wantMethod: http.MethodDelete,
			wantPath:   "/v1/admin/services/svc-1/flags/new_checkout",
			status:     http.StatusNoContent,
		},
		{
			name:       "delete config 404 returns ErrNotFound",
			call:       func(c *api.Client) error { return c.DeleteConfig(context.Background(), "svc-1", "MISSING") },
			wantMethod: http.MethodDelete,
			wantPath:   "/v1/admin/services/svc-1/configs/MISSING",
			status:     http.StatusNotFound,
			wantErrIs:  "not found",
		},
		{
			name:         "delete secret 409 returns ErrDependencyConflict",
			call:         func(c *api.Client) error { return c.DeleteSecret(context.Background(), "svc-1", "API_KEY", nil) },
			wantMethod:   http.MethodDelete,
			wantPath:     "/v1/admin/services/svc-1/secrets/API_KEY",
			status:       http.StatusConflict,
			body:         map[string]string{"error": "dependency_exists"},
			wantErrIs:    "active config",
			wantConflict: true,
		},
		{
			name:         "delete flag 409 returns ErrDependencyConflict with message",
			call:         func(c *api.Client) error { return c.DeleteFlag(context.Background(), "svc-1", "beta_ui") },
			wantMethod:   http.MethodDelete,
			wantPath:     "/v1/admin/services/svc-1/flags/beta_ui",
			status:       http.StatusConflict,
			body:         map[string]string{"error": "dependency_exists", "message": "referenced by config FEATURE_MAP"},
			wantErrIs:    "conflict (referenced by config FEATURE_MAP)",
			wantConflict: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tc.wantMethod || r.URL.Path != tc.wantPath || r.URL.RawQuery != tc.wantQuery {
					t.Errorf("got %s %s?%s, want %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery, tc.wantMethod, tc.wantPath, tc.wantQuery)
				}
				w.WriteHeader(tc.status)
				if tc.body != nil {
					_ = json.NewEncoder(w).Encode(tc.body)
				}
			})

			err := tc.call(client)
			assertDeleteResourceError(t, err, tc.wantErrIs, tc.wantConflict)
		})
	}
}

func assertDeleteResourceError(t *testing.T, err error, wantErrIs string, wantConflict bool) {
	t.Helper()
	if wantErrIs == "" {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", wantErrIs)
	}
	if !strings.Contains(err.Error(), wantErrIs) {
		t.Fatalf("error %q does not contain %q", err.Error(), wantErrIs)
	}
	var conflict *api.ErrDependencyConflict
	if wantConflict && !errors.As(err, &conflict) {
		t.Fatalf("expected *api.ErrDependencyConflict, got %T", err)
	}
}

func TestUmbrellaLinkUnlinkAndServiceUmbrellaIDs(t *testing.T) {
	t.Parallel()

	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/services/11111111-1111-1111-1111-111111111111":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"11111111-1111-1111-1111-111111111111","name":"payments","kind":"backend","env":"prod","is_umbrella":false,"umbrella_ids":["22222222-2222-2222-2222-222222222222","33333333-3333-3333-3333-333333333333"]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/services/svc-1/umbrellas":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if body["umbrella_id"] != "umb-1" {
				t.Fatalf("umbrella_id = %q, want umb-1", body["umbrella_id"])
			}
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/admin/services/svc-1/umbrellas/umb-1":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"message":"unlinked"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	svc, err := client.GetService(context.Background(), "11111111-1111-1111-1111-111111111111", "proj-1", "")
	if err != nil {
		t.Fatalf("GetService failed: %v", err)
	}
	if len(svc.UmbrellaIDs) != 2 || svc.UmbrellaIDs[0] != "22222222-2222-2222-2222-222222222222" {
		t.Fatalf("UmbrellaIDs = %v", svc.UmbrellaIDs)
	}
	if err := client.LinkUmbrella(context.Background(), "svc-1", "umb-1"); err != nil {
		t.Fatalf("LinkUmbrella failed: %v", err)
	}
	if err := client.UnlinkUmbrella(context.Background(), "svc-1", "umb-1"); err != nil {
		t.Fatalf("UnlinkUmbrella failed: %v", err)
	}
}
