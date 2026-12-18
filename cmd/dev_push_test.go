package cmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

func writeWxFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0644))
	return path
}

const minimalValidWx = `workspace {
  tenant  = "tenant-uuid"
  project = "proj-uuid"
}

service "svc" {
  id   = "svc-existing-uuid"
  type = "backend"
}

config "key" {
  service = "svc"
  value   = "val"
}
`

// --- flag mutual exclusion ---

func TestRunDevPush_OverwriteAndAskMutuallyExclusive(t *testing.T) {
	path := writeWxFile(t, t.TempDir(), ".wx", minimalValidWx)
	env := &cmd.Env{Out: &bytes.Buffer{}}
	err := cmd.RunDevPush(context.Background(), env, path, true, true)
	require.Error(t, err)
	var ce *clierror.CLIError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, 2, ce.Code)
}

// --- file errors ---

func TestRunDevPush_MissingFile(t *testing.T) {
	env := &cmd.Env{Out: &bytes.Buffer{}}
	err := cmd.RunDevPush(context.Background(), env, "/nonexistent/.wx", false, false)
	require.Error(t, err)
}

func TestRunDevPush_UnreadableFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("chmod 0000 has no effect as root")
	}
	dir := t.TempDir()
	path := writeWxFile(t, dir, ".wx", minimalValidWx)
	require.NoError(t, os.Chmod(path, 0000))
	t.Cleanup(func() { os.Chmod(path, 0644) }) //nolint:errcheck

	env := &cmd.Env{Out: &bytes.Buffer{}}
	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.Error(t, err)
}

// --- service validation ---

func TestRunDevPush_EmptyServiceLabel(t *testing.T) {
	input := `workspace {
  tenant  = "t"
  project = "p"
}

service "" {
  id   = ""
  type = "backend"
}
`
	path := writeWxFile(t, t.TempDir(), ".wx", input)
	env := &cmd.Env{Out: &bytes.Buffer{}}
	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.Error(t, err)
	var ce *clierror.CLIError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, 2, ce.Code)
	assert.Contains(t, ce.Msg, "label")
}

func TestRunDevPush_InvalidServiceType(t *testing.T) {
	input := `workspace {
  tenant  = "t"
  project = "p"
}

service "svc" {
  id   = ""
  type = "worker"
}
`
	path := writeWxFile(t, t.TempDir(), ".wx", input)
	env := &cmd.Env{Out: &bytes.Buffer{}}
	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.Error(t, err)
	var ce *clierror.CLIError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, 2, ce.Code)
	assert.Contains(t, ce.Msg, "type")
	assert.Contains(t, ce.Msg, "mobile")
}

func TestRunDevPush_AllViolationsReported(t *testing.T) {
	input := `workspace {
  tenant  = "t"
  project = "p"
}

service "" {
  id   = ""
  type = "invalid"
}
`
	path := writeWxFile(t, t.TempDir(), ".wx", input)
	var out bytes.Buffer
	env := &cmd.Env{Out: &out}
	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.Error(t, err)
	// Both violations should be present in the message
	var ce *clierror.CLIError
	require.ErrorAs(t, err, &ce)
	assert.Contains(t, ce.Msg, "label")
	assert.Contains(t, ce.Msg, "type")
}

// --- valid path ---

func TestRunDevPush_ValidFile_Succeeds(t *testing.T) {
	// Uses a real HTTP server so API calls don't panic.
	h, _, client := newPushHarness(t)
	path := h.writeWx(t, minimalValidWx)
	var out bytes.Buffer
	env := &cmd.Env{Client: client, TenantID: "tenant-uuid", ProjectID: "proj-uuid", Out: &out}
	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.NoError(t, err)
	assert.Contains(t, out.String(), "Push complete")
}

// --- tenant/project resolution ---

func TestRunDevPush_TenantFromWxWorkspace(t *testing.T) {
	// Env has no tenant; wx workspace block provides it.
	h, _, client := newPushHarness(t)
	path := h.writeWx(t, minimalValidWx)
	var out bytes.Buffer
	env := &cmd.Env{Client: client, TenantID: "", ProjectID: "", Out: &out}
	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.NoError(t, err)
}

func TestRunDevPush_NoTenantResolved_Error(t *testing.T) {
	// Neither Env nor wx workspace has a tenant
	input := `service "svc" {
  id   = ""
  type = "backend"
}
`
	path := writeWxFile(t, t.TempDir(), ".wx", input)
	env := &cmd.Env{Out: &bytes.Buffer{}, TenantID: "", ProjectID: ""}
	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.Error(t, err)
}

// --- API integration tests ---

