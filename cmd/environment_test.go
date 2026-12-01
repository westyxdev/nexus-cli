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
	envs       api.ProjectEnvironments
	listErr    error
	created    api.ProjectEnvironment
	createErr  error
	updated    api.ProjectEnvironment
	updateErr  error
	deleteErr  error
	restoreErr error
	purgeErr   error

	listCalls   int
	lastCreate  api.CreateEnvironmentRequest
	lastUpdate  api.UpdateEnvironmentRequest
	lastSlug    string
	lastConfirm string
}

func (f *fakeEnvironmentAPI) ListEnvironments(_ context.Context, _ string) (api.ProjectEnvironments, error) {
	f.listCalls++
	if f.listErr != nil {
		return api.ProjectEnvironments{}, f.listErr
	}
	return f.envs, nil
}

func (f *fakeEnvironmentAPI) CreateEnvironment(_ context.Context, _ string, req api.CreateEnvironmentRequest) (api.ProjectEnvironment, error) {
	f.lastCreate = req
	if f.createErr != nil {
		return api.ProjectEnvironment{}, f.createErr
	}
	if f.created.Slug != "" {
		return f.created, nil
	}
	return api.ProjectEnvironment{
		Slug:        req.Slug,
		DisplayName: req.DisplayName,
		EnvClass:    req.EnvClass,
		Level:       req.Level,
		Enabled:     true,
	}, nil
}

func (f *fakeEnvironmentAPI) UpdateEnvironment(_ context.Context, _, slug string, req api.UpdateEnvironmentRequest) (api.ProjectEnvironment, error) {
	f.lastSlug = slug
	f.lastUpdate = req
	if f.updateErr != nil {
		return api.ProjectEnvironment{}, f.updateErr
	}
	if f.updated.Slug != "" {
		return f.updated, nil
	}
	return api.ProjectEnvironment{Slug: slug, DisplayName: slug, EnvClass: "prod_grade", Level: 1, Enabled: true}, nil
}

func (f *fakeEnvironmentAPI) DeleteEnvironment(_ context.Context, _, slug string) error {
	f.lastSlug = slug
	return f.deleteErr
}

func (f *fakeEnvironmentAPI) RestoreEnvironment(_ context.Context, _, slug string) error {
	f.lastSlug = slug
	return f.restoreErr
}

