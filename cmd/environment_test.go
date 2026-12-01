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

func TestRunEnvironmentList_DetailedTableShowsQuotaAndCustomSlugs(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{
		Tier:            "m",
		MaxEnvironments: 4,
		Environments: []api.ProjectEnvironment{
			{Slug: "qa-1", DisplayName: "QA Cluster 1", EnvClass: "qa", Sensitivity: "non_prod", Level: 2, Enabled: true},
			{Slug: "prod-eu", DisplayName: "Production EU", EnvClass: "prod", Sensitivity: "prod_grade", Level: 4, Enabled: true},
		},
		AllowedEnvironments: []string{"qa-1", "prod-eu"},
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"
	env.Environment = "prod-eu"

	require.NoError(t, RunEnvironmentList(context.Background(), env, f))
	s := out.String()
	assert.Contains(t, s, "TIER: m")
	assert.Contains(t, s, "ENVIRONMENTS: 2/4")
	assert.Contains(t, s, "SLUG")
	assert.Contains(t, s, "LEVEL")
	assert.Contains(t, s, "CLASS")
	assert.Contains(t, s, "qa-1")
	assert.Contains(t, s, "QA Cluster 1")
	lines := strings.Split(strings.TrimSpace(s), "\n")
	last := lines[len(lines)-1]
	assert.Contains(t, last, "prod-eu")
	assert.Contains(t, last, "Production EU")
	assert.Contains(t, last, "prod")
	assert.Contains(t, last, "*")
}

func TestRunEnvironmentList_UnlimitedQuotaShowsUnlimited(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{
		Tier:            "xl",
		MaxEnvironments: -1,
		Environments: []api.ProjectEnvironment{
			{Slug: "prod-eu", DisplayName: "Production EU", EnvClass: "prod", Sensitivity: "prod_grade", Level: 4, Enabled: true},
		},
		AllowedEnvironments: []string{"prod-eu"},
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"

	require.NoError(t, RunEnvironmentList(context.Background(), env, f))
	assert.Contains(t, out.String(), "ENVIRONMENTS: 1/unlimited")
}

func TestRunEnvironmentList_DetailedJSONAndPlainOmitPreface(t *testing.T) {
	envs := api.ProjectEnvironments{
		Tier:            "m",
		MaxEnvironments: 4,
		Environments: []api.ProjectEnvironment{
			{Slug: "qa-1", DisplayName: "QA 1", EnvClass: "qa", Sensitivity: "non_prod", Level: 2, Enabled: true},
			{Slug: "prod-eu", DisplayName: "Prod EU", EnvClass: "prod", Sensitivity: "prod_grade", Level: 4, Enabled: true},
		},
		AllowedEnvironments: []string{"qa-1", "prod-eu"},
	}

	t.Run("json", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"
		require.NoError(t, RunEnvironmentList(context.Background(), env, &fakeEnvironmentAPI{envs: envs}))
		s := strings.TrimSpace(out.String())
		assert.True(t, strings.HasPrefix(s, "["))
		assert.NotContains(t, s, "TIER:")
		assert.NotContains(t, s, "ENVIRONMENTS:")
		assert.Contains(t, s, `"slug":"prod-eu"`)
		assert.Contains(t, s, `"name":"prod-eu"`)
	})

	t.Run("plain", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "plain"
		require.NoError(t, RunEnvironmentList(context.Background(), env, &fakeEnvironmentAPI{envs: envs}))
		assert.Equal(t, "qa-1\nprod-eu\n", out.String())
	})
}

func TestRunEnvironmentList_ZeroEnvironments(t *testing.T) {
	envs := api.ProjectEnvironments{Tier: "s", MaxEnvironments: 4}

	t.Run("table", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "table"
		require.NoError(t, RunEnvironmentList(context.Background(), env, &fakeEnvironmentAPI{envs: envs}))
		s := out.String()
		assert.Contains(t, s, "TIER: s")
		assert.Contains(t, s, "ENVIRONMENTS: 0/4")
		assert.Contains(t, s, "No environments configured for this project.")
	})

	t.Run("json", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"
		require.NoError(t, RunEnvironmentList(context.Background(), env, &fakeEnvironmentAPI{envs: envs}))
		assert.Equal(t, "[]\n", out.String())
	})

	t.Run("plain", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "plain"
		require.NoError(t, RunEnvironmentList(context.Background(), env, &fakeEnvironmentAPI{envs: envs}))
		assert.Empty(t, out.String())
	})
}

func TestRunEnvironmentList_PersonalIncludedAndDisabledHiddenFromRowsButCountedInQuota(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{
		Tier:            "m",
		MaxEnvironments: 4,
		Environments: []api.ProjectEnvironment{
			{Slug: "qa-1", DisplayName: "QA 1", EnvClass: "qa", Sensitivity: "non_prod", Level: 2, Enabled: true},
			{Slug: "staging", DisplayName: "Staging", EnvClass: "staging", Sensitivity: "prod_grade", Level: 3, Enabled: false},
		},
		AllowedEnvironments: []string{"qa-1", "dev-alice"},
	}}

	t.Run("table", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "table"
		env.Environment = "dev-alice"
		require.NoError(t, RunEnvironmentList(context.Background(), env, f))
		s := out.String()
		assert.Contains(t, s, "ENVIRONMENTS: 2/4")
		assert.Contains(t, s, "qa-1")
		assert.Contains(t, s, "dev-alice")
		assert.Contains(t, s, "*")
		assert.NotContains(t, s, "staging")
	})

	t.Run("plain", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "plain"
		require.NoError(t, RunEnvironmentList(context.Background(), env, f))
		assert.Equal(t, "qa-1\ndev-alice\n", out.String())
	})

	t.Run("json", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"
		require.NoError(t, RunEnvironmentList(context.Background(), env, f))
		s := out.String()
		assert.Contains(t, s, `"slug":"dev-alice"`)
		assert.NotContains(t, s, `"slug":"staging"`)
	})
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
	assert.Contains(t, err.Error(), "is not an enabled environment in this project - run 'westyx environment list' to see options")
}

func TestRunEnvironmentSet_AcceptsCustomSlug(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{Tier: "m", AllowedEnvironments: []string{"qa-1", "prod-eu"}}}
	var out bytes.Buffer
	env := environmentTestEnv(t, &out)

	require.NoError(t, RunEnvironmentSet(context.Background(), env, f, "prod-eu"))
	cfg, err := env.Store.Load()
	require.NoError(t, err)
	assert.Equal(t, "prod-eu", cfg.Context.Environment)
	assert.Contains(t, out.String(), "✓ Active environment set to: prod-eu")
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
