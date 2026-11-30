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
	serviceID string
	dir       string
}

func newPushHarness(t *testing.T) (*pushHarness, *httptest.Server, *api.Client) {
	t.Helper()
	h := &pushHarness{
		conflicts: make(map[string]bool),
		serviceID: "srv-uuid-123",
		dir:       t.TempDir(),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/services":
			h.svcCreated++
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]string{"id": h.serviceID, "name": "svc"}) //nolint:errcheck

		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/secrets"):
			h.secretCreated++
			w.WriteHeader(http.StatusCreated)

		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/configs"):
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body) //nolint:errcheck
			if h.conflicts[body["key"]] {
				w.WriteHeader(http.StatusConflict)
				return
			}
			h.configCreated++
			w.WriteHeader(http.StatusCreated)

		case r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/configs/"):
			h.configUpdated++
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/flags"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("[]")) //nolint:errcheck

		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/flags"):
			h.flagUpserted++
			w.WriteHeader(http.StatusCreated)

		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	client := api.NewClient(srv.URL, srv.Client())
	return h, srv, client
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
	// Use a server that always errors on configs
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/configs") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		http.NotFound(w, r)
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
