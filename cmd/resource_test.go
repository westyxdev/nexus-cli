package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

type writeCall struct {
	svcID, key, value string
	enabled           bool
	isJSON            bool
	secretType        string
	metadata          map[string]any
}

type deleteCall struct {
	svcID, key string
	version    *int
}

type fakeResourceAPI struct {
	services  []api.Service
	resources map[string][]api.Resource

	// write recording + behaviour knobs (set verb)
	secretCalls     []writeCall
	configCreates   []writeCall
	configUpdates   []writeCall
	flagCalls       []writeCall
	existingConfigs map[string]bool // keys that exist on the server; UpdateConfig succeeds for them
	flagExists      bool            // when true, UpsertFlag reports updated (created=false)

	// delete recording + error knobs
	secretDeletes []deleteCall
	configDeletes []deleteCall
	flagDeletes   []deleteCall
	deleteErr     error
}

// byEnvironment mirrors the real server's ?env= filter: environment == ""
// returns every service, otherwise only those in that environment.
func (f *fakeResourceAPI) byEnvironment(environment string) []api.Service {
	if environment == "" {
		return f.services
	}
	var out []api.Service
	for _, s := range f.services {
		if s.Env == environment {
			out = append(out, s)
		}
	}
	return out
}

func (f *fakeResourceAPI) ListServices(_ context.Context, _, environment string) ([]api.Service, error) {
	return f.byEnvironment(environment), nil
}

func (f *fakeResourceAPI) ListResources(_ context.Context, serviceID, _ string) ([]api.Resource, error) {
	return f.resources[serviceID], nil
}

func (f *fakeResourceAPI) GetService(_ context.Context, idOrName, _, environment string) (api.Service, error) {
	return api.ResolveArg(idOrName, f.byEnvironment(environment))
}

func (f *fakeResourceAPI) CreateSecret(_ context.Context, svcID, key, value string) error {
	f.secretCalls = append(f.secretCalls, writeCall{svcID: svcID, key: key, value: value})
	return nil
}

func (f *fakeResourceAPI) CreateSecretWithType(_ context.Context, svcID, key, value, secretType string) error {
	f.secretCalls = append(f.secretCalls, writeCall{svcID: svcID, key: key, value: value, secretType: secretType})
	return nil
}

func (f *fakeResourceAPI) CreateSecretWithOptions(_ context.Context, svcID, key, value, secretType string, metadata map[string]any) error {
	f.secretCalls = append(f.secretCalls, writeCall{svcID: svcID, key: key, value: value, secretType: secretType, metadata: metadata})
	return nil
}

func (f *fakeResourceAPI) CreateConfig(_ context.Context, svcID, key, value string) error {
	f.configCreates = append(f.configCreates, writeCall{svcID: svcID, key: key, value: value})
	return nil
}

func (f *fakeResourceAPI) CreateConfigJSON(_ context.Context, svcID, key string, value json.RawMessage) error {
	f.configCreates = append(f.configCreates, writeCall{svcID: svcID, key: key, value: string(value), isJSON: true})
	return nil
}

func (f *fakeResourceAPI) UpdateConfig(_ context.Context, svcID, key, value string) error {
	if !f.existingConfigs[key] {
		return &api.ErrNotFound{Key: key}
	}
	f.configUpdates = append(f.configUpdates, writeCall{svcID: svcID, key: key, value: value})
	return nil
}

func (f *fakeResourceAPI) UpdateConfigJSON(_ context.Context, svcID, key string, value json.RawMessage) error {
	if !f.existingConfigs[key] {
		return &api.ErrNotFound{Key: key}
	}
	f.configUpdates = append(f.configUpdates, writeCall{svcID: svcID, key: key, value: string(value), isJSON: true})
	return nil
}

func (f *fakeResourceAPI) UpsertFlag(_ context.Context, svcID, key string, enabled bool) (bool, error) {
	f.flagCalls = append(f.flagCalls, writeCall{svcID: svcID, key: key, enabled: enabled})
	return !f.flagExists, nil
}

