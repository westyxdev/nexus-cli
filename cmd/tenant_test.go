package cmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/westyxdev/nexus-cli/internal/projectconfig"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
)

// --- harness ---

type tenantHarness struct {
	configDir string
	cwd       string
	client    *api.Client
}

func newTenantHarness(t *testing.T, tenants []map[string]any) *tenantHarness {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/admin/tenants" {
			json.NewEncoder(w).Encode(tenants) //nolint:errcheck
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	return &tenantHarness{
		configDir: filepath.Join(t.TempDir(), "westyx"),
		cwd:       t.TempDir(),
		client:    api.NewClient(srv.URL, srv.Client()),
	}
}

func (h *tenantHarness) store(t *testing.T) *config.Store {
	t.Helper()
	s, _ := config.OpenAt(h.configDir)
	return s
}

func (h *tenantHarness) runList(t *testing.T, format, activeTenantID string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	env := &cmd.Env{
		Client:   h.client,
		Store:    h.store(t),
		TenantID: activeTenantID,
		Format:   format,
		Out:      &out,
	}
	err := cmd.RunTenantList(context.Background(), env)
	return out.String(), err
}

func (h *tenantHarness) runSet(t *testing.T, arg string, quiet bool) (string, error) {
	t.Helper()
	var out bytes.Buffer
	env := &cmd.Env{
		Client: h.client,
		Store:  h.store(t),
		CWD:    h.cwd,
		Quiet:  quiet,
		Out:    &out,
	}
	err := cmd.RunTenantSet(context.Background(), env, arg)
	return out.String(), err
}

var defaultTenants = []map[string]any{
	{"id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890", "name": "Acme Digital", "tenant_role": "owner"},
	{"id": "b2c3d4e5-f6a7-8901-bcde-f12345678901", "name": "Startup Inc", "tenant_role": "member"},
}

// --- tenant list ---

func TestTenantList_TableShowsHeadersAndActiveMarker(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	out, err := h.runList(t, "table", "a1b2c3d4-e5f6-7890-abcd-ef1234567890")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"ID", "NAME", "ROLE", "ACTIVE", "Acme Digital", "Startup Inc"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if !strings.Contains(lines[1], "*") {
		t.Errorf("expected active marker on Acme row:\n%s", out)
	}
	if strings.Contains(lines[2], "*") {
		t.Errorf("expected no active marker on Startup row:\n%s", out)
	}
}

func TestTenantList_JSONProducesValidArray(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	out, err := h.runList(t, "json", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, out)
	}
	if len(got) != 2 {
		t.Errorf("expected 2 items, got %d", len(got))
	}
}

func TestTenantList_PlainProducesNamesOnly(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	out, err := h.runList(t, "plain", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d:\n%s", len(lines), out)
	}
	if lines[0] != "Acme Digital" || lines[1] != "Startup Inc" {
		t.Errorf("unexpected lines: %v", lines)
	}
}

// --- tenant set ---

func TestTenantSet_ByNameWritesIDAndNameToConfig(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	out, err := h.runSet(t, "Acme Digital", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Active tenant set to") {
		t.Errorf("expected success message, got: %q", out)
	}
	cfg, _ := h.store(t).Load()
	if cfg.Context.Tenant.ID != "a1b2c3d4-e5f6-7890-abcd-ef1234567890" {
		t.Errorf("Tenant.ID = %q", cfg.Context.Tenant.ID)
	}
	if cfg.Context.Tenant.Name != "Acme Digital" {
		t.Errorf("Tenant.Name = %q", cfg.Context.Tenant.Name)
	}
}

