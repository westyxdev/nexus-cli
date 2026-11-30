package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/config"
)

type fakeEnvironmentAPI struct {
	envs    api.ProjectEnvironments
	listErr error

	listCalls int
}

func (f *fakeEnvironmentAPI) ListEnvironments(_ context.Context, _ string) (api.ProjectEnvironments, error) {
	f.listCalls++
	if f.listErr != nil {
		return api.ProjectEnvironments{}, f.listErr
	}
	return f.envs, nil
}

// --- RunEnvironmentList ---

func TestRunEnvironmentList_NoProjectExits2(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""

	err := RunEnvironmentList(context.Background(), env, f)
	assertExit(t, err, 2)
}

func TestRunEnvironmentList_TableShowsTierAndActiveMarker(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{
		Tier: "m", AllowedEnvironments: []string{"develop", "test", "staging", "prod"},
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"
	env.Environment = "prod"

	require.NoError(t, RunEnvironmentList(context.Background(), env, f))
	s := out.String()
	assert.Contains(t, s, "TIER: m")
	lines := strings.Split(strings.TrimSpace(s), "\n")
	last := lines[len(lines)-1]
	assert.Contains(t, last, "prod")
	assert.Contains(t, last, "*")
}

func TestRunEnvironmentList_NoActiveMarkerWhenUnset(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{Tier: "m", AllowedEnvironments: []string{"develop", "prod"}}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"

	require.NoError(t, RunEnvironmentList(context.Background(), env, f))
	assert.NotContains(t, out.String(), "*")
}

func TestRunEnvironmentList_JSONOmitsTierPrefaceLine(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{Tier: "m", AllowedEnvironments: []string{"develop", "prod"}}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "json"

	require.NoError(t, RunEnvironmentList(context.Background(), env, f))
	assert.True(t, strings.HasPrefix(strings.TrimSpace(out.String()), "["))
	assert.NotContains(t, out.String(), "TIER:")
}

func TestRunEnvironmentList_ErrorPassesThrough(t *testing.T) {
	f := &fakeEnvironmentAPI{listErr: errors.New("project not found")}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunEnvironmentList(context.Background(), env, f)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "project not found")
}

// --- RunEnvironmentSet ---

func environmentTestEnv(t *testing.T, out *bytes.Buffer) *Env {
	t.Helper()
	store, err := config.OpenAt(t.TempDir())
	require.NoError(t, err)
	e := testEnv(out)
	e.Store = store
	e.CWD = t.TempDir()
	return e
}

func TestRunEnvironmentSet_NoProjectExits2(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := environmentTestEnv(t, &out)
	env.ProjectID = ""

	err := RunEnvironmentSet(context.Background(), env, f, "prod")
	assertExit(t, err, 2)
}

func TestRunEnvironmentSet_RejectsDisallowedName(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{Tier: "s", AllowedEnvironments: []string{"develop", "test", "prod"}}}
	var out bytes.Buffer
	env := environmentTestEnv(t, &out)

	err := RunEnvironmentSet(context.Background(), env, f, "staging")
	assertExit(t, err, 2)
	assert.Contains(t, err.Error(), "staging")
	assert.Contains(t, err.Error(), "s")
}

func TestRunEnvironmentSet_PersistsToGlobalConfig(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{Tier: "m", AllowedEnvironments: []string{"develop", "prod"}}}
	var out bytes.Buffer
	env := environmentTestEnv(t, &out)

	require.NoError(t, RunEnvironmentSet(context.Background(), env, f, "prod"))
	cfg, err := env.Store.Load()
	require.NoError(t, err)
	assert.Equal(t, "prod", cfg.Context.Environment)
	assert.Contains(t, out.String(), "✓ Active environment set to: prod")
}

func TestRunEnvironmentSet_AllClearsPersistedDefault(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{Tier: "m", AllowedEnvironments: []string{"develop", "prod"}}}
	var out bytes.Buffer
	env := environmentTestEnv(t, &out)
	require.NoError(t, env.Store.Save(&config.Config{Context: config.ContextConfig{Environment: "prod"}}))

	require.NoError(t, RunEnvironmentSet(context.Background(), env, f, "all"))
	cfg, err := env.Store.Load()
	require.NoError(t, err)
	assert.Equal(t, "", cfg.Context.Environment)
	assert.Contains(t, out.String(), "cleared")
	assert.Equal(t, 0, f.listCalls) // "all" never needs validation against the allowed list
}

func TestRunEnvironmentSet_AllCaseInsensitive(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := environmentTestEnv(t, &out)

	require.NoError(t, RunEnvironmentSet(context.Background(), env, f, "ALL"))
	cfg, err := env.Store.Load()
	require.NoError(t, err)
	assert.Equal(t, "", cfg.Context.Environment)
}

func TestRunEnvironmentSet_UpdatesWestYXConfigOnConfirm(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{Tier: "m", AllowedEnvironments: []string{"develop", "prod"}}}
	var out bytes.Buffer
	env := environmentTestEnv(t, &out)
	require.NoError(t, os.MkdirAll(filepath.Join(env.CWD, ".westyx"), 0700))
	cfgPath := filepath.Join(env.CWD, ".westyx", "config")
	require.NoError(t, os.WriteFile(cfgPath, []byte("workspace {\n  tenant = \"acme\"\n  project = \"backend\"\n}\n"), 0600))
	env.In = strings.NewReader("y\n")

	require.NoError(t, RunEnvironmentSet(context.Background(), env, f, "prod"))
	raw, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `environment = "prod"`)
}

func TestRunEnvironmentSet_QuietSuppressesConfirmation(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{Tier: "m", AllowedEnvironments: []string{"develop", "prod"}}}
	var out bytes.Buffer
	env := environmentTestEnv(t, &out)
	env.Quiet = true

	require.NoError(t, RunEnvironmentSet(context.Background(), env, f, "prod"))
	assert.Empty(t, out.String())
}