func (f *fakeResourceAPI) DeleteSecret(_ context.Context, svcID, key string, version *int) error {
	f.secretDeletes = append(f.secretDeletes, deleteCall{svcID: svcID, key: key, version: version})
	return f.deleteErr
}

func (f *fakeResourceAPI) DeleteConfig(_ context.Context, svcID, key string) error {
	f.configDeletes = append(f.configDeletes, deleteCall{svcID: svcID, key: key})
	return f.deleteErr
}

func (f *fakeResourceAPI) DeleteFlag(_ context.Context, svcID, key string) error {
	f.flagDeletes = append(f.flagDeletes, deleteCall{svcID: svcID, key: key})
	return f.deleteErr
}

func assertExit(t *testing.T, err error, code int) {
	t.Helper()
	var cliErr *clierror.CLIError
	if errors.As(err, &cliErr) {
		if cliErr.Code != code {
			t.Fatalf("exit code = %d, want %d (err: %v)", cliErr.Code, code, err)
		}
		return
	}
	// Plain errors map to exit 1 in main.go.
	if code != 1 {
		t.Fatalf("expected CLIError with code %d, got plain error %v", code, err)
	}
	if err == nil {
		t.Fatalf("expected error with code %d, got nil", code)
	}
}

func TestRunResourceSet_SecretCreatesNewVersion(t *testing.T) {
	f := &fakeResourceAPI{services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}}}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunResourceSet(context.Background(), env, f, secretKind, ResourceSetArgs{Key: "db_pass", Value: "hunter2", Service: "api"})
	require.NoError(t, err)
	require.Len(t, f.secretCalls, 1)
	assert.Equal(t, "hunter2", f.secretCalls[0].value)
	assert.Contains(t, out.String(), "new version")
	assert.NotContains(t, out.String(), "hunter2") // value never echoed
}

func TestRunResourceSet_ConfigCreatesWhenAbsent(t *testing.T) {
	f := &fakeResourceAPI{services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}}}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunResourceSet(context.Background(), env, f, configKind, ResourceSetArgs{Key: "log_level", Value: "info", Service: "api"}))
	assert.Len(t, f.configCreates, 1)
	assert.Len(t, f.configUpdates, 0)
	assert.Contains(t, out.String(), "created")
}

func TestRunResourceSet_ConfigUpdatesWhenExists(t *testing.T) {
	f := &fakeResourceAPI{
		services:        []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
		existingConfigs: map[string]bool{"log_level": true},
	}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunResourceSet(context.Background(), env, f, configKind, ResourceSetArgs{Key: "log_level", Value: "debug", Service: "api"}))
	assert.Len(t, f.configCreates, 0)
	require.Len(t, f.configUpdates, 1)
	assert.Equal(t, "debug", f.configUpdates[0].value)
	assert.Contains(t, out.String(), "updated")
}

func TestRunResourceSet_ConfigJSONCreatesAndUpdatesLosslessly(t *testing.T) {
	rawObj := `{"nested":{"enabled":true},"bigIntValue":9007199254740993}`
	f := &fakeResourceAPI{
		services:        []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
		existingConfigs: map[string]bool{"ui.refresh_interval_ms": true},
	}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunResourceSet(context.Background(), env, f, configKind, ResourceSetArgs{
		Key: "ui.typed_sample", Value: rawObj, Service: "api", JSON: true,
	}))
	require.Len(t, f.configCreates, 1)
	assert.True(t, f.configCreates[0].isJSON)
	assert.Equal(t, rawObj, f.configCreates[0].value)

	require.NoError(t, RunResourceSet(context.Background(), env, f, configKind, ResourceSetArgs{
		Key: "ui.refresh_interval_ms", Value: "10000", Service: "api", JSON: true,
	}))
	require.Len(t, f.configUpdates, 1)
	assert.True(t, f.configUpdates[0].isJSON)
	assert.Equal(t, "10000", f.configUpdates[0].value)
}