// pushHarness sets up a fake Nexus API server and a dev_push environment.
type pushHarness struct {
	svcCreated    int
	configCreated int
	configUpdated int
	secretCreated int
	flagUpserted  int
	// conflicts tracks which config keys should return 409
	conflicts map[string]bool
	// return these IDs for service creation
	serviceID         string
	personalEnvName   string
	personalEnvCode   int
	personalEnvBody   string
	existingServices  []api.Service
	existingConfigs   []api.ConfigItem
	listConfigsStatus int
	lastServiceReq    api.NewServiceRequest
	dir               string
}

func newPushHarness(t *testing.T) (*pushHarness, *httptest.Server, *api.Client) {
	t.Helper()
	h := &pushHarness{
		conflicts:       make(map[string]bool),
		serviceID:       "srv-uuid-123",
		personalEnvName: "dev-alice",
		personalEnvCode: http.StatusOK,
		existingServices: []api.Service{
			{ID: "svc-existing-uuid", Name: "svc", Env: "dev-alice"},
			{ID: "srv-uuid-123", Name: "svc", Env: "dev-alice"},
		},
		dir: t.TempDir(),
	}
	srv := httptest.NewServer(http.HandlerFunc(h.serveHTTP))
	t.Cleanup(srv.Close)
	client := api.NewClient(srv.URL, srv.Client())
	return h, srv, client
}

func (h *pushHarness) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/personal-environments/me") && r.Method == http.MethodGet:
		h.handlePersonalEnv(w)
	case r.URL.Path == "/v1/admin/services":
		h.handleServices(w, r)
	case strings.Contains(r.URL.Path, "/secrets") && r.Method == http.MethodPost:
		h.secretCreated++
		w.WriteHeader(http.StatusCreated)
	case strings.Contains(r.URL.Path, "/configs"):
		h.handleConfigs(w, r)
	case strings.Contains(r.URL.Path, "/flags"):
		h.handleFlags(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h *pushHarness) handlePersonalEnv(w http.ResponseWriter) {
	if h.personalEnvCode != http.StatusOK {
		w.WriteHeader(h.personalEnvCode)
		if h.personalEnvBody != "" {
			w.Write([]byte(h.personalEnvBody)) //nolint:errcheck
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(api.PersonalEnv{ //nolint:errcheck
		ID: "de-1", ProjectID: "p-uuid", EnvName: h.personalEnvName,
	})
}

func (h *pushHarness) handleServices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		json.NewEncoder(w).Encode(h.existingServices) //nolint:errcheck
		return
	}
	if r.Method == http.MethodPost {
		json.NewDecoder(r.Body).Decode(&h.lastServiceReq) //nolint:errcheck
		h.svcCreated++
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]string{"id": h.serviceID, "name": "svc"}) //nolint:errcheck
		return
	}
	http.NotFound(w, r)
}

func (h *pushHarness) handleConfigs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if h.listConfigsStatus != 0 && h.listConfigsStatus != http.StatusOK {
			w.WriteHeader(h.listConfigsStatus)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if h.existingConfigs == nil {
			w.Write([]byte("[]")) //nolint:errcheck
		} else {
			json.NewEncoder(w).Encode(h.existingConfigs) //nolint:errcheck
		}
	case http.MethodPost:
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body) //nolint:errcheck
		if h.conflicts[body["key"]] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		h.configCreated++
		w.WriteHeader(http.StatusCreated)
	case http.MethodPatch:
		h.configUpdated++
		w.WriteHeader(http.StatusOK)
	default:
		http.NotFound(w, r)
	}
}

func (h *pushHarness) handleFlags(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("[]")) //nolint:errcheck
		return
	}
	if r.Method == http.MethodPost {
		h.flagUpserted++
		w.WriteHeader(http.StatusCreated)
		return
	}
	http.NotFound(w, r)
}

func (h *pushHarness) writeWx(t *testing.T, content string) string {
	t.Helper()
	return writeWxFile(t, h.dir, ".wx", content)
}

func (h *pushHarness) env(t *testing.T, client *api.Client) *cmd.Env {
	t.Helper()
	var buf bytes.Buffer
	return &cmd.Env{
		Client:    client,
		TenantID:  "t-uuid",
		ProjectID: "p-uuid",
		Out:       &buf,
	}
}

func (h *pushHarness) envWithBuf(t *testing.T, client *api.Client, buf *bytes.Buffer) *cmd.Env {
	t.Helper()
	return &cmd.Env{
		Client:    client,
		TenantID:  "t-uuid",
		ProjectID: "p-uuid",
		Out:       buf,
	}
}

