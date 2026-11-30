package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
)

func testEnv(out *bytes.Buffer) *Env {
	return &Env{
		TenantID:  "tenant-1",
		ProjectID: "project-1",
		Out:       out,
	}
}

type fakePullAPI struct {
	services  []api.Service
	resources map[string][]api.Resource
	listEnvs  []string // the environment of every ListServices call
	getEnvs   []string // the environment of every GetService call
}

func (f *fakePullAPI) ListServices(_ context.Context, _, environment string) ([]api.Service, error) {
	f.listEnvs = append(f.listEnvs, environment)
	if environment == "" {
		return f.services, nil
	}
	var out []api.Service
	for _, svc := range f.services {
		if svc.Env == "" || svc.Env == environment {
			out = append(out, svc)
		}
	}
	return out, nil
}

func (f *fakePullAPI) ListAllResources(_ context.Context, serviceID string) ([]api.Resource, error) {
	return f.resources[serviceID], nil
}

func (f *fakePullAPI) GetService(_ context.Context, _, _, environment string) (api.Service, error) {
	f.getEnvs = append(f.getEnvs, environment)
	return api.Service{}, nil
}

func TestRunDevPull_WritesWxFile(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")

	fakeAPI := &fakePullAPI{
		services: []api.Service{
			{ID: "s-1", Name: "payments", Kind: "backend", IsUmbrella: false, Endpoint: "https://a.westyx.dev"},
		},
		resources: map[string][]api.Resource{
			"s-1": {
				{Kind: "secret", Key: "stripe_key", Value: "sk_live_abc", ServiceID: "s-1"},
				{Kind: "config", Key: "log_level", Value: "info", ServiceID: "s-1"},
			},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.TenantID = "acme"
	env.ProjectID = "backend"

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, false, "")
	require.NoError(t, err)

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	content := string(data)

	assert.Contains(t, content, `tenant`)
	assert.Contains(t, content, `project`)
	assert.Contains(t, content, `service "payments"`)
	assert.Contains(t, content, `secret "stripe_key"`)
	assert.Contains(t, content, `config "log_level"`)
	assert.Contains(t, content, `on_conflict = "keep"`)
}

func TestRunDevPull_SummaryOutput(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")

	fakeAPI := &fakePullAPI{
		services: []api.Service{
			{ID: "s-1", Name: "payments", Kind: "backend"},
			{ID: "s-2", Name: "shared", Kind: "umbrella", IsUmbrella: true},
		},
		resources: map[string][]api.Resource{
			"s-1": {
				{Kind: "secret", Key: "key1", Value: "v1", ServiceID: "s-1"},
			},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, false, "")
	require.NoError(t, err)
	assert.Contains(t, out.String(), "✓ Pulled")
	assert.Contains(t, out.String(), "services")
	assert.Contains(t, out.String(), "resources")
}

func TestRunDevPull_OutputToDirectory_ExitsUsage(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunDevPull(context.Background(), env, &fakePullAPI{}, dir, false, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "directory")
}

func TestRunDevPull_WritesWithoutPromptWhenFileAbsent(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "fresh.wx")

	fakeAPI := &fakePullAPI{
		services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil // no TTY

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, false, "")
	require.NoError(t, err)

	_, statErr := os.Stat(outPath)
	assert.NoError(t, statErr)
}

func assertErrUsageCmd(t *testing.T, err error) {
	t.Helper()
	type coder interface{ ExitCode() int }
	if c, ok := err.(coder); ok {
		if c.ExitCode() != 2 {
			t.Errorf("expected exit code 2, got %d: %v", c.ExitCode(), err)
		}
		return
	}
	if err == nil {
		t.Fatal("expected usage error, got nil")
	}
}

func TestRunDevPull_SummaryCountsSecretsWithoutAValue(t *testing.T) {
	fakeAPI := &fakePullAPI{
		services: []api.Service{{ID: "s-1", Name: "payments", Kind: "backend"}, {ID: "s-2", Name: "worker", Kind: "backend"}},
		resources: map[string][]api.Resource{
			"s-1": {
				{Kind: "secret", Key: "stripe_key", Value: "v", ServiceID: "s-1"},
				{Kind: "secret", Key: "db_password", NotSet: true, ServiceID: "s-1"},
			},
			"s-2": {{Kind: "secret", Key: "token", Value: "v", ServiceID: "s-2"}},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunDevPull(context.Background(), env, fakeAPI, filepath.Join(t.TempDir(), ".wx"), false, ""))
	assert.Contains(t, out.String(), "0 configs  2 secrets (1 not set)  0 flags")
	assert.Contains(t, out.String(), "0 configs  1 secrets  0 flags")
}

func sameNameAcrossEnvironments() *fakePullAPI {
	return &fakePullAPI{
		services: []api.Service{
			{ID: "s-dev", Name: "website", Kind: "backend", Env: "develop"},
			{ID: "s-prod", Name: "website", Kind: "backend", Env: "prod"},
		},
		resources: map[string][]api.Resource{
			"s-dev":  {{Kind: "config", Key: "log_level", Value: "debug", ServiceID: "s-dev"}},
			"s-prod": {{Kind: "config", Key: "log_level", Value: "error", ServiceID: "s-prod"}},
		},
	}
}

func TestRunDevPull_ScopesToTheActiveEnvironment(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), ".wx")
	fakeAPI := sameNameAcrossEnvironments()
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = "backend"
	env.Environment = "develop"

	require.NoError(t, RunDevPull(context.Background(), env, fakeAPI, outPath, false, ""))

	assert.Equal(t, []string{"develop"}, fakeAPI.listEnvs)
	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	content := string(data)
	assert.Equal(t, 1, strings.Count(content, `service "website"`))
	assert.Contains(t, content, "debug")
	assert.NotContains(t, content, "error", "another environment's value must not reach the file")
	assert.Contains(t, out.String(), "from develop")
}

func TestRunDevPull_RefusesToMergeSameNamedServices(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), ".wx")
	fakeAPI := sameNameAcrossEnvironments()
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = "backend"

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, false, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Service "website" exists in more than one environment (develop, prod)`)
	assert.Contains(t, err.Error(), "--env")
	_, statErr := os.Stat(outPath)
	assert.True(t, os.IsNotExist(statErr), "a refused pull writes no file")
}

func TestRunDevPull_ServiceIsResolvedInTheActiveEnvironment(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), ".wx")
	fakeAPI := sameNameAcrossEnvironments()
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = "backend"
	env.Environment = "develop"

	require.NoError(t, RunDevPull(context.Background(), env, fakeAPI, outPath, true, "website"))
	assert.Equal(t, []string{"develop"}, fakeAPI.getEnvs)
}