func (f *fakeEnvironmentAPI) PurgeEnvironment(_ context.Context, _, slug, confirm string) error {
	f.lastSlug = slug
	f.lastConfirm = confirm
	return f.purgeErr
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
		MaxEnvironments: 6,
		Environments: []api.ProjectEnvironment{
			{Slug: "qa-1", DisplayName: "QA Cluster 1", EnvClass: "non_prod", Sensitivity: "non_prod", Level: 4, Enabled: true},
			{Slug: "prod-eu", DisplayName: "Production EU", EnvClass: "prod_grade", Sensitivity: "prod_grade", Level: 1, Enabled: true},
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
	assert.Contains(t, s, "ENVIRONMENTS: 2/6")
	assert.Contains(t, s, "SLUG")
	assert.Contains(t, s, "LEVEL")
	assert.Contains(t, s, "CLASS")
	assert.Contains(t, s, "qa-1")
	assert.Contains(t, s, "QA Cluster 1")
	assert.Contains(t, s, "non_prod")
	lines := strings.Split(strings.TrimSpace(s), "\n")
	last := lines[len(lines)-1]
	assert.Contains(t, last, "prod-eu")
	assert.Contains(t, last, "Production EU")
	assert.Contains(t, last, "prod_grade")
	assert.Contains(t, last, "*")
}

func TestRunEnvironmentList_UnlimitedQuotaShowsUnlimited(t *testing.T) {
	f := &fakeEnvironmentAPI{envs: api.ProjectEnvironments{
		Tier:            "xl",
		MaxEnvironments: -1,
		Environments: []api.ProjectEnvironment{
			{Slug: "prod-eu", DisplayName: "Production EU", EnvClass: "prod_grade", Sensitivity: "prod_grade", Level: 1, Enabled: true},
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
		MaxEnvironments: 6,
		Environments: []api.ProjectEnvironment{
			{Slug: "qa-1", DisplayName: "QA 1", EnvClass: "non_prod", Sensitivity: "non_prod", Level: 4, Enabled: true},
			{Slug: "prod-eu", DisplayName: "Prod EU", EnvClass: "prod_grade", Sensitivity: "prod_grade", Level: 1, Enabled: true},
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
		MaxEnvironments: 6,
		Environments: []api.ProjectEnvironment{
			{Slug: "qa-1", DisplayName: "QA 1", EnvClass: "non_prod", Sensitivity: "non_prod", Level: 4, Enabled: true},
			{Slug: "staging", DisplayName: "Staging", EnvClass: "prod_grade", Sensitivity: "prod_grade", Level: 2, Enabled: false},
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
		assert.Contains(t, s, "ENVIRONMENTS: 2/6")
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

// --- RunEnvironmentCreate ---

func TestRunEnvironmentCreate_ValidatesClassAndBoundedLevel(t *testing.T) {
	cases := []struct {
		name  string
		class string
		level int
		want  string
	}{
		{"legacy dev class rejected", "dev", 4, `invalid --class "dev"`},
		{"legacy qa class rejected", "qa", 4, `invalid --class "qa"`},
		{"legacy staging class rejected", "staging", 2, `invalid --class "staging"`},
		{"legacy prod class rejected", "prod", 1, `invalid --class "prod"`},
		{"level 0 rejected", "prod_grade", 0, "must be between 1 and 5"},
		{"level 6 rejected", "non_prod", 6, "must be between 1 and 5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeEnvironmentAPI{}
			var out bytes.Buffer
			env := testEnv(&out)
			err := RunEnvironmentCreate(context.Background(), env, f, api.CreateEnvironmentRequest{
				Slug:     "staging-eu",
				EnvClass: tc.class,
				Level:    tc.level,
			})
			assertExit(t, err, 2)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestRunEnvironmentCreate_DefaultsDisplayNameAndPrintsSummary(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunEnvironmentCreate(context.Background(), env, f, api.CreateEnvironmentRequest{
		Slug:     "prod-eu",
		EnvClass: "prod_grade",
		Level:    1,
	})
	require.NoError(t, err)
	assert.Equal(t, "prod-eu", f.lastCreate.DisplayName)
	assert.Equal(t, "prod_grade", f.lastCreate.EnvClass)
	assert.Equal(t, 1, f.lastCreate.Level)
	assert.Contains(t, out.String(), "✓ Environment created: prod-eu (prod-eu)")
	assert.Contains(t, out.String(), "Class:  prod_grade")
	assert.Contains(t, out.String(), "Level:  1")
}

func TestRunEnvironmentCreate_JSONOutput(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "json"

	err := RunEnvironmentCreate(context.Background(), env, f, api.CreateEnvironmentRequest{
		Slug:        "qa-1",
		DisplayName: "QA 1",
		EnvClass:    "non_prod",
		Level:       5,
	})
	require.NoError(t, err)
	assert.Contains(t, out.String(), `"slug":"qa-1"`)
	assert.Contains(t, out.String(), `"env_class":"non_prod"`)
	assert.Contains(t, out.String(), `"level":5`)
}

// --- RunEnvironmentUpdate ---

func TestRunEnvironmentUpdate_RequiresAtLeastOneField(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunEnvironmentUpdate(context.Background(), env, f, "qa-1", api.UpdateEnvironmentRequest{})
	assertExit(t, err, 2)
	assert.Contains(t, err.Error(), "specify at least one field")
}

func TestRunEnvironmentUpdate_ValidatesClassAndLevel(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	badClass := "staging"
	err := RunEnvironmentUpdate(context.Background(), env, f, "qa-1", api.UpdateEnvironmentRequest{EnvClass: &badClass})
	assertExit(t, err, 2)
	assert.Contains(t, err.Error(), "non_prod")

	badLevel := 6
	err = RunEnvironmentUpdate(context.Background(), env, f, "qa-1", api.UpdateEnvironmentRequest{Level: &badLevel})
	assertExit(t, err, 2)
	assert.Contains(t, err.Error(), "between 1 and 5")
}

func TestRunEnvironmentUpdate_SendsPatchAndConfirm(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	class := "prod_grade"
	level := 2
	err := RunEnvironmentUpdate(context.Background(), env, f, "qa-1", api.UpdateEnvironmentRequest{
		EnvClass: &class,
		Level:    &level,
		Confirm:  "qa-1",
	})
	require.NoError(t, err)
	assert.Equal(t, "qa-1", f.lastSlug)
	assert.Equal(t, "qa-1", f.lastUpdate.Confirm)
	assert.Contains(t, out.String(), "✓ Environment updated: qa-1")
}

// --- RunEnvironmentDelete / Restore / Purge ---

func TestRunEnvironmentDelete_RequiresYesWithoutTTY(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil

	err := RunEnvironmentDelete(context.Background(), env, f, "qa-1", false)
	assertExit(t, err, 2)
	assert.Contains(t, err.Error(), "--yes")
}

func TestRunEnvironmentDelete_DeletesWithYes(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunEnvironmentDelete(context.Background(), env, f, "qa-1", true))
	assert.Equal(t, "qa-1", f.lastSlug)
	assert.Contains(t, out.String(), "✓ Environment qa-1 deleted.")
}

func TestRunEnvironmentRestore_RestoresSlug(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunEnvironmentRestore(context.Background(), env, f, "qa-1"))
	assert.Equal(t, "qa-1", f.lastSlug)
	assert.Contains(t, out.String(), "✓ Environment qa-1 restored.")
}

func TestRunEnvironmentPurge_RequiresMatchingConfirm(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunEnvironmentPurge(context.Background(), env, f, "qa-1", "")
	assertExit(t, err, 2)
	assert.Contains(t, err.Error(), "--confirm qa-1")

	err = RunEnvironmentPurge(context.Background(), env, f, "qa-1", "other")
	assertExit(t, err, 2)
	assert.Contains(t, err.Error(), "--confirm qa-1")
}

func TestRunEnvironmentPurge_CallsAPIWhenConfirmed(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunEnvironmentPurge(context.Background(), env, f, "qa-1", "qa-1"))
	assert.Equal(t, "qa-1", f.lastSlug)
	assert.Equal(t, "qa-1", f.lastConfirm)
	assert.Contains(t, out.String(), "✓ Environment qa-1 permanently purged.")
}

func TestEnvironmentCmd_HasEnvAlias(t *testing.T) {
	assert.Contains(t, environmentCmd.Aliases, "env")
}

func TestEnvironmentCommands_RejectInvalidSlugsAndDevPrefixOnCreate(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunEnvironmentCreate(context.Background(), env, f, api.CreateEnvironmentRequest{
		Slug: "dev-alice", EnvClass: "non_prod", Level: 4,
	})
	assertExit(t, err, 2)
	assert.Contains(t, err.Error(), "dev-")

	for _, bad := range []string{"..", "../other", "Bad_Slug", "-leading"} {
		err = RunEnvironmentCreate(context.Background(), env, f, api.CreateEnvironmentRequest{Slug: bad, EnvClass: "non_prod", Level: 4})
		assertExit(t, err, 2)

		name := "Valid"
		err = RunEnvironmentUpdate(context.Background(), env, f, bad, api.UpdateEnvironmentRequest{DisplayName: &name})
		assertExit(t, err, 2)

		err = RunEnvironmentDelete(context.Background(), env, f, bad, true)
		assertExit(t, err, 2)

		err = RunEnvironmentRestore(context.Background(), env, f, bad)
		assertExit(t, err, 2)

		err = RunEnvironmentPurge(context.Background(), env, f, bad, bad)
		assertExit(t, err, 2)
	}
	assert.Empty(t, f.lastSlug, "no mutating API call should run for invalid slugs")
}

func TestRunEnvironmentUpdate_RejectsBlankNameAndPreservesFalseImportSourceInJSON(t *testing.T) {
	f := &fakeEnvironmentAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	blank := "   "
	err := RunEnvironmentUpdate(context.Background(), env, f, "qa-1", api.UpdateEnvironmentRequest{DisplayName: &blank})
	assertExit(t, err, 2)
	assert.Contains(t, err.Error(), "--name cannot be blank")

	env.Format = "json"
	falseVal := false
	err = RunEnvironmentUpdate(context.Background(), env, f, "qa-1", api.UpdateEnvironmentRequest{IsImportSource: &falseVal})
	require.NoError(t, err)
	assert.Contains(t, out.String(), `"is_import_source":false`)
}

func TestEnvironmentDeleteRestorePurge_FormatValidationJSONAndDefaultEnvWarning(t *testing.T) {
	t.Run("invalid format fails before API call", func(t *testing.T) {
		f := &fakeEnvironmentAPI{}
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "josn"

		assertExit(t, RunEnvironmentDelete(context.Background(), env, f, "qa-1", true), 2)
		assertExit(t, RunEnvironmentRestore(context.Background(), env, f, "qa-1"), 2)
		assertExit(t, RunEnvironmentPurge(context.Background(), env, f, "qa-1", "qa-1"), 2)
		assert.Empty(t, f.lastSlug)
	})

	t.Run("delete json prompts on stderr warns on default env and outputs json", func(t *testing.T) {
		f := &fakeEnvironmentAPI{}
		var out, errOut bytes.Buffer
		env := testEnv(&out)
		env.Err = &errOut
		env.In = strings.NewReader("y\n")
		env.Format = "json"
		env.Environment = "qa-1"

		require.NoError(t, RunEnvironmentDelete(context.Background(), env, f, "qa-1", false))
		assert.Contains(t, errOut.String(), "Delete environment qa-1?")
		assert.Contains(t, errOut.String(), "westyx environment set all")
		assert.Equal(t, "{\"slug\":\"qa-1\",\"deleted\":true}\n", out.String())
	})

	t.Run("restore and purge json output", func(t *testing.T) {
		f := &fakeEnvironmentAPI{}
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"

		require.NoError(t, RunEnvironmentRestore(context.Background(), env, f, "qa-1"))
		assert.Equal(t, "{\"slug\":\"qa-1\",\"restored\":true}\n", out.String())

		out.Reset()
		require.NoError(t, RunEnvironmentPurge(context.Background(), env, f, "qa-1", "qa-1"))
		assert.Equal(t, "{\"slug\":\"qa-1\",\"purged\":true}\n", out.String())
	})
}