func TestTenantSet_ByUUIDResolvesDirectly(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	_, err := h.runSet(t, "b2c3d4e5-f6a7-8901-bcde-f12345678901", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cfg, _ := h.store(t).Load()
	if cfg.Context.Tenant.Name != "Startup Inc" {
		t.Errorf("Tenant.Name = %q, want Startup Inc", cfg.Context.Tenant.Name)
	}
}

func TestTenantSet_UnknownNameReturnsErrUsage(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	_, err := h.runSet(t, "no-such-tenant", false)
	if err == nil {
		t.Fatal("expected error for unknown name")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Errorf("expected ErrUsage (code 2), got: %v", err)
	}
}

func TestTenantSet_DifferentTenantClearsProject(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	h.store(t).Save(&config.Config{ //nolint:errcheck
		Context: config.ContextConfig{
			Tenant:  config.NamedRef{ID: "old-tenant", Name: "Old"},
			Project: config.NamedRef{ID: "p-1", Name: "backend"},
		},
	})

	if _, err := h.runSet(t, "Acme Digital", false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cfg, _ := h.store(t).Load()
	if cfg.Context.Project.ID != "" {
		t.Errorf("expected project to be cleared, got %q", cfg.Context.Project.ID)
	}
}

func TestTenantSet_WestYXConfigPresentDefaultNPromptLeavesFileUnchanged(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)

	westYXDir := filepath.Join(h.cwd, ".westyx")
	if err := os.MkdirAll(westYXDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfgContent := "workspace {\n  tenant = \"old-tenant\"\n}\n"
	cfgPath := filepath.Join(westYXDir, "config")
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := h.runSet(t, "Acme Digital", true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != cfgContent {
		t.Errorf(".westyx/config was modified:\n%s", string(got))
	}
}

func TestTenantSet_WESTYXTokenWithNoTenantReturnsErrUsage(t *testing.T) {
	t.Setenv("WESTYX_TOKEN", "some-token")
	h := newTenantHarness(t, defaultTenants)
	_ = h
	t.Skip("WESTYX_TOKEN guard without --tenant is enforced at cobra layer - tested via integration")
}

// --- prompt paths ---

func westYXConfigDir(t *testing.T, h *tenantHarness, content string) string {
	t.Helper()
	dir := filepath.Join(h.cwd, ".westyx")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTenantSet_PromptYesUpdatesTenantInWestYXConfig(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	cfgPath := westYXConfigDir(t, h, "workspace {\n  tenant = \"old-tenant\"\n}\n")

	var out bytes.Buffer
	env := &cmd.Env{
		Client: h.client,
		Store:  h.store(t),
		CWD:    h.cwd,
		In:     strings.NewReader("y\n"),
		Out:    &out,
	}
	if err := cmd.RunTenantSet(context.Background(), env, "Acme Digital"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := projectconfig.Parse(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, perr := uuid.Parse(parsed.Tenant); perr != nil {
		t.Errorf("the workspace must hold the tenant's id, not its name; got %q", parsed.Tenant)
	}
	if !strings.Contains(string(got), "# workspace: tenant Acme Digital") {
		t.Errorf("the name belongs in the comment above the block:\n%s", string(got))
	}
	if !strings.Contains(out.String(), "[y/N]") {
		t.Errorf("expected prompt in output, got: %q", out.String())
	}
}

func TestTenantSet_PreservesEnvironmentInWestYXConfig(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	cfgPath := westYXConfigDir(t, h, "workspace {\n  tenant = \"old-tenant\"\n  environment = \"prod\"\n}\n")

	env := &cmd.Env{
		Client: h.client,
		Store:  h.store(t),
		CWD:    h.cwd,
		In:     strings.NewReader("y\n"),
		Out:    &bytes.Buffer{},
	}
	if err := cmd.RunTenantSet(context.Background(), env, "Acme Digital"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `environment = "prod"`) {
		t.Errorf("expected environment to survive tenant set, got:\n%s", string(got))
	}
}

func TestTenantSet_PromptNoLeavesWestYXConfigUnchanged(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	original := "workspace {\n  tenant = \"old-tenant\"\n}\n"
	cfgPath := westYXConfigDir(t, h, original)

	env := &cmd.Env{
		Client: h.client,
		Store:  h.store(t),
		CWD:    h.cwd,
		In:     strings.NewReader("n\n"),
		Out:    &bytes.Buffer{},
	}
	if err := cmd.RunTenantSet(context.Background(), env, "Acme Digital"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf(".westyx/config was modified after 'n' answer:\n%s", string(got))
	}
}

func TestTenantSet_NilInSkipsPromptEvenWithWestYXConfig(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	original := "workspace {\n  tenant = \"old-tenant\"\n}\n"
	cfgPath := westYXConfigDir(t, h, original)

	env := &cmd.Env{
		Client: h.client,
		Store:  h.store(t),
		CWD:    h.cwd,
		In:     nil, // non-interactive
		Out:    &bytes.Buffer{},
	}
	if err := cmd.RunTenantSet(context.Background(), env, "Acme Digital"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf(".westyx/config was modified in non-interactive mode:\n%s", string(got))
	}
}

// A project belongs to one tenant: switching tenant must not leave the old
// tenant's project in the workspace, as the global context already does not.
func TestTenantSet_DifferentTenantClearsProjectInWestYXConfig(t *testing.T) {
	h := newTenantHarness(t, defaultTenants)
	cfgPath := westYXConfigDir(t, h,
		"workspace {\n  tenant  = \"a1b2c3d4-e5f6-7890-abcd-ef1234567890\"\n  project = \"c3d4e5f6-a7b8-9012-cdef-123456789012\"\n}\n")
	env := &cmd.Env{Client: h.client, Store: h.store(t), CWD: h.cwd, In: strings.NewReader("y\n"), Out: &bytes.Buffer{}}

	if err := cmd.RunTenantSet(context.Background(), env, "Startup Inc"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	parsed, err := projectconfig.Parse(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Project != "" {
		t.Errorf("the previous tenant's project stayed in the workspace: %q", parsed.Project)
	}
}

// --- tenant create ---

func TestTenantCreate_TableAndJSON(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/admin/me/tenants" {
			http.NotFound(w, r)
			return
		}
		json.NewDecoder(r.Body).Decode(&gotBody) //nolint:errcheck
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"id":               "t-created-1",
			"name":             gotBody["name"],
			"tenant_role":      "owner",
			"billing_currency": "EUR",
		})
	}))
	defer srv.Close()

	client := api.NewClient(srv.URL, srv.Client())

	var out bytes.Buffer
	env := &cmd.Env{Client: client, Format: "table", Out: &out}
	err := cmd.RunTenantCreate(context.Background(), env, api.CreateTenantRequest{
		Name:            "Acme EU",
		BillingCurrency: "eur",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "✓ Tenant created: Acme EU (t-created-1)") {
		t.Errorf("unexpected output: %q", out.String())
	}
	if gotBody["billing_currency"] != "EUR" {
		t.Errorf("expected normalized EUR currency, got: %v", gotBody["billing_currency"])
	}

	out.Reset()
	env.Format = "json"
	err = cmd.RunTenantCreate(context.Background(), env, api.CreateTenantRequest{Name: "Acme JSON"})
	if err != nil {
		t.Fatalf("unexpected json error: %v", err)
	}
	if !strings.Contains(out.String(), `"id":"t-created-1"`) {
		t.Errorf("unexpected json output: %q", out.String())
	}
}

func TestTenantCreate_InvalidCurrencyReturnsErrUsage(t *testing.T) {
	env := &cmd.Env{Format: "table", Out: &bytes.Buffer{}}
	err := cmd.RunTenantCreate(context.Background(), env, api.CreateTenantRequest{
		Name:            "Acme",
		BillingCurrency: "GBP",
	})
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Errorf("expected ErrUsage (code 2), got: %v", err)
	}
}