const wxWithNewService = `workspace {
  tenant  = "t-uuid"
  project = "p-uuid"
}

service "svc" {
  id   = ""
  type = "backend"
}

config "LOG_LEVEL" {
  service = "svc"
  value   = "debug"
}
`

const wxWithExistingService = `workspace {
  tenant  = "t-uuid"
  project = "p-uuid"
}

service "svc" {
  id   = "srv-uuid-123"
  type = "backend"
}

config "LOG_LEVEL" {
  service = "svc"
  value   = "debug"
}
`

func TestRunDevPush_CreatesServiceAndWritesUUIDBack(t *testing.T) {
	h, _, client := newPushHarness(t)
	path := h.writeWx(t, wxWithNewService)
	env := h.env(t, client)

	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, h.svcCreated)

	// UUID must be written back to the file
	data, _ := os.ReadFile(path)
	assert.Contains(t, string(data), `id   = "srv-uuid-123"`)
}

func TestRunDevPush_PushesConfigResource_Created(t *testing.T) {
	h, _, client := newPushHarness(t)
	path := h.writeWx(t, wxWithExistingService)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, h.configCreated)
	assert.Contains(t, buf.String(), "CREATED")
	assert.Contains(t, buf.String(), "Push complete")
}

func TestRunDevPush_ConfigConflict_Keep_Skips(t *testing.T) {
	h, _, client := newPushHarness(t)
	h.conflicts["LOG_LEVEL"] = true
	path := h.writeWx(t, wxWithExistingService)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.NoError(t, err)
	assert.Equal(t, 0, h.configUpdated)
	assert.Contains(t, buf.String(), "SKIPPED")
}

func TestRunDevPush_ConfigConflict_Overwrite_Updates(t *testing.T) {
	h, _, client := newPushHarness(t)
	h.conflicts["LOG_LEVEL"] = true
	path := h.writeWx(t, wxWithExistingService)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	err := cmd.RunDevPush(context.Background(), env, path, true, false)
	require.NoError(t, err)
	assert.Equal(t, 1, h.configUpdated)
	assert.Contains(t, buf.String(), "UPDATED")
}

func TestRunDevPush_ConfigConflict_DefaultsBlockOverwrite_Updates(t *testing.T) {
	const wxWithDefaultsOverwrite = `workspace {
  tenant  = "t-uuid"
  project = "p-uuid"
}

defaults {
  on_conflict = "overwrite"
}

service "svc" {
  id   = "srv-uuid-123"
  type = "backend"
}

config "LOG_LEVEL" {
  service = "svc"
  value   = "debug"
}
`
	h, _, client := newPushHarness(t)
	h.conflicts["LOG_LEVEL"] = true
	path := h.writeWx(t, wxWithDefaultsOverwrite)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, h.configUpdated)
	assert.Contains(t, buf.String(), "UPDATED")
}

func TestRunDevPush_PushesSecretResource(t *testing.T) {
	wxContent := `workspace {
  tenant  = "t-uuid"
  project = "p-uuid"
}

service "svc" {
  id   = "srv-uuid-123"
  type = "backend"
}

secret "db_password" {
  service = "svc"
  value   = "s3cr3t"
}
`
	h, _, client := newPushHarness(t)
	path := h.writeWx(t, wxContent)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, h.secretCreated)
	assert.Contains(t, buf.String(), "CREATED")
}

func TestRunDevPush_PushesFlagResource(t *testing.T) {
	wxContent := `workspace {
  tenant  = "t-uuid"
  project = "p-uuid"
}

service "svc" {
  id   = "srv-uuid-123"
  type = "backend"
}

flag "new_feature" {
  service = "svc"
  value   = true
}
`
	h, _, client := newPushHarness(t)
	path := h.writeWx(t, wxContent)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, h.flagUpserted)
	assert.Contains(t, buf.String(), "CREATED")
}

func TestRunDevPush_PartialFailure_Exit4(t *testing.T) {
	// Use a server that allows personal env lookup but always errors on configs
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/personal-environments/me"):
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(api.PersonalEnv{ID: "de-1", ProjectID: "p-uuid", EnvName: "dev-alice"}) //nolint:errcheck
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/services":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]api.Service{{ID: "srv-uuid-123", Name: "svc", Env: "dev-alice"}}) //nolint:errcheck
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/configs"):
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte("[]")) //nolint:errcheck
		case strings.Contains(r.URL.Path, "/configs"):
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := api.NewClient(srv.URL, srv.Client())

	h := &pushHarness{dir: t.TempDir()}
	path := h.writeWx(t, wxWithExistingService)
	var buf bytes.Buffer
	env := &cmd.Env{Client: client, TenantID: "t-uuid", ProjectID: "p-uuid", Out: &buf}

	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.Error(t, err)
	var ce *clierror.CLIError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, 4, ce.Code)
	assert.Contains(t, buf.String(), "FAILED")
}