func TestRunResourceSet_ConfigJSONRejectsInvalidJSON(t *testing.T) {
	for _, bad := range []string{"", "   ", "{bad", "123 trailing"} {
		t.Run(bad, func(t *testing.T) {
			f := &fakeResourceAPI{services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}}}
			var out bytes.Buffer
			env := testEnv(&out)
			err := RunResourceSet(context.Background(), env, f, configKind, ResourceSetArgs{
				Key: "bad", Value: bad, Service: "api", JSON: true,
			})
			assertExit(t, err, 2)
			assert.Empty(t, f.configCreates)
			assert.Empty(t, f.configUpdates)
		})
	}
}

func TestRunResourceSet_FlagParsesAndReports(t *testing.T) {
	cases := []struct {
		value       string
		wantEnabled bool
	}{
		{"true", true}, {"false", false}, {"1", true}, {"0", false}, {"TRUE", true},
	}
	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			f := &fakeResourceAPI{services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}}}
			var out bytes.Buffer
			env := testEnv(&out)
			require.NoError(t, RunResourceSet(context.Background(), env, f, flagKind, ResourceSetArgs{Key: "beta", Value: tc.value, Service: "api"}))
			require.Len(t, f.flagCalls, 1)
			assert.Equal(t, tc.wantEnabled, f.flagCalls[0].enabled)
			assert.Contains(t, out.String(), "created")
		})
	}
}

func TestRunResourceSet_FlagUpdatedWhenExisting(t *testing.T) {
	f := &fakeResourceAPI{
		services:   []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
		flagExists: true,
	}
	var out bytes.Buffer
	env := testEnv(&out)
	require.NoError(t, RunResourceSet(context.Background(), env, f, flagKind, ResourceSetArgs{Key: "beta", Value: "true", Service: "api"}))
	assert.Contains(t, out.String(), "updated")
}

func TestRunResourceSet_FlagRejectsBadValue(t *testing.T) {
	f := &fakeResourceAPI{services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}}}
	var out bytes.Buffer
	env := testEnv(&out)
	err := RunResourceSet(context.Background(), env, f, flagKind, ResourceSetArgs{Key: "beta", Value: "maybe", Service: "api"})
	assertExit(t, err, 2)
	assert.Len(t, f.flagCalls, 0)
}

func TestRunResourceSet_ServiceRequired(t *testing.T) {
	f := &fakeResourceAPI{services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}}}
	var out bytes.Buffer
	env := testEnv(&out)
	err := RunResourceSet(context.Background(), env, f, secretKind, ResourceSetArgs{Key: "db_pass", Value: "x", Service: ""})
	assertExit(t, err, 2)
	assert.Len(t, f.secretCalls, 0)
}

func TestRunResourceSet_NoProjectExits2(t *testing.T) {
	f := &fakeResourceAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""
	err := RunResourceSet(context.Background(), env, f, secretKind, ResourceSetArgs{Key: "k", Value: "v", Service: "api"})
	assertExit(t, err, 2)
}

