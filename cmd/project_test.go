package cmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

type projectHarness struct {
	configDir string
	cwd       string
	client    *api.Client
}

func newProjectHarness(t *testing.T, tenants []map[string]any, projects []map[string]any) *projectHarness {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	t.Cleanup(srv.Close)

	return &projectHarness{
		configDir: filepath.Join(t.TempDir(), "westyx"),
		cwd:       t.TempDir(),
		client:    api.NewClient(srv.URL, srv.Client()),
	}
}

func (h *projectHarness) store(t *testing.T) *config.Store {
	t.Helper()
	s, _ := config.OpenAt(h.configDir)
	return s
}

func (h *projectHarness) runList(t *testing.T, tenantID, format, activeProjectID string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	env := &cmd.Env{
		Client:    h.client,
		Store:     h.store(t),
		TenantID:  tenantID,
		ProjectID: activeProjectID,
		Format:    format,
		Out:       &out,
	}
	err := cmd.RunProjectList(context.Background(), env)
	return out.String(), err
}

func (h *projectHarness) runSet(t *testing.T, projectArg, tenantID string, newTenantRef *config.NamedRef, quiet bool) (string, error) {
	t.Helper()
	var out bytes.Buffer
	env := &cmd.Env{
		Client:   h.client,
		Store:    h.store(t),
		TenantID: tenantID,
		CWD:      h.cwd,
		Quiet:    quiet,
		Out:      &out,
	}
	err := cmd.RunProjectSet(context.Background(), env, projectArg, newTenantRef)
	return out.String(), err
}

var defaultTenantForProjects = []map[string]any{
	{"id": "t-1", "name": "Acme", "tenant_role": "owner"},
}

var defaultProjects = []map[string]any{
	{"id": "c3d4e5f6-a7b8-9012-cdef-123456789012", "name": "backend-api", "tier": "s"},
	{"id": "d4e5f6a7-b8c9-0123-def0-234567890123", "name": "data-pipeline", "tier": "xs"},
}

// --- project list ---

func TestProjectList_NoActiveTenantReturnsErrUsage(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)
	_, err := h.runList(t, "", "table", "")
	if err == nil {
		t.Fatal("expected error without active tenant")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Errorf("expected ErrUsage (code 2), got: %v", err)
	}
}

func TestProjectList_TableShowsHeadersAndActiveMarker(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)
	activeID := "c3d4e5f6-a7b8-9012-cdef-123456789012"
	out, err := h.runList(t, "t-1", "table", activeID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"ID", "NAME", "TIER", "ACTIVE", "backend-api", "data-pipeline"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if !strings.Contains(lines[1], "*") {
		t.Errorf("expected active marker on backend-api row:\n%s", out)
	}
	if strings.Contains(lines[2], "*") {
		t.Errorf("expected no marker on data-pipeline row:\n%s", out)
	}
}

func TestProjectList_JSONProducesValidArray(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)
	out, err := h.runList(t, "t-1", "json", "")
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

func TestProjectList_PlainProducesNamesOnly(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)
	out, err := h.runList(t, "t-1", "plain", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d:\n%s", len(lines), out)
	}
	if lines[0] != "backend-api" || lines[1] != "data-pipeline" {
		t.Errorf("unexpected lines: %v", lines)
	}
}

// --- project set ---

func TestProjectSet_ByNameWritesIDAndNameToConfig(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)
	out, err := h.runSet(t, "backend-api", "t-1", nil, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Active project set to") {
		t.Errorf("expected success message, got: %q", out)
	}
	cfg, _ := h.store(t).Load()
	if cfg.Context.Project.ID != "c3d4e5f6-a7b8-9012-cdef-123456789012" {
		t.Errorf("Project.ID = %q", cfg.Context.Project.ID)
	}
	if cfg.Context.Project.Name != "backend-api" {
		t.Errorf("Project.Name = %q", cfg.Context.Project.Name)
	}
}

func TestProjectSet_WithNewTenantUpdatesTenanAndProjectAtomically(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)

	newTenant := &config.NamedRef{ID: "t-new", Name: "New Tenant"}
	if _, err := h.runSet(t, "backend-api", "t-new", newTenant, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cfg, _ := h.store(t).Load()
	if cfg.Context.Tenant.ID != "t-new" {
		t.Errorf("Tenant.ID = %q, want t-new", cfg.Context.Tenant.ID)
	}
	if cfg.Context.Project.ID != "c3d4e5f6-a7b8-9012-cdef-123456789012" {
		t.Errorf("Project.ID = %q", cfg.Context.Project.ID)
	}
}

func TestProjectSet_UnknownNameReturnsErrUsage(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)
	_, err := h.runSet(t, "no-such-project", "t-1", nil, false)
	if err == nil {
		t.Fatal("expected error for unknown project")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Errorf("expected ErrUsage (code 2), got: %v", err)
	}
}