func TestRunDevPush_SummaryLineAlwaysPresent(t *testing.T) {
	h, _, client := newPushHarness(t)
	path := h.writeWx(t, wxWithExistingService)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	cmd.RunDevPush(context.Background(), env, path, false, false) //nolint:errcheck
	assert.Contains(t, buf.String(), "Push complete:")
}

func TestRunDevPush_SkipsSecretsWithoutAValue(t *testing.T) {
	h, _, client := newPushHarness(t)
	path := h.writeWx(t, minimalValidWx+`
secret "db_password" {
  service = "svc"
  value   = ""
}

secret "api_token" {
  service = "svc"
  value   = "t0ken"
}
`)
	var out bytes.Buffer
	env := &cmd.Env{Client: client, TenantID: "tenant-uuid", ProjectID: "proj-uuid", Out: &out}

	require.NoError(t, cmd.RunDevPush(context.Background(), env, path, false, false))
	assert.Equal(t, 1, h.secretCreated, "only the secret that has a value is pushed")
	assert.Regexp(t, `SKIPPED\s+secret\s+db_password\s+no value`, out.String())
}

func TestRunDevPush_NoPersonalEnv_FailsClosed(t *testing.T) {
	for _, code := range []int{http.StatusForbidden, http.StatusNotFound} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			h, _, client := newPushHarness(t)
			h.personalEnvCode = code
			path := h.writeWx(t, minimalValidWx)
			var buf bytes.Buffer
			env := h.envWithBuf(t, client, &buf)

			err := cmd.RunDevPush(context.Background(), env, path, false, false)
			require.Error(t, err)
			var ce *clierror.CLIError
			require.ErrorAs(t, err, &ce)
			assert.Equal(t, 3, ce.Code)
			assert.Contains(t, ce.Msg, "no personal environment")
			assert.Contains(t, ce.Msg, "westyx push --env")
			assert.Equal(t, 0, h.svcCreated, "must not create any service when personal env is missing")
			assert.Equal(t, 0, h.configCreated, "must not mutate any config when personal env is missing")
		})
	}
}

func TestRunDevPush_SharedEnvServiceID_FailsClosed(t *testing.T) {
	h, _, client := newPushHarness(t)
	h.existingServices = []api.Service{} // svc-existing-uuid is NOT in dev-alice
	path := h.writeWx(t, minimalValidWx)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.Error(t, err)
	var ce *clierror.CLIError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, 3, ce.Code)
	assert.Contains(t, ce.Msg, "does not belong to your personal environment")
	assert.Equal(t, 0, h.configCreated)
}

func TestRunDevPush_CreatesServiceInPersonalEnv(t *testing.T) {
	h, _, client := newPushHarness(t)
	wx := `workspace {
  tenant  = "t-uuid"
  project = "p-uuid"
}

service "new-api" {
  id   = ""
  type = "backend"
}
`
	path := h.writeWx(t, wx)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	require.NoError(t, cmd.RunDevPush(context.Background(), env, path, false, false))
	assert.Equal(t, 1, h.svcCreated)
	assert.Equal(t, "dev-alice", h.lastServiceReq.Env)
}

func TestRunDevPush_DistinguishesCreatedUpdatedUnchangedConfigs(t *testing.T) {
	h, _, client := newPushHarness(t)
	h.existingConfigs = []api.ConfigItem{
		{Key: "SAME_KEY", Value: json.RawMessage(`"same-val"`)},
		{Key: "CHANGED_KEY", Value: json.RawMessage(`"old-val"`)},
	}
	wx := `workspace {
  tenant  = "t-uuid"
  project = "p-uuid"
}

service "svc" {
  id   = "svc-existing-uuid"
  type = "backend"
}

config "NEW_KEY" {
  service = "svc"
  value   = "brand-new"
}

config "SAME_KEY" {
  service = "svc"
  value   = "same-val"
}

config "CHANGED_KEY" {
  service = "svc"
  value   = "new-val"
}
`
	path := h.writeWx(t, wx)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	require.NoError(t, cmd.RunDevPush(context.Background(), env, path, true, false))
	assert.Equal(t, 1, h.configCreated)
	assert.Equal(t, 1, h.configUpdated)
	out := buf.String()
	assert.Regexp(t, `CREATED\s+config\s+NEW_KEY`, out)
	assert.Regexp(t, `UNCHANGED\s+config\s+SAME_KEY`, out)
	assert.Regexp(t, `UPDATED\s+config\s+CHANGED_KEY`, out)
	assert.Contains(t, out, "1 created · 1 updated · 1 unchanged")
}