func TestRunResourceSet_QuietSuppressesLine(t *testing.T) {
	f := &fakeResourceAPI{services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Quiet = true
	require.NoError(t, RunResourceSet(context.Background(), env, f, configKind, ResourceSetArgs{Key: "log_level", Value: "info", Service: "api"}))
	assert.Empty(t, out.String())
	assert.Len(t, f.configCreates, 1) // write still happened
}

func TestRunResourceList_PlainAggregatesAcrossServices(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{
			{ID: "s-1", Name: "api", Kind: "backend"},
			{ID: "s-2", Name: "worker", Kind: "backend"},
		},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "config", Key: "log_level", Value: "info", ServiceID: "s-1"}},
			"s-2": {{Kind: "config", Key: "timeout", Value: "30", ServiceID: "s-2"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	err := RunResourceList(context.Background(), env, f, configKind, "", "")
	require.NoError(t, err)
	assert.Contains(t, out.String(), "log_level=info")
	assert.Contains(t, out.String(), "timeout=30")
}

func TestRunResourceList_FiltersByKind(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
		resources: map[string][]api.Resource{
			"s-1": {
				{Kind: "config", Key: "log_level", Value: "info", ServiceID: "s-1"},
				{Kind: "secret", Key: "db_pass", Value: "hunter2", ServiceID: "s-1"},
				{Kind: "flag", Key: "beta", Value: "true", ServiceID: "s-1"},
			},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	require.NoError(t, RunResourceList(context.Background(), env, f, configKind, "", ""))
	assert.Contains(t, out.String(), "log_level=info")
	assert.NotContains(t, out.String(), "db_pass")
	assert.NotContains(t, out.String(), "beta")
}

func TestRunResourceList_SecretMaskedInTableWithServiceColumn(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "secret", Key: "db_pass", Value: "hunter2", ServiceID: "s-1"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"

	require.NoError(t, RunResourceList(context.Background(), env, f, secretKind, "", ""))
	s := out.String()
	assert.Contains(t, s, "SERVICE")
	assert.Contains(t, s, "api")
	assert.Contains(t, s, "***")
	assert.NotContains(t, s, "hunter2")
}

func TestRunResourceList_TableShowsEnvironmentColumnPerService(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{
			{ID: "svc-dev", Name: "public-site", Env: "develop"},
			{ID: "svc-prod", Name: "public-site", Env: "prod"},
		},
		resources: map[string][]api.Resource{
			"svc-dev":  {{Kind: "flag", Key: "maintenance", Value: "false", ServiceID: "svc-dev"}},
			"svc-prod": {{Kind: "flag", Key: "maintenance", Value: "true", ServiceID: "svc-prod"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"

	require.NoError(t, RunResourceList(context.Background(), env, f, flagKind, "", ""))
	s := out.String()
	assert.Contains(t, s, "ENVIRONMENT")
	assert.Contains(t, s, "develop")
	assert.Contains(t, s, "prod")
}

func TestRunResourceList_JSONArrayFullValues(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend", Env: "test"}},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "secret", Key: "db_pass", Value: "hunter2", ServiceID: "s-1"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "json"

	require.NoError(t, RunResourceList(context.Background(), env, f, secretKind, "", ""))
	s := out.String()
	assert.True(t, strings.HasPrefix(strings.TrimSpace(s), "["), "json should be an array: %s", s)
	assert.Contains(t, s, "hunter2")
	assert.Contains(t, s, `"environment":"test"`)
	assert.NotContains(t, s, "ServiceName")
}

func TestRunResourceList_EmptyJSONIsArray(t *testing.T) {
	f := &fakeResourceAPI{
		services:  []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
		resources: map[string][]api.Resource{"s-1": {}},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "json"

	require.NoError(t, RunResourceList(context.Background(), env, f, configKind, "", ""))
	assert.Equal(t, "[]", strings.TrimSpace(out.String()))
}

func TestRunResourceList_ServiceScoped(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{
			{ID: "s-1", Name: "api", Kind: "backend"},
			{ID: "s-2", Name: "worker", Kind: "backend"},
		},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "config", Key: "a", Value: "1", ServiceID: "s-1"}},
			"s-2": {{Kind: "config", Key: "b", Value: "2", ServiceID: "s-2"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	require.NoError(t, RunResourceList(context.Background(), env, f, configKind, "worker", ""))
	assert.Contains(t, out.String(), "b=2")
	assert.NotContains(t, out.String(), "a=1")
}

// TestRunResourceList_SameNameAcrossEnvironments_EnvDisambiguates covers the
// scenario that surfaced this plan: a project with a same-named service in
// more than one environment (e.g. "public-site" in both "develop" and
// "prod") is unresolvable by name alone. --env must narrow the candidate
// list before name-matching, not filter the resource read.
func TestRunResourceList_SameNameAcrossEnvironments_EnvDisambiguates(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{
			{ID: "svc-dev", Name: "public-site", Env: "develop"},
			{ID: "svc-prod", Name: "public-site", Env: "prod"},
		},
		resources: map[string][]api.Resource{
			"svc-dev":  {{Kind: "flag", Key: "maintenance", Value: "false", ServiceID: "svc-dev"}},
			"svc-prod": {{Kind: "flag", Key: "maintenance", Value: "true", ServiceID: "svc-prod"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	require.NoError(t, RunResourceList(context.Background(), env, f, flagKind, "public-site", "prod"))
	assert.Equal(t, "maintenance=true\n", out.String())
}

func TestRunResourceGet_SameNameAcrossEnvironments_EnvDisambiguates(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{
			{ID: "svc-dev", Name: "public-site", Env: "develop"},
			{ID: "svc-prod", Name: "public-site", Env: "prod"},
		},
		resources: map[string][]api.Resource{
			"svc-dev":  {{Kind: "flag", Key: "maintenance", Value: "false", ServiceID: "svc-dev"}},
			"svc-prod": {{Kind: "flag", Key: "maintenance", Value: "true", ServiceID: "svc-prod"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	require.NoError(t, RunResourceGet(context.Background(), env, f, flagKind, "maintenance", "public-site", "develop"))
	assert.Equal(t, "false\n", out.String())
}

func TestRunResourceGet_PlainReturnsBareValue(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "config", Key: "log_level", Value: "info", ServiceID: "s-1"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	err := RunResourceGet(context.Background(), env, f, configKind, "log_level", "", "")
	require.NoError(t, err)
	assert.Equal(t, "info\n", out.String())
}

func TestRunResourceGet_SecretMaskedInTableFullInPlain(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "secret", Key: "db_pass", Value: "hunter2", ServiceID: "s-1"}},
		},
	}

	var table bytes.Buffer
	envT := testEnv(&table)
	envT.Format = "table"
	require.NoError(t, RunResourceGet(context.Background(), envT, f, secretKind, "db_pass", "", ""))
	assert.Contains(t, table.String(), "***")
	assert.NotContains(t, table.String(), "hunter2")

	var plain bytes.Buffer
	envP := testEnv(&plain)
	envP.Format = "plain"
	require.NoError(t, RunResourceGet(context.Background(), envP, f, secretKind, "db_pass", "", ""))
	assert.Equal(t, "hunter2\n", plain.String())
}

func TestRunResourceGet_NotFoundExits1(t *testing.T) {
	f := &fakeResourceAPI{
		services:  []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
		resources: map[string][]api.Resource{"s-1": {}},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	err := RunResourceGet(context.Background(), env, f, configKind, "missing", "", "")
	assertExit(t, err, 1)
}

func TestRunResourceGet_AmbiguousAcrossServicesExits2(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{
			{ID: "s-1", Name: "api", Kind: "backend"},
			{ID: "s-2", Name: "worker", Kind: "backend"},
		},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "config", Key: "log_level", Value: "info", ServiceID: "s-1"}},
			"s-2": {{Kind: "config", Key: "log_level", Value: "debug", ServiceID: "s-2"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	err := RunResourceGet(context.Background(), env, f, configKind, "log_level", "", "")
	assertExit(t, err, 2)
	assert.Contains(t, err.Error(), "api")
	assert.Contains(t, err.Error(), "worker")
}

func TestRunResourceGet_ServiceScopedDisambiguates(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{
			{ID: "s-1", Name: "api", Kind: "backend"},
			{ID: "s-2", Name: "worker", Kind: "backend"},
		},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "config", Key: "log_level", Value: "info", ServiceID: "s-1"}},
			"s-2": {{Kind: "config", Key: "log_level", Value: "debug", ServiceID: "s-2"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	err := RunResourceGet(context.Background(), env, f, configKind, "log_level", "worker", "")
	require.NoError(t, err)
	assert.Equal(t, "debug\n", out.String())
}

func TestRunResourceGet_NoProjectExits2(t *testing.T) {
	f := &fakeResourceAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""
	env.Format = "plain"

	err := RunResourceGet(context.Background(), env, f, configKind, "log_level", "", "")
	assertExit(t, err, 2)
}

func TestRunResourceGet_JSONIncludesEnvironment(t *testing.T) {
	f := &fakeResourceAPI{
		services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend", Env: "test"}},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "config", Key: "log_level", Value: "info", ServiceID: "s-1"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "json"

	require.NoError(t, RunResourceGet(context.Background(), env, f, configKind, "log_level", "", ""))
	assert.Contains(t, out.String(), `"environment":"test"`)
	assert.Contains(t, out.String(), `"value":"info"`)
}

func notSetSecretAPI() *fakeResourceAPI {
	return &fakeResourceAPI{
		services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend", Env: "develop"}},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "secret", Key: "DB_PASSWORD", NotSet: true, ServiceID: "s-1"}},
		},
	}
}

func TestRunResourceList_NotSetSecret(t *testing.T) {
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"

	require.NoError(t, RunResourceList(context.Background(), env, notSetSecretAPI(), secretKind, "", ""))
	assert.Contains(t, out.String(), "(not set)")
	assert.NotContains(t, out.String(), "***")
}

func TestRunResourceGet_NotSetSecret(t *testing.T) {
	t.Run("plain is an error and prints nothing", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "plain"

		err := RunResourceGet(context.Background(), env, notSetSecretAPI(), secretKind, "DB_PASSWORD", "", "")
		require.EqualError(t, err, `secret "DB_PASSWORD" has no value yet - set one with 'westyx secret set DB_PASSWORD <value>'`)
		assert.Empty(t, out.String())
	})
	t.Run("table shows the state", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "table"

		require.NoError(t, RunResourceGet(context.Background(), env, notSetSecretAPI(), secretKind, "DB_PASSWORD", "", ""))
		assert.Contains(t, out.String(), "(not set)")
	})
}

func TestRunResourceSet_SecretTypeFlag(t *testing.T) {
	t.Run("explicit file type calls CreateSecretWithType", func(t *testing.T) {
		f := &fakeResourceAPI{services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}}}
		var out bytes.Buffer
		env := testEnv(&out)
		err := RunResourceSet(context.Background(), env, f, secretKind, ResourceSetArgs{
			Key: "TLS_CERT", Value: "pem-data", Service: "api", SecretType: "file",
		})
		require.NoError(t, err)
		require.Len(t, f.secretCalls, 1)
		assert.Equal(t, "file", f.secretCalls[0].secretType)
	})

	t.Run("invalid secret type returns usage error", func(t *testing.T) {
		f := &fakeResourceAPI{services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}}}
		var out bytes.Buffer
		env := testEnv(&out)
		err := RunResourceSet(context.Background(), env, f, secretKind, ResourceSetArgs{
			Key: "TLS_CERT", Value: "pem-data", Service: "api", SecretType: "binary",
		})
		assertExit(t, err, 2)
		assert.Empty(t, f.secretCalls)
	})
}

func TestListCommands_RejectPositionalArgs(t *testing.T) {
	cases := []struct {
		name     string
		cmdArgs  []string
		wantHint string
	}{
		{name: "config list", cmdArgs: []string{"config", "list", "arcade-web"}, wantHint: "--service <name>"},
		{name: "flag list", cmdArgs: []string{"flag", "list", "arcade-web"}, wantHint: "--service <name>"},
		{name: "secret list", cmdArgs: []string{"secret", "list", "arcade-web"}, wantHint: "--service <name>"},
		{name: "service list", cmdArgs: []string{"service", "list", "develop"}, wantHint: "--env <name>"},
		{name: "snapshot list", cmdArgs: []string{"snapshot", "list", "develop"}, wantHint: "--env <name>"},
		{name: "environment list", cmdArgs: []string{"environment", "list", "extra"}, wantHint: "no positional arguments"},
		{name: "project list", cmdArgs: []string{"project", "list", "extra"}, wantHint: "no positional arguments"},
		{name: "tenant list", cmdArgs: []string{"tenant", "list", "extra"}, wantHint: "no positional arguments"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var outBuf, errBuf bytes.Buffer
			rootCmd.SetOut(&outBuf)
			rootCmd.SetErr(&errBuf)
			rootCmd.SetArgs(tc.cmdArgs)
			t.Cleanup(func() {
				rootCmd.SetArgs(nil)
				rootCmd.SetOut(nil)
				rootCmd.SetErr(nil)
			})

			err := rootCmd.Execute()
			require.Error(t, err)
			assertExit(t, err, 2)
			assert.True(t, clierror.ShouldShowUsage(err), "positional arg error must show usage")
			assert.Contains(t, err.Error(), tc.cmdArgs[2])
			assert.Contains(t, err.Error(), tc.wantHint)
		})
	}
}
