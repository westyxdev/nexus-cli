package cmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

const (
	testTenantUUID  = "11111111-1111-1111-1111-111111111111"
	testProjectUUID = "22222222-2222-2222-2222-222222222222"
)

const sharedPushWx = `workspace {
  tenant  = "11111111-1111-1111-1111-111111111111"
  project = "22222222-2222-2222-2222-222222222222"
}

service "api" {
  id   = ""
  type = "backend"
}

secret "DB_PASSWORD" {
  service = "api"
  value   = "super-secret-value-never-logged"
}

config "APP_PORT" {
  service = "api"
  value   = "8080"
}

flag "ENABLE_BETA" {
  service = "api"
  value   = "true"
}
`

func newSharedPushServer(t *testing.T, envs []api.ProjectEnvironment, existingServices []api.Service, existingResources map[string][]api.Resource, forbidWrites bool) (*httptest.Server, *[]string, *string) {
	t.Helper()
	var writes []string
	var lastTenantHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := r.Header.Get("X-Nexus-Tenant-ID"); h != "" {
			lastTenantHeader = h
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/projects/"+testProjectUUID+"/environments":
			_ = json.NewEncoder(w).Encode(api.ProjectEnvironments{
				ProjectID:    testProjectUUID,
				Tier:         "s",
				Environments: envs,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/services":
			if existingServices == nil {
				existingServices = []api.Service{}
			}
			_ = json.NewEncoder(w).Encode(existingServices)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/services":
			if forbidWrites {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"env_access_read_only"}`))
				return
			}
			var body api.NewServiceRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			writes = append(writes, "POST service:"+body.Name+"@"+body.Env)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.ServiceCreated{ID: "svc-created-1", Name: body.Name, Env: body.Env})
		case r.Method == http.MethodGet && (r.URL.Path == "/v1/admin/services/svc-1/secrets" || r.URL.Path == "/v1/admin/services/svc-1/configs" || r.URL.Path == "/v1/admin/services/svc-1/flags"):
			items := existingResources[r.URL.Path]
			if items == nil {
				items = []api.Resource{}
			}
			_ = json.NewEncoder(w).Encode(items)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/services/svc-1/secrets":
			if forbidWrites {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"env_access_read_only"}`))
				return
			}
			writes = append(writes, "POST secret")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/services/svc-1/configs":
			if forbidWrites {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"env_access_read_only"}`))
				return
			}
			writes = append(writes, "POST config")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPatch && r.URL.Path == "/v1/admin/services/svc-1/configs/APP_PORT":
			writes = append(writes, "PATCH config:APP_PORT")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admin/services/svc-1/flags":
			writes = append(writes, "POST flag")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPatch && r.URL.Path == "/v1/admin/services/svc-1/flags/ENABLE_BETA":
			writes = append(writes, "PATCH flag:ENABLE_BETA")
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &writes, &lastTenantHeader
}

func TestRunPush_ResolvesImportSourceAndSkipsExistingByDefault(t *testing.T) {
	envs := []api.ProjectEnvironment{
		{Slug: "prod", EnvClass: "prod_grade", Level: 1, Enabled: true},
		{Slug: "qa", EnvClass: "non_prod", Level: 3, Enabled: true},
		{Slug: "sandbox", EnvClass: "non_prod", Level: 4, Enabled: true, IsImportSource: true},
	}
	existing := map[string][]api.Resource{
		"/v1/admin/services/svc-1/secrets": {{Kind: "secret", Key: "DB_PASSWORD", Source: "service"}},
		"/v1/admin/services/svc-1/configs": {{Kind: "config", Key: "APP_PORT", Source: "umbrella:shared"}},
		"/v1/admin/services/svc-1/flags":   {{Kind: "flag", Key: "ENABLE_BETA", Source: "service"}},
	}
	srv, writes, tenantHeader := newSharedPushServer(t, envs, []api.Service{{ID: "svc-1", Name: "api", Env: "sandbox"}}, existing, false)

	var out bytes.Buffer
	env := &cmd.Env{Client: api.NewClient(srv.URL, srv.Client()), Out: &out}
	path := writeWxFile(t, t.TempDir(), ".wx", sharedPushWx)

	err := cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path})
	require.NoError(t, err)

	output := out.String()
	assert.Equal(t, "11111111-1111-1111-1111-111111111111", *tenantHeader, "workspace tenant from .wx must be sent on X-Nexus-Tenant-ID")
	assert.Contains(t, output, `Pushing to shared environment "sandbox"`)
	assert.Contains(t, output, "1 created · 0 updated · 2 skipped · 0 failed")
	assert.NotContains(t, output, "super-secret-value-never-logged", "secret value must never be printed")
	assert.Equal(t, []string{"POST config"}, *writes, "inherited umbrella config must not block service-level create")
}

func TestRunPush_FillsUnsetSecretPlaceholderWithoutOverwrite(t *testing.T) {
	envs := []api.ProjectEnvironment{
		{Slug: "sandbox", EnvClass: "non_prod", Level: 4, Enabled: true, IsImportSource: true},
	}
	existing := map[string][]api.Resource{
		"/v1/admin/services/svc-1/secrets": {{Kind: "secret", Key: "DB_PASSWORD", Source: "service", NotSet: true}},
		"/v1/admin/services/svc-1/configs": {{Kind: "config", Key: "APP_PORT", Source: "service"}},
		"/v1/admin/services/svc-1/flags":   {{Kind: "flag", Key: "ENABLE_BETA", Source: "service"}},
	}
	srv, writes, _ := newSharedPushServer(t, envs, []api.Service{{ID: "svc-1", Name: "api", Env: "sandbox"}}, existing, false)

	var out bytes.Buffer
	env := &cmd.Env{Client: api.NewClient(srv.URL, srv.Client()), Out: &out}
	path := writeWxFile(t, t.TempDir(), ".wx", sharedPushWx)

	err := cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path})
	require.NoError(t, err)
	assert.Equal(t, []string{"POST secret"}, *writes)
}

func TestRunPush_FallsBackToLowestPriorityNonProdWhenNoImportSource(t *testing.T) {
	envs := []api.ProjectEnvironment{
		{Slug: "prod", EnvClass: "prod_grade", Level: 1, Enabled: true},
		{Slug: "qa", EnvClass: "non_prod", Level: 3, Enabled: true},
		{Slug: "alpha-dev", EnvClass: "non_prod", Level: 5, Enabled: true},
	}
	srv, _, _ := newSharedPushServer(t, envs, []api.Service{{ID: "svc-1", Name: "api", Env: "alpha-dev"}}, map[string][]api.Resource{}, false)

	var out bytes.Buffer
	env := &cmd.Env{Client: api.NewClient(srv.URL, srv.Client()), Out: &out}
	path := writeWxFile(t, t.TempDir(), ".wx", sharedPushWx)

	err := cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path, DryRun: true})
	require.NoError(t, err)
	assert.Contains(t, out.String(), `Dry run against shared environment "alpha-dev"`)
}

func TestRunPush_DryRunWritesNothingAndHidesSecretValues(t *testing.T) {
	envs := []api.ProjectEnvironment{
		{Slug: "sandbox", EnvClass: "non_prod", Level: 4, Enabled: true, IsImportSource: true},
	}
	existing := map[string][]api.Resource{
		"/v1/admin/services/svc-1/secrets": {},
		"/v1/admin/services/svc-1/configs": {{Kind: "config", Key: "APP_PORT", Source: "service"}},
		"/v1/admin/services/svc-1/flags":   {},
	}
	srv, writes, _ := newSharedPushServer(t, envs, []api.Service{{ID: "svc-1", Name: "api", Env: "sandbox"}}, existing, false)

	var out bytes.Buffer
	env := &cmd.Env{Client: api.NewClient(srv.URL, srv.Client()), Out: &out}
	path := writeWxFile(t, t.TempDir(), ".wx", sharedPushWx)

	err := cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path, DryRun: true, Overwrite: true})
	require.NoError(t, err)

	output := out.String()
	assert.Contains(t, output, "Dry run complete (sandbox): 2 would create · 1 would update · 0 would skip · 0 failed")
	assert.NotContains(t, output, "super-secret-value-never-logged")
	assert.Empty(t, *writes, "dry-run must perform zero mutating requests")
}

func TestRunPush_OverwriteUpdatesExistingResources(t *testing.T) {
	envs := []api.ProjectEnvironment{
		{Slug: "develop", EnvClass: "non_prod", Level: 4, Enabled: true, IsImportSource: true},
	}
	existing := map[string][]api.Resource{
		"/v1/admin/services/svc-1/secrets": {{Kind: "secret", Key: "DB_PASSWORD", Source: "service"}},
		"/v1/admin/services/svc-1/configs": {{Kind: "config", Key: "APP_PORT", Source: "service"}},
		"/v1/admin/services/svc-1/flags":   {},
	}
	srv, writes, _ := newSharedPushServer(t, envs, []api.Service{{ID: "svc-1", Name: "api", Env: "develop"}}, existing, false)

	var out bytes.Buffer
	env := &cmd.Env{Client: api.NewClient(srv.URL, srv.Client()), Out: &out}
	path := writeWxFile(t, t.TempDir(), ".wx", sharedPushWx)

	err := cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path, EnvSlug: "develop", Overwrite: true})
	require.NoError(t, err)
	assert.Contains(t, out.String(), "1 created · 2 updated · 0 skipped · 0 failed")
	assert.Equal(t, []string{"POST secret", "PATCH config:APP_PORT", "POST flag"}, *writes)
}

func TestRunPush_RefusesProdGradeDisabledAndPersonalDevEnvs(t *testing.T) {
	envs := []api.ProjectEnvironment{
		{Slug: "prod", EnvClass: "prod_grade", Level: 1, Enabled: true},
		{Slug: "off-env", EnvClass: "non_prod", Level: 4, Enabled: false},
	}
	srv, _, _ := newSharedPushServer(t, envs, nil, nil, false)
	env := &cmd.Env{Client: api.NewClient(srv.URL, srv.Client()), Out: &bytes.Buffer{}}
	path := writeWxFile(t, t.TempDir(), ".wx", sharedPushWx)

	var ce *clierror.CLIError
	err := cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path, EnvSlug: "prod"})
	require.ErrorAs(t, err, &ce)
	assert.Contains(t, ce.Msg, "non_prod")

	err = cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path, EnvSlug: "off-env"})
	require.ErrorAs(t, err, &ce)
	assert.Contains(t, ce.Msg, "disabled")

	err = cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path, EnvSlug: "dev-alice"})
	require.ErrorAs(t, err, &ce)
	assert.Contains(t, ce.Msg, "westyx dev push")
}

func TestRunPush_RejectsDuplicateKeysAndUnknownService(t *testing.T) {
	env := &cmd.Env{Out: &bytes.Buffer{}}
	dupWx := sharedPushWx + "\nconfig \"APP_PORT\" {\n  service = \"api\"\n  value   = \"9090\"\n}\n"
	path := writeWxFile(t, t.TempDir(), ".wx", dupWx)
	err := cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path})
	var ce *clierror.CLIError
	require.ErrorAs(t, err, &ce)
	assert.Contains(t, ce.Msg, "duplicate")

	badSvcWx := sharedPushWx + "\nconfig \"ORPHAN\" {\n  service = \"ghost\"\n  value   = \"1\"\n}\n"
	path2 := writeWxFile(t, t.TempDir(), ".wx", badSvcWx)
	err = cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path2})
	require.ErrorAs(t, err, &ce)
	assert.Contains(t, ce.Msg, "unknown service")
}

func TestRunPush_SurfacesClearPermissionErrorOn403(t *testing.T) {
	envs := []api.ProjectEnvironment{
		{Slug: "sandbox", EnvClass: "non_prod", Level: 4, Enabled: true, IsImportSource: true},
	}
	srv, _, _ := newSharedPushServer(t, envs, nil, nil, true)

	var out bytes.Buffer
	env := &cmd.Env{Client: api.NewClient(srv.URL, srv.Client()), Out: &out}
	path := writeWxFile(t, t.TempDir(), ".wx", sharedPushWx)

	err := cmd.RunPush(context.Background(), env, cmd.PushOptions{WxPath: path})
	var ce *clierror.CLIError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, 3, ce.Code)
	assert.Contains(t, ce.Msg, "permission denied")
	assert.Contains(t, ce.Msg, "sandbox")
}