func TestRunDevPush_ListConfigsError_FailsClosedWithoutOverwriting(t *testing.T) {
	h, _, client := newPushHarness(t)
	h.listConfigsStatus = http.StatusInternalServerError
	path := h.writeWx(t, minimalValidWx)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.Error(t, err)
	assert.Equal(t, 0, h.configCreated, "must not upsert when ListConfigs fails")
	assert.Contains(t, buf.String(), "FAILED")
}

func TestRunDevPush_SemanticConfigComparison_HandlesSpecialCharsAndNumbers(t *testing.T) {
	h, _, client := newPushHarness(t)
	h.existingConfigs = []api.ConfigItem{
		{Key: "URL_KEY", Value: json.RawMessage(`"https://a.test/?x=1&y=2"`)},
		{Key: "PORT_KEY", Value: json.RawMessage(`8080`)},
	}
	wx := `workspace {
  tenant  = "t-uuid"
  project = "p-uuid"
}

service "svc" {
  id   = "svc-existing-uuid"
  type = "backend"
}

config "URL_KEY" {
  service = "svc"
  value   = "https://a.test/?x=1&y=2"
}

config "PORT_KEY" {
  service = "svc"
  value   = "8080"
}
`
	path := h.writeWx(t, wx)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	require.NoError(t, cmd.RunDevPush(context.Background(), env, path, false, false))
	assert.Equal(t, 0, h.configCreated)
	assert.Equal(t, 0, h.configUpdated)
	assert.Contains(t, buf.String(), "2 unchanged")
}

func TestRunDevPush_TenantAccessDenied403_SurfacesRealError(t *testing.T) {
	h, _, client := newPushHarness(t)
	h.personalEnvCode = http.StatusForbidden
	h.personalEnvBody = `{"error":"tenant_access_denied"}`
	path := h.writeWx(t, minimalValidWx)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	err := cmd.RunDevPush(context.Background(), env, path, false, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a member of the configured tenant")
	assert.NotContains(t, err.Error(), "no personal environment")
}

func TestRunDevPush_MobileServiceCreatedWithMobileKind(t *testing.T) {
	h, _, client := newPushHarness(t)
	wx := `workspace {
  tenant  = "t-uuid"
  project = "p-uuid"
}

service "ios-app" {
  id   = ""
  type = "mobile"
}

config "API_BASE_URL" {
  service = "ios-app"
  value   = "https://api.westyx.dev"
}

flag "NEW_ONBOARDING" {
  service = "ios-app"
  value   = true
}
`
	path := h.writeWx(t, wx)
	var buf bytes.Buffer
	env := h.envWithBuf(t, client, &buf)

	require.NoError(t, cmd.RunDevPush(context.Background(), env, path, false, false))
	assert.Equal(t, 1, h.svcCreated)
	assert.Equal(t, "mobile", h.lastServiceReq.Kind)
	assert.False(t, h.lastServiceReq.IsUmbrella)
	assert.Equal(t, 1, h.configCreated)
	assert.Equal(t, 1, h.flagUpserted)

	data, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	assert.Contains(t, string(data), `id   = "srv-uuid-123"`)
	assert.Contains(t, string(data), `type = "mobile"`)
}

func TestRunDevPush_MobileServiceRejectsSecrets(t *testing.T) {
	cases := []struct {
		name  string
		value string
	}{
		{name: "with value", value: "s3cr3t"},
		{name: "empty value", value: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, _, client := newPushHarness(t)
			wx := `workspace {
  tenant  = "t-uuid"
  project = "p-uuid"
}

service "ios-app" {
  id   = ""
  type = "mobile"
}

secret "CLIENT_SECRET" {
  service = "ios-app"
  value   = "` + tc.value + `"
}
`
			path := h.writeWx(t, wx)
			var buf bytes.Buffer
			env := h.envWithBuf(t, client, &buf)

			err := cmd.RunDevPush(context.Background(), env, path, false, false)
			require.Error(t, err)
			var ce *clierror.CLIError
			require.ErrorAs(t, err, &ce)
			assert.Equal(t, 2, ce.Code)
			assert.Contains(t, ce.Msg, "mobile")
			assert.Contains(t, ce.Msg, "secret")
			assert.Equal(t, 0, h.svcCreated)
			assert.Equal(t, 0, h.secretCreated)
		})
	}
}