func TestProjectSet_WestYXConfigPresentQuietLeavesFileUnchanged(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)

	westYXDir := filepath.Join(h.cwd, ".westyx")
	if err := os.MkdirAll(westYXDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfgContent := "workspace {\n  tenant = \"t-1\"\n  project = \"old-project\"\n}\n"
	cfgPath := filepath.Join(westYXDir, "config")
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := h.runSet(t, "backend-api", "t-1", nil, true); err != nil {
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

// --- prompt paths ---

func projectWestYXConfigDir(t *testing.T, h *projectHarness, content string) string {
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

func TestProjectSet_PromptYesUpdatesProjectInWestYXConfig(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)
	cfgPath := projectWestYXConfigDir(t, h, "workspace {\n  tenant = \"Acme\"\n  project = \"old-project\"\n}\n")

	var out bytes.Buffer
	env := &cmd.Env{
		Client:   h.client,
		Store:    h.store(t),
		TenantID: "t-1",
		CWD:      h.cwd,
		In:       strings.NewReader("y\n"),
		Out:      &out,
	}
	if err := cmd.RunProjectSet(context.Background(), env, "backend-api", nil); err != nil {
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
	if parsed.Project == "backend-api" || parsed.Project == "" {
		t.Errorf("the workspace must hold the project's id, not its name; got %q", parsed.Project)
	}
	if !strings.Contains(string(got), "project backend-api") {
		t.Errorf("the name belongs in the comment above the block:\n%s", string(got))
	}
	if !strings.Contains(out.String(), "[y/N]") {
		t.Errorf("expected prompt in output, got: %q", out.String())
	}
}

func TestProjectSet_PreservesEnvironmentInWestYXConfig(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)
	cfgPath := projectWestYXConfigDir(t, h, "workspace {\n  tenant = \"Acme\"\n  project = \"old-project\"\n  environment = \"prod\"\n}\n")

	env := &cmd.Env{
		Client:   h.client,
		Store:    h.store(t),
		TenantID: "t-1",
		CWD:      h.cwd,
		In:       strings.NewReader("y\n"),
		Out:      &bytes.Buffer{},
	}
	if err := cmd.RunProjectSet(context.Background(), env, "backend-api", nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `environment = "prod"`) {
		t.Errorf("expected environment to survive project set, got:\n%s", string(got))
	}
}

func TestProjectSet_PromptNoLeavesWestYXConfigUnchanged(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)
	original := "workspace {\n  tenant = \"Acme\"\n  project = \"old-project\"\n}\n"
	cfgPath := projectWestYXConfigDir(t, h, original)

	env := &cmd.Env{
		Client:   h.client,
		Store:    h.store(t),
		TenantID: "t-1",
		CWD:      h.cwd,
		In:       strings.NewReader("n\n"),
		Out:      &bytes.Buffer{},
	}
	if err := cmd.RunProjectSet(context.Background(), env, "backend-api", nil); err != nil {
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

func TestProjectSet_NilInSkipsPromptEvenWithWestYXConfig(t *testing.T) {
	h := newProjectHarness(t, defaultTenantForProjects, defaultProjects)
	original := "workspace {\n  tenant = \"Acme\"\n  project = \"old-project\"\n}\n"
	cfgPath := projectWestYXConfigDir(t, h, original)

	env := &cmd.Env{
		Client:   h.client,
		Store:    h.store(t),
		TenantID: "t-1",
		CWD:      h.cwd,
		In:       nil, // non-interactive
		Out:      &bytes.Buffer{},
	}
	if err := cmd.RunProjectSet(context.Background(), env, "backend-api", nil); err != nil {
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

// --- project create ---

func newProjectCreateTestServer(t *testing.T, bodies *[]map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/admin/projects" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body) //nolint:errcheck
		*bodies = append(*bodies, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"id":   "proj-new-1",
			"name": body["name"],
			"tier": "s",
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestProjectCreate_DefaultAndNoDefaultEnvs(t *testing.T) {
	var bodies []map[string]any
	srv := newProjectCreateTestServer(t, &bodies)

	client := api.NewClient(srv.URL, srv.Client())

	t.Run("default omits create_default_environments", func(t *testing.T) {
		var out bytes.Buffer
		env := &cmd.Env{Client: client, TenantID: "t-1", Format: "table", Out: &out}
		err := cmd.RunProjectCreate(context.Background(), env, api.CreateProjectRequest{Name: "payments", Tier: "s"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out.String(), "✓ Project created: payments (proj-new-1)") {
			t.Errorf("unexpected output: %q", out.String())
		}
		if _, exists := bodies[0]["create_default_environments"]; exists {
			t.Errorf("expected create_default_environments omitted by default, got: %v", bodies[0])
		}
	})

	t.Run("no-default-envs sends create_default_environments=false", func(t *testing.T) {
		var out bytes.Buffer
		env := &cmd.Env{Client: client, TenantID: "t-1", Format: "json", Out: &out}
		f := false
		err := cmd.RunProjectCreate(context.Background(), env, api.CreateProjectRequest{
			Name:                      "empty-proj",
			CreateDefaultEnvironments: &f,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got, ok := bodies[1]["create_default_environments"].(bool); !ok || got {
			t.Errorf("expected create_default_environments=false, got: %v", bodies[1])
		}
		if !strings.Contains(out.String(), `"name":"empty-proj"`) {
			t.Errorf("unexpected json output: %q", out.String())
		}
	})
}

func TestProjectCreate_NoTenantReturnsErrUsage(t *testing.T) {
	var out bytes.Buffer
	env := &cmd.Env{TenantID: "", Format: "table", Out: &out}
	err := cmd.RunProjectCreate(context.Background(), env, api.CreateProjectRequest{Name: "payments"})
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Errorf("expected ErrUsage (code 2), got: %v", err)
	}
}

// --- project auth-mode ---

func TestProjectAuthMode_TableAndJSON(t *testing.T) {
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
		json.NewEncoder(w).Encode(map[string]any{"ok": true}) //nolint:errcheck
	}))
	defer srv.Close()

	client := api.NewClient(srv.URL, srv.Client())
	var out bytes.Buffer
	env := &cmd.Env{Client: client, ProjectID: "proj-1", Format: "table", Out: &out}

	if err := cmd.RunProjectAuthMode(context.Background(), env, "wif"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotMode != "wif" || !strings.Contains(out.String(), "Project auth mode set to wif") {
		t.Errorf("mode=%q out=%q", gotMode, out.String())
	}

	err := cmd.RunProjectAuthMode(context.Background(), env, "invalid")
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Errorf("expected ErrUsage (code 2), got: %v", err)
	}
}
