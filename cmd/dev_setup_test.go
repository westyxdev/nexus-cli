package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
	"github.com/westyxdev/nexus-cli/internal/projectconfig"
)

type fakeSetupAPI struct {
	service        api.Service
	exchangeError  error
	exchangeResult api.TokenExchangeResult

	gotEnvironment   string
	gotExchangeHost  string
	exchangeAttempts int
}

func (f *fakeSetupAPI) GetService(_ context.Context, _, _, environment string) (api.Service, error) {
	f.gotEnvironment = environment
	return f.service, nil
}

func (f *fakeSetupAPI) TokenExchange(_ context.Context, serviceEndpoint, _ string, _ *int, _ string) (api.TokenExchangeResult, error) {
	f.gotExchangeHost = serviceEndpoint
	f.exchangeAttempts++
	return f.exchangeResult, f.exchangeError
}

func TestRunDevSetup_Success(t *testing.T) {
	dir := t.TempDir()
	fakeAPI := &fakeSetupAPI{
		service: api.Service{
			ID:       "svc-1",
			Name:     "my-api",
			Kind:     "backend",
			Endpoint: "https://swift-ocean-a5rx7.westyx.dev",
		},
		exchangeResult: api.TokenExchangeResult{
			Token:               "session-tok",
			ExpiresAt:           time.Now().Add(8 * time.Hour),
			AllowedEnvironments: []string{"develop"},
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.TenantID = "tenant-1"
	env.ProjectID = "project-1"

	err := RunDevSetup(context.Background(), env, fakeAPI, DevSetupOptions{CredsDir: dir, OIDCToken: tok("keycloak-jwt"), Service: "my-api"})
	require.NoError(t, err)

	assert.Contains(t, out.String(), "Developer WIF configured for: my-api")
	assert.Contains(t, out.String(), "swift-ocean-a5rx7.westyx.dev")

	// Verify credential was persisted.
	entries, err := devcreds.Load(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "svc-1", entries[0].ServiceID)
	assert.Equal(t, "session-tok", entries[0].Token)
}

func TestRunDevSetup_UmbrellaRejected(t *testing.T) {
	fakeAPI := &fakeSetupAPI{
		service: api.Service{
			ID:         "svc-2",
			Name:       "shared",
			Kind:       "umbrella",
			IsUmbrella: true,
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	err := RunDevSetup(context.Background(), env, fakeAPI, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("keycloak-jwt"), Service: "shared"})
	require.Error(t, err)
	assertErrUsageCmd(t, err)
	assert.Contains(t, err.Error(), "umbrella")
}

func TestRunDevSetup_Rerun_Overwrites(t *testing.T) {
	dir := t.TempDir()
	exp := time.Now().Add(time.Hour)

	// Write an existing entry.
	existing := []devcreds.Entry{{
		ServiceID:   "svc-1",
		ServiceName: "my-api",
		Endpoint:    "https://swift-ocean-a5rx7.westyx.dev",
		Token:       "old-token",
		ExpiresAt:   exp,
	}}
	require.NoError(t, devcreds.Save(dir, existing))

	fakeAPI := &fakeSetupAPI{
		service: api.Service{
			ID:       "svc-1",
			Name:     "my-api",
			Kind:     "backend",
			Endpoint: "https://swift-ocean-a5rx7.westyx.dev",
		},
		exchangeResult: api.TokenExchangeResult{
			Token:     "new-token",
			ExpiresAt: exp.Add(8 * time.Hour),
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	err := RunDevSetup(context.Background(), env, fakeAPI, DevSetupOptions{CredsDir: dir, OIDCToken: tok("keycloak-jwt"), Service: "svc-1"})
	require.NoError(t, err)

	entries, err := devcreds.Load(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "new-token", entries[0].Token)
}

func TestRunDevSetup_InvalidTTL_ExitsUsage(t *testing.T) {
	// TTL of -1 means invalid, the function validates before API call.
	fakeAPI := &fakeSetupAPI{
		service: api.Service{ID: "svc-1", Name: "api", Kind: "backend"},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	err := RunDevSetup(context.Background(), env, fakeAPI, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("keycloak-jwt"), Service: "api", TTLSeconds: -1})
	require.Error(t, err)
	assertErrUsageCmd(t, err)
}

func TestRunDevSetup_ExchangesAgainstServiceEndpoint(t *testing.T) {
	fakeAPI := &fakeSetupAPI{
		service: api.Service{
			ID:       "svc-1",
			Name:     "website",
			Kind:     "backend",
			Endpoint: "https://neon-ocean-kce2m.westyx.dev",
		},
		exchangeResult: api.TokenExchangeResult{
			Token:     "session-tok",
			ExpiresAt: time.Now().Add(8 * time.Hour),
		},
	}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunDevSetup(context.Background(), env, fakeAPI, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website"}))
	assert.Equal(t, "https://neon-ocean-kce2m.westyx.dev", fakeAPI.gotExchangeHost)
}

func TestRunDevSetup_EmptyEndpointIsExplicit(t *testing.T) {
	fakeAPI := &fakeSetupAPI{
		service: api.Service{ID: "svc-1", Name: "website", Kind: "backend"},
	}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunDevSetup(context.Background(), env, fakeAPI, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no endpoint")
	assert.Zero(t, fakeAPI.exchangeAttempts, "must not fall back to the configured API base")
}

func TestRunDevSetup_NameResolvesInActiveEnvironment(t *testing.T) {
	fakeAPI := &fakeSetupAPI{
		service: api.Service{
			ID:       "svc-1",
			Name:     "website",
			Kind:     "backend",
			Endpoint: "https://neon-ocean-kce2m.westyx.dev",
		},
		exchangeResult: api.TokenExchangeResult{Token: "t", ExpiresAt: time.Now().Add(time.Hour)},
	}
	var out, errOut bytes.Buffer
	env := testEnv(&out)
	env.Err = &errOut
	env.Environment = "develop"
	env.EnvironmentSource = envSourceGlobal

	require.NoError(t, RunDevSetup(context.Background(), env, fakeAPI, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website"}))
	assert.Equal(t, "develop", fakeAPI.gotEnvironment)
	assert.Contains(t, errOut.String(), `using default environment "develop"`)
}

func TestRunDevSetup_UUIDIgnoresEnvironmentAndBanner(t *testing.T) {
	fakeAPI := &fakeSetupAPI{
		service: api.Service{
			ID:       "0d0d95a8-91ee-453f-80b1-275cb0e3fa10",
			Name:     "website",
			Kind:     "backend",
			Endpoint: "https://neon-ocean-kce2m.westyx.dev",
		},
		exchangeResult: api.TokenExchangeResult{Token: "t", ExpiresAt: time.Now().Add(time.Hour)},
	}
	var out, errOut bytes.Buffer
	env := testEnv(&out)
	env.Err = &errOut
	env.Environment = "develop"
	env.EnvironmentSource = envSourceGlobal

	require.NoError(t, RunDevSetup(context.Background(), env, fakeAPI, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "0d0d95a8-91ee-453f-80b1-275cb0e3fa10"}))
	assert.Empty(t, errOut.String(), "a UUID lookup is not narrowed by the environment, so the notice would be false")
}

// The closing advice must not name WESTYX_ENDPOINT: no SDK reads it, and the
// CLI itself reads that name as the override for its own API base, so a
// developer who exports it breaks their next westyx command.
func TestRunDevSetup_AdviceDoesNotNameTheCLIsOwnEnvVar(t *testing.T) {
	fakeAPI := &fakeSetupAPI{
		service: api.Service{
			ID: "svc-1", Name: "website", Kind: "backend",
			Endpoint: "https://neon-ocean-kce2m.westyx.dev",
		},
		exchangeResult: api.TokenExchangeResult{Token: "t", ExpiresAt: time.Now().Add(time.Hour)},
	}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunDevSetup(context.Background(), env, fakeAPI, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website"}))
	assert.NotContains(t, out.String(), "WESTYX_ENDPOINT")
	assert.Contains(t, out.String(), "https://neon-ocean-kce2m.westyx.dev")
	assert.Contains(t, out.String(), "westyx dev run")
	assert.Contains(t, out.String(), "WESTYX_SERVICE_ENDPOINT")
}

func tok(s string) func() string { return func() string { return s } }

// --- dev setup as the one setup command ---

type multiSetupAPI struct {
	services  map[string]api.Service
	failFor   map[string]bool
	onResolve func()
	listed    []api.Service
	resources map[string][]api.Resource
	exchanged []string // service ids, in order
	tokens    []string // the login token each exchange carried
}

func (m *multiSetupAPI) GetService(_ context.Context, idOrName, _, _ string) (api.Service, error) {
	if m.onResolve != nil {
		m.onResolve()
	}
	svc, ok := m.services[idOrName]
	if !ok {
		return api.Service{}, clierror.ErrUsage(fmt.Sprintf("no item matching %q", idOrName))
	}
	return svc, nil
}

func (m *multiSetupAPI) TokenExchange(_ context.Context, _, serviceID string, _ *int, oidcToken string) (api.TokenExchangeResult, error) {
	m.exchanged = append(m.exchanged, serviceID)
	m.tokens = append(m.tokens, oidcToken)
	if m.failFor[serviceID] {
		return api.TokenExchangeResult{}, errors.New("developer_wif_role_insufficient")
	}
	return api.TokenExchangeResult{Token: "session-" + serviceID, ExpiresAt: time.Now().Add(8 * time.Hour)}, nil
}

func threeServices() map[string]api.Service {
	return map[string]api.Service{
		"website-api":    {ID: "s-api", Name: "website-api", Endpoint: "https://api.westyx.dev"},
		"website-worker": {ID: "s-worker", Name: "website-worker", Endpoint: "https://worker.westyx.dev"},
	}
}

// A project directory whose scripts name two services (one of them twice) and a
// script that uses no SDK.
func projectWithScripts(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeRunConfig(t, dir, `workspace {
  tenant  = "7565e284-e100-4b05-970a-acf6b7dd4504"
  project = "14ecd107-375c-4bc5-b5f7-f926b6c1e807"
}

script "api" {
  command = "dotnet run --project Api"
  service = "website-api"
}

script "api-watch" {
  command = "dotnet watch --project Api"
  service = "website-api"
}

script "worker" {
  command = "dotnet run --project Worker"
  service = "website-worker"
}

script "lint" {
  command = "dotnet format"
}
`)
	return dir
}

func setupEnv(dir string) *Env {
	return &Env{CWD: dir, TenantID: "t-1", ProjectID: "p-1", Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
}

// One login yields every service's session in one run, and one file.
func TestRunDevSetup_EveryScriptServiceFromOneRun(t *testing.T) {
	dir := projectWithScripts(t)
	credsDir := t.TempDir()
	fake := &multiSetupAPI{services: threeServices()}

	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{CredsDir: credsDir, OIDCToken: tok("jwt")}))

	assert.ElementsMatch(t, []string{"s-api", "s-worker"}, fake.exchanged, "each named service once, the duplicate collapsed")
	entries, err := devcreds.Load(credsDir)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	for _, e := range entries {
		assert.NotEmpty(t, e.Token)
	}
}

// A failure for one service must not discard the sessions issued for the others.
func TestRunDevSetup_OneFailingServiceKeepsTheOthers(t *testing.T) {
	dir := projectWithScripts(t)
	credsDir := t.TempDir()
	fake := &multiSetupAPI{services: threeServices(), failFor: map[string]bool{"s-worker": true}}
	env := setupEnv(dir)

	err := RunDevSetup(context.Background(), env, fake, DevSetupOptions{CredsDir: credsDir, OIDCToken: tok("jwt")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "website-worker")

	entries, lerr := devcreds.Load(credsDir)
	require.NoError(t, lerr)
	require.Len(t, entries, 1)
	assert.Equal(t, "s-api", entries[0].ServiceID)
	assert.Contains(t, env.Err.(*bytes.Buffer).String(), "✗ website-worker")
}

func TestRunDevSetup_NothingNamedIsAUsageError(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, "workspace {\n  tenant  = \"t\"\n}\n\nscript \"lint\" {\n  command = \"make lint\"\n}\n")
	err := RunDevSetup(context.Background(), setupEnv(dir), &multiSetupAPI{}, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt")})
	require.Error(t, err)
	assertErrUsageCmd(t, err)
	assert.Contains(t, err.Error(), `service = "<name>"`)
}

func TestRunDevSetup_NotLoggedIn(t *testing.T) {
	err := RunDevSetup(context.Background(), setupEnv(t.TempDir()), &multiSetupAPI{}, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok(""), Service: "website-api"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "westyx login")
	assert.Equal(t, 3, clierror.ExitCode(err))
}

// The login token is read after the service is resolved: resolving is the
// first API call, which is when the transport refreshes an expired login.
func TestRunDevSetup_ExchangesTheTokenAsRefreshedByResolution(t *testing.T) {
	current := "expired-login-token"
	fake := &multiSetupAPI{services: threeServices(), onResolve: func() { current = "refreshed-login-token" }}
	require.NoError(t, RunDevSetup(context.Background(), setupEnv(t.TempDir()), fake, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: func() string { return current }, Service: "website-api"}))
	require.Len(t, fake.tokens, 1)
	assert.Equal(t, "refreshed-login-token", fake.tokens[0])
}

// In a project directory without one, setup writes .westyx/config from the
// active context - ids, with the names in the comment above.
func TestRunDevSetup_CreatesTheWorkspaceInAProjectDirectory(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	env := setupEnv(dir)
	env.TenantID, env.ProjectID = "7565e284-e100-4b05-970a-acf6b7dd4504", "14ecd107-375c-4bc5-b5f7-f926b6c1e807"

	err := RunDevSetup(context.Background(), env, &multiSetupAPI{services: threeServices()}, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website-api"})
	require.NoError(t, err)

	cfg, perr := projectconfig.Parse(filepath.Join(dir, ".westyx", "config"))
	require.NoError(t, perr)
	assert.Equal(t, env.TenantID, cfg.Tenant)
	assert.Equal(t, env.ProjectID, cfg.Project)
}

// Outside a project (in the user's home directory), setup writes nothing into the working directory.
func TestRunDevSetup_WritesNoWorkspaceOutsideAProject(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	err := RunDevSetup(context.Background(), setupEnv(dir), &multiSetupAPI{services: threeServices()}, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website-api"})
	require.NoError(t, err)
	_, statErr := os.Stat(filepath.Join(dir, ".westyx"))
	assert.True(t, os.IsNotExist(statErr), "a home directory must not gain a .westyx/")
}

// Both fakes answer the pull-side calls the values step makes; the services
// list is empty unless a test says otherwise.
func (f *fakeSetupAPI) ListServices(context.Context, string, string) ([]api.Service, error) {
	return nil, nil
}

func (f *fakeSetupAPI) ListAllResources(context.Context, string) ([]api.Resource, error) {
	return nil, nil
}

func (m *multiSetupAPI) ListServices(context.Context, string, string) ([]api.Service, error) {
	return m.listed, nil
}

func (m *multiSetupAPI) ListAllResources(_ context.Context, serviceID string) ([]api.Resource, error) {
	return m.resources[serviceID], nil
}

// --- the values step ---

func TestRunDevSetup_ValuesFromDotEnvAreAnalyzedNotPushed(t *testing.T) {
	dir := projectWithScripts(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("APP_ENV=development\nDB_PASSWORD=hunter2\n"), 0o600))
	env := setupEnv(dir)

	require.NoError(t, RunDevSetup(context.Background(), env, &multiSetupAPI{services: threeServices()}, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt")}))

	_, err := os.Stat(filepath.Join(dir, ".westyx", ".wx"))
	require.NoError(t, err, "the .env must be analyzed into .westyx/.wx")
	assert.Contains(t, env.Out.(*bytes.Buffer).String(), "westyx dev push", "an analyzed file is reviewed, then pushed by the person")
}

func TestRunDevSetup_AnExistingWxIsLeftAlone(t *testing.T) {
	dir := projectWithScripts(t)
	wx := filepath.Join(dir, ".westyx", ".wx")
	require.NoError(t, os.WriteFile(wx, []byte("# mine\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("A=b\n"), 0o600))

	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), &multiSetupAPI{services: threeServices()}, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt")}))

	got, _ := os.ReadFile(wx)
	assert.Equal(t, "# mine\n", string(got), "a re-run must not overwrite values")
}

func TestRunDevSetup_NexusStateIsPulledRatherThanAnalyzed(t *testing.T) {
	dir := projectWithScripts(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("A=b\n"), 0o600))
	fake := &multiSetupAPI{services: threeServices(), listed: []api.Service{{ID: "s-api", Name: "website-api", Kind: "backend"}}}
	env := setupEnv(dir)

	require.NoError(t, RunDevSetup(context.Background(), env, fake, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt")}))

	assert.NotContains(t, env.Out.(*bytes.Buffer).String(), "westyx dev push", "values already in Nexus are pulled, not re-imported")
	_, err := os.Stat(filepath.Join(dir, ".westyx", ".wx"))
	require.NoError(t, err)
}

// --- the connection-settings offer ---

const envWithConnection = "# local\nexport WESTYX_API_ENDPOINT=https://velvet.westyx.dev\nAPP_ENV=development\nWESTYX_API_KEY=wxs_live\n"

func analyzedProject(t *testing.T) (dir, envPath string) {
	t.Helper()
	dir = projectWithScripts(t)
	envPath = filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte(envWithConnection), 0o600))
	return dir, envPath
}

func TestRunDevSetup_RemovesConnectionSettingsOnYes(t *testing.T) {
	dir, envPath := analyzedProject(t)
	env := setupEnv(dir)
	env.In = strings.NewReader("y\n")

	require.NoError(t, RunDevSetup(context.Background(), env, &multiSetupAPI{services: threeServices()}, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt")}))

	got, err := os.ReadFile(envPath)
	require.NoError(t, err)
	assert.Equal(t, "# local\nAPP_ENV=development\n", string(got), "only the WESTYX_ lines go; comments and values stay")
	info, _ := os.Stat(envPath)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the file keeps its permissions")
}

func TestRunDevSetup_KeepsDotEnvOnNo(t *testing.T) {
	dir, envPath := analyzedProject(t)
	env := setupEnv(dir)
	env.In = strings.NewReader("n\n")

	require.NoError(t, RunDevSetup(context.Background(), env, &multiSetupAPI{services: threeServices()}, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt")}))

	got, _ := os.ReadFile(envPath)
	assert.Equal(t, envWithConnection, string(got))
}

// Without a terminal nothing is edited - the lines are only named.
func TestRunDevSetup_NeverEditsDotEnvWithoutATerminal(t *testing.T) {
	dir, envPath := analyzedProject(t)
	env := setupEnv(dir)

	require.NoError(t, RunDevSetup(context.Background(), env, &multiSetupAPI{services: threeServices()}, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt")}))

	got, _ := os.ReadFile(envPath)
	assert.Equal(t, envWithConnection, string(got))
	assert.Contains(t, env.Out.(*bytes.Buffer).String(), "WESTYX_API_KEY")
}

// --- --env-file ---

func envFileProject(t *testing.T) (string, *multiSetupAPI) {
	t.Helper()
	dir := projectWithScripts(t)
	writeRunWx(t, dir, ".wx", minimalWx)
	fake := &multiSetupAPI{
		services: threeServices(),
		resources: map[string][]api.Resource{"s-1": {
			{Kind: "config", Key: "APP_ENV", Value: "development"},
			{Kind: "secret", Key: "GREETING", Value: "say \"hi\" # now\nbye"},
		}},
	}
	return dir, fake
}

func TestRunDevSetup_EnvFileHoldsWhatDevRunWouldInject(t *testing.T) {
	dir, fake := envFileProject(t)
	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website-api", EnvFile: true}))

	path := filepath.Join(dir, ".env.westyx")
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(content), `APP_ENV="development"`)
	assert.Contains(t, string(content), `GREETING="say \"hi\" # now\nbye"`, "quotes, # and line breaks survive as escapes")
	assert.Contains(t, string(content), `WESTYX_SERVICE_ENDPOINT="https://api.westyx.dev"`)

	info, _ := os.Stat(path)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "it holds secrets")
}

// Like a .wx, the file is ignored by git the moment it exists - once.
func TestRunDevSetup_EnvFileIsGitignoredOnce(t *testing.T) {
	dir, fake := envFileProject(t)
	for i := 0; i < 2; i++ {
		require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website-api", EnvFile: true}))
	}
	gi, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(gi), ".env.westyx\n"))
}

func TestRunDevSetup_EnvFileNeedsAProjectDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	err := RunDevSetup(context.Background(), setupEnv(dir), &multiSetupAPI{services: threeServices()}, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website-api", EnvFile: true})
	require.Error(t, err)
	assertErrUsageCmd(t, err)
}

// --- the default script ---

const workspaceOnlyConfig = "workspace {\n  tenant  = \"t\"\n  project = \"p\"\n}\n"

func nodeProject(t *testing.T, lockfiles ...string) string {
	t.Helper()
	dir := t.TempDir()
	writeRunConfig(t, dir, workspaceOnlyConfig)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"dev":"vite"}}`), 0o600))
	for _, l := range lockfiles {
		require.NoError(t, os.WriteFile(filepath.Join(dir, l), nil, 0o600))
	}
	return dir
}

func runDefaultScript(t *testing.T, dir string, fake *multiSetupAPI, service string) (projectconfig.Config, []setupAction, *Env) {
	t.Helper()
	env := setupEnv(dir)
	cfg, err := projectconfig.Parse(filepath.Join(dir, ".westyx", "config"))
	require.NoError(t, err)
	cfg, actions, err := devSetupDefaultScript(context.Background(), env, fake, DevSetupOptions{Service: service}, cfg)
	require.NoError(t, err)
	return cfg, actions, env
}

func TestDevSetupDefaultScript_OneServiceIsNamed(t *testing.T) {
	dir := nodeProject(t, "bun.lock")
	fake := &multiSetupAPI{listed: []api.Service{
		{Name: "umbrella", IsUmbrella: true}, {Name: "web", Kind: "frontend"},
	}}
	cfg, actions, env := runDefaultScript(t, dir, fake, "")

	assert.Empty(t, actions)
	assert.Equal(t, projectconfig.Script{Command: "bun run dev", Service: "web"}, cfg.Scripts["dev"])
	assert.Equal(t, "dev", cfg.DefaultScript)
	assert.Contains(t, env.Out.(*bytes.Buffer).String(), `✓ Added script "dev": bun run dev (service web)`)
}

func TestDevSetupDefaultScript_SeveralServicesLeaveTheServiceToThePerson(t *testing.T) {
	dir := nodeProject(t, "package-lock.json")
	fake := &multiSetupAPI{listed: []api.Service{{Name: "web"}, {Name: "admin"}}}
	cfg, actions, _ := runDefaultScript(t, dir, fake, "")

	assert.Equal(t, projectconfig.Script{Command: "npm run dev"}, cfg.Scripts["dev"])
	require.Len(t, actions, 1)
	assert.Equal(t, filepath.Join(".westyx", "config"), actions[0].File)
	assert.Equal(t, []string{`  service = "<name>"`}, actions[0].Lines)
	assert.Contains(t, actions[0].Why, "admin, web")
}

func TestDevSetupDefaultScript_TheFlagNamesTheService(t *testing.T) {
	dir := nodeProject(t, "pnpm-lock.yaml")
	fake := &multiSetupAPI{listed: []api.Service{{Name: "web"}, {Name: "admin"}}}
	cfg, actions, _ := runDefaultScript(t, dir, fake, "admin")

	assert.Empty(t, actions)
	assert.Equal(t, projectconfig.Script{Command: "pnpm run dev", Service: "admin"}, cfg.Scripts["dev"])
}

func TestDevSetupDefaultScript_AnExistingScriptIsKept(t *testing.T) {
	dir := projectWithScripts(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o600))
	before, _ := os.ReadFile(filepath.Join(dir, ".westyx", "config"))
	_, actions, _ := runDefaultScript(t, dir, &multiSetupAPI{}, "")

	assert.Empty(t, actions)
	after, _ := os.ReadFile(filepath.Join(dir, ".westyx", "config"))
	assert.Equal(t, string(before), string(after))
}

func TestDevSetupDefaultScript_AmbiguousLockfilesBecomeAnAction(t *testing.T) {
	dir := nodeProject(t, "package-lock.json", "yarn.lock")
	cfg, actions, _ := runDefaultScript(t, dir, &multiSetupAPI{listed: []api.Service{{Name: "web"}}}, "")

	assert.Empty(t, cfg.Scripts)
	require.Len(t, actions, 1)
	assert.Contains(t, actions[0].Why, "package-lock.json, yarn.lock")
	assert.Equal(t, []string{`script "dev" {`, `  command = "<the command that starts your app>"`, `  service = "web"`, `}`}, actions[0].Lines)
}

func TestDevSetupDefaultScript_NoRecognisedProjectDoesNothing(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, workspaceOnlyConfig)
	cfg, actions, _ := runDefaultScript(t, dir, &multiSetupAPI{}, "")
	assert.Empty(t, actions)
	assert.Empty(t, cfg.Scripts)
}

// --- a session that does not reach the service's environment ---

func TestRunDevSetup_WarnsWhenTheSessionDoesNotReachTheServiceEnvironment(t *testing.T) {
	credsDir := t.TempDir()
	env := setupEnv(t.TempDir())
	fake := &envSetupAPI{
		multiSetupAPI: multiSetupAPI{services: map[string]api.Service{
			"website": {ID: "s-web", Name: "website", Env: "prod", Endpoint: "https://velvet-beacon.westyx.dev"},
		}},
		allowed: []string{"develop", "dev-me"},
	}

	require.NoError(t, RunDevSetup(context.Background(), env, fake, DevSetupOptions{CredsDir: credsDir, OIDCToken: tok("jwt"), Service: "website"}))

	out := env.Out.(*bytes.Buffer).String()
	assert.NotContains(t, out, "✓ Developer WIF configured for: website")
	assert.Contains(t, out, `⚠ The Developer WIF session for website does not reach its environment "prod"`)
	assert.Contains(t, out, "it reaches develop, dev-me")
	entries, err := devcreds.Load(credsDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "prod", entries[0].ServiceEnv)
}

func TestRunDevSetup_ReachableEnvironmentIsConfirmed(t *testing.T) {
	env := setupEnv(t.TempDir())
	fake := &envSetupAPI{
		multiSetupAPI: multiSetupAPI{services: map[string]api.Service{
			"website": {ID: "s-web", Name: "website", Env: "develop", Endpoint: "https://neon-ocean.westyx.dev"},
		}},
		allowed: []string{"develop", "dev-me"},
	}

	require.NoError(t, RunDevSetup(context.Background(), env, fake, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website"}))

	out := env.Out.(*bytes.Buffer).String()
	assert.Contains(t, out, "✓ Developer WIF configured for: website")
	assert.NotContains(t, out, "does not reach")
}

// envSetupAPI answers the exchange with a fixed environment allowlist.
type envSetupAPI struct {
	multiSetupAPI
	allowed []string
}

func (e *envSetupAPI) TokenExchange(_ context.Context, _, serviceID string, _ *int, _ string) (api.TokenExchangeResult, error) {
	return api.TokenExchangeResult{Token: "session-" + serviceID, ExpiresAt: time.Now().Add(8 * time.Hour), AllowedEnvironments: e.allowed}, nil
}

// Regression test for #463: a completely empty directory (no .git, no .env, no .westyx)
// runs dev setup --service <name> -> creates .westyx/config and .westyx/.wx -> dev run works.
func TestRunDevSetup_EmptyDir_CreatesConfigAndRunsDevRun(t *testing.T) {
	dir := t.TempDir()
	credsDir := t.TempDir()
	svc := api.Service{
		ID:       "s-arcade",
		Name:     "arcade-api",
		Kind:     "backend",
		Env:      "develop",
		Endpoint: "https://arcade-api.westyx.dev",
	}
	setupAPI := &multiSetupAPI{
		services: map[string]api.Service{"arcade-api": svc},
		listed:   []api.Service{svc},
		resources: map[string][]api.Resource{
			"s-arcade": {{Kind: "config", Key: "APP_MODE", Value: "arcade"}},
		},
	}

	env := setupEnv(dir)
	env.Environment = "develop"
	require.NoError(t, RunDevSetup(context.Background(), env, setupAPI, DevSetupOptions{
		CredsDir:  credsDir,
		OIDCToken: tok("jwt"),
		Service:   "arcade-api",
	}))

	cfg, err := projectconfig.Parse(filepath.Join(dir, ".westyx", "config"))
	require.NoError(t, err)
	assert.Equal(t, "t-1", cfg.Tenant)
	assert.Equal(t, "p-1", cfg.Project)
	assert.Equal(t, "develop", cfg.Environment)
	assert.Equal(t, "arcade-api", cfg.Service)

	_, err = os.Stat(filepath.Join(dir, ".westyx", ".wx"))
	require.NoError(t, err, "dev setup should pull .westyx/.wx")

	// Now dev run in the same directory finds .westyx/config and runs both with and without --service.
	runAPI := &fakeRunAPI{
		services:  map[string]api.Service{"arcade-api": svc},
		resources: setupAPI.resources,
	}
	for _, serviceFlag := range []string{"arcade-api", ""} {
		t.Run("serviceFlag="+serviceFlag, func(t *testing.T) {
			runEnv := devRunEnv(t, dir)
			runEnv.TenantID = "t-1"
			runEnv.ProjectID = "p-1"
			runEnv.Environment = "develop"
			runEnv.CredsDir = credsDir
			runEnv.Service = serviceFlag

			var gotArgv []string
			var gotExtra []string
			err := RunDevRunArgs(context.Background(), runEnv, runAPI, "", []string{"echo", "hello world"}, "", DevRunExec{
				RunArgs: func(_ context.Context, _, extra, argv []string) error {
					gotExtra = extra
					gotArgv = argv
					return nil
				},
			})
			require.NoError(t, err)
			assert.Equal(t, []string{"echo", "hello world"}, gotArgv)
			assert.Contains(t, gotExtra, "APP_MODE=arcade")
			assert.Contains(t, gotExtra, "WESTYX_SERVICE_ENDPOINT=https://arcade-api.westyx.dev")
		})
	}
}

func TestRunDevSetup_EmptyDir_BareSetupUsesSingleService(t *testing.T) {
	dir := t.TempDir()
	credsDir := t.TempDir()
	svc := api.Service{
		ID:       "s-only",
		Name:     "solo-api",
		Kind:     "backend",
		Env:      "develop",
		Endpoint: "https://solo-api.westyx.dev",
	}
	fake := &multiSetupAPI{
		services: map[string]api.Service{"solo-api": svc},
		listed:   []api.Service{{ID: "u-1", Name: "shared", IsUmbrella: true}, svc},
	}

	env := setupEnv(dir)
	env.Environment = "develop"
	require.NoError(t, RunDevSetup(context.Background(), env, fake, DevSetupOptions{
		CredsDir:  credsDir,
		OIDCToken: tok("jwt"),
	}))

	cfg, err := projectconfig.Parse(filepath.Join(dir, ".westyx", "config"))
	require.NoError(t, err)
	assert.Equal(t, "solo-api", cfg.Service)
	assert.Equal(t, []string{"s-only"}, fake.exchanged)
}

func TestRunDevSetup_UpdatesExistingConfigPreservingScripts(t *testing.T) {
	dir := projectWithScripts(t)
	env := setupEnv(dir)
	env.Environment = "develop"
	env.EnvironmentSource = envSourceGlobal

	require.NoError(t, RunDevSetup(context.Background(), env, &multiSetupAPI{services: threeServices()}, DevSetupOptions{
		CredsDir:  t.TempDir(),
		OIDCToken: tok("jwt"),
		Service:   "website-api",
	}))

	cfg, err := projectconfig.Parse(filepath.Join(dir, ".westyx", "config"))
	require.NoError(t, err)
	assert.Equal(t, "7565e284-e100-4b05-970a-acf6b7dd4504", cfg.Tenant, "committed tenant must not be overwritten")
	assert.Empty(t, cfg.Environment, "global default environment must not leak into committed config")
	assert.Empty(t, cfg.Service, "one-off --service must not be persisted when scripts already exist")
	assert.Equal(t, "dotnet run --project Api", cfg.Scripts["api"].Command)
	assert.Equal(t, "dotnet run --project Worker", cfg.Scripts["worker"].Command)
	assert.Equal(t, "dotnet format", cfg.Scripts["lint"].Command)
}

func TestRunDevSetup_RefusesNestedSubdirInsideGitRepo(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, ".git"), 0o755))
	subdir := filepath.Join(root, "src", "api")
	require.NoError(t, os.MkdirAll(subdir, 0o755))

	err := RunDevSetup(context.Background(), setupEnv(subdir), &multiSetupAPI{services: threeServices()}, DevSetupOptions{
		CredsDir:  t.TempDir(),
		OIDCToken: tok("jwt"),
		Service:   "website-api",
	})
	require.NoError(t, err)
	_, statErr := os.Stat(filepath.Join(subdir, ".westyx"))
	assert.True(t, os.IsNotExist(statErr), "nested subdirectory inside a git repo must not gain a .westyx/")
}

func TestRunDevSetup_AllowsSubdirWithDotEnvAndHomeDotfilesRepo(t *testing.T) {
	t.Run("monorepo subdir with .env", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(root, ".git"), 0o755))
		svcDir := filepath.Join(root, "services", "api")
		require.NoError(t, os.MkdirAll(svcDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(svcDir, ".env"), []byte("PORT=8080\n"), 0o600))

		require.NoError(t, RunDevSetup(context.Background(), setupEnv(svcDir), &multiSetupAPI{services: threeServices()}, DevSetupOptions{
			CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website-api",
		}))
		_, err := os.Stat(filepath.Join(svcDir, ".westyx", "config"))
		require.NoError(t, err)
	})

	t.Run("empty project under dotfiles git home", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		require.NoError(t, os.Mkdir(filepath.Join(home, ".git"), 0o755))
		projDir := filepath.Join(home, "Projects", "new-app")
		require.NoError(t, os.MkdirAll(projDir, 0o755))

		require.NoError(t, RunDevSetup(context.Background(), setupEnv(projDir), &multiSetupAPI{services: threeServices()}, DevSetupOptions{
			CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website-api",
		}))
		_, err := os.Stat(filepath.Join(projDir, ".westyx", "config"))
		require.NoError(t, err)
	})
}

// Regression test for #599: in an empty directory (no .westyx/.wx) on a multi-env project
// where unrelated services share a name across environments, dev setup --service <id>
// must scope the initial auto-pull to that service rather than running an unscoped pull.
func TestRunDevSetup_ServiceFlagScopesAutoPullOnMultiEnvProject(t *testing.T) {
	dir := t.TempDir()
	credsDir := t.TempDir()

	targetID := "11111111-2222-3333-4444-555555555555"
	targetSvc := api.Service{
		ID:       targetID,
		Name:     "backend-api",
		Kind:     "backend",
		Env:      "develop",
		Endpoint: "https://backend-api.westyx.dev",
	}
	otherDev := api.Service{ID: "svc-vue-1", Name: "Vue Dashboard", Kind: "frontend", Env: "develop"}
	otherPersonal := api.Service{ID: "svc-vue-2", Name: "Vue Dashboard", Kind: "frontend", Env: "dev-alice"}

	fake := &multiSetupAPI{
		services: map[string]api.Service{targetID: targetSvc},
		listed:   []api.Service{otherDev, otherPersonal, targetSvc},
		resources: map[string][]api.Resource{
			targetID:    {{Kind: "config", Key: "APP_ENV", Value: "develop"}},
			"svc-vue-1": {{Kind: "config", Key: "OTHER_KEY", Value: "should-not-be-pulled"}},
		},
	}

	env := setupEnv(dir) // env.Environment is "" (multi-env project, no active env)
	require.NoError(t, RunDevSetup(context.Background(), env, fake, DevSetupOptions{
		CredsDir:  credsDir,
		OIDCToken: tok("jwt"),
		Service:   targetID,
	}))

	wxBytes, err := os.ReadFile(filepath.Join(dir, ".westyx", ".wx"))
	require.NoError(t, err)
	wxContent := string(wxBytes)
	assert.Contains(t, wxContent, `"backend-api"`)
	assert.Contains(t, wxContent, `APP_ENV`)
	assert.NotContains(t, wxContent, `Vue Dashboard`)
	assert.NotContains(t, wxContent, `OTHER_KEY`)
	assert.Equal(t, []string{targetID}, fake.exchanged)
}

func TestRunDevSetup_SecondServiceFlagMergesIntoExistingWx(t *testing.T) {
	dir := t.TempDir()
	credsDir := t.TempDir()

	svcA := api.Service{ID: "svc-a", Name: "api-a", Kind: "backend", Env: "develop", Endpoint: "https://a.westyx.dev"}
	svcB := api.Service{ID: "svc-b", Name: "api-b", Kind: "backend", Env: "develop", Endpoint: "https://b.westyx.dev"}
	fake := &multiSetupAPI{
		services: map[string]api.Service{"svc-a": svcA, "svc-b": svcB},
		listed:   []api.Service{svcA, svcB},
		resources: map[string][]api.Resource{
			"svc-a": {{Kind: "config", Key: "KEY_A", Value: "val-a"}},
			"svc-b": {{Kind: "config", Key: "KEY_B", Value: "val-b"}},
		},
	}

	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{
		CredsDir: credsDir, OIDCToken: tok("jwt"), Service: "svc-a",
	}))
	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{
		CredsDir: credsDir, OIDCToken: tok("jwt"), Service: "svc-b",
	}))

	wxBytes, err := os.ReadFile(filepath.Join(dir, ".westyx", ".wx"))
	require.NoError(t, err)
	wxContent := string(wxBytes)
	assert.Contains(t, wxContent, `"api-a"`)
	assert.Contains(t, wxContent, `KEY_A`)
	assert.Contains(t, wxContent, `"api-b"`)
	assert.Contains(t, wxContent, `KEY_B`)
}

func TestRunDevSetup_UmbrellaServiceDoesNotWriteWx(t *testing.T) {
	dir := t.TempDir()
	umbrella := api.Service{ID: "svc-umb", Name: "shared", Kind: "umbrella", IsUmbrella: true, Env: "develop"}
	fake := &multiSetupAPI{
		services: map[string]api.Service{"shared": umbrella},
		listed:   []api.Service{umbrella},
	}

	err := RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{
		CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "shared",
	})
	require.Error(t, err)
	assertErrUsageCmd(t, err)
	assert.Contains(t, err.Error(), "umbrella")
	_, statErr := os.Stat(filepath.Join(dir, ".westyx", ".wx"))
	assert.True(t, os.IsNotExist(statErr), "umbrella rejection must not leave an empty .wx behind")
}

func TestRunDevSetup_SameNamedServiceDifferentEnvReplacesBlock(t *testing.T) {
	dir := t.TempDir()
	credsDir := t.TempDir()

	svcDev := api.Service{ID: "svc-vue-dev", Name: "Vue Dashboard", Kind: "frontend", Env: "develop", Endpoint: "https://vue-dev.westyx.dev"}
	svcAlice := api.Service{ID: "svc-vue-alice", Name: "Vue Dashboard", Kind: "frontend", Env: "dev-alice", Endpoint: "https://vue-alice.westyx.dev"}
	fake := &multiSetupAPI{
		services: map[string]api.Service{svcDev.ID: svcDev, svcAlice.ID: svcAlice},
		listed:   []api.Service{svcDev, svcAlice},
		resources: map[string][]api.Resource{
			svcDev.ID:   {{Kind: "config", Key: "API_URL", Value: "https://dev.example"}},
			svcAlice.ID: {{Kind: "config", Key: "API_URL", Value: "https://alice.example"}},
		},
	}

	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{
		CredsDir: credsDir, OIDCToken: tok("jwt"), Service: svcDev.ID,
	}))
	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{
		CredsDir: credsDir, OIDCToken: tok("jwt"), Service: svcAlice.ID,
	}))

	wxBytes, err := os.ReadFile(filepath.Join(dir, ".westyx", ".wx"))
	require.NoError(t, err)
	wxContent := string(wxBytes)
	assert.Contains(t, wxContent, svcAlice.ID)
	assert.Contains(t, wxContent, "https://alice.example")
	assert.NotContains(t, wxContent, "https://dev.example")
}

func TestRunDevSetup_PlainSetupAfterScopedSetupMergesMissingScriptService(t *testing.T) {
	dir := projectWithScripts(t)
	credsDir := t.TempDir()

	svcAPI := api.Service{ID: "s-api", Name: "website-api", Kind: "backend", Env: "develop", Endpoint: "https://api.westyx.dev"}
	svcWorker := api.Service{ID: "s-worker", Name: "website-worker", Kind: "backend", Env: "develop", Endpoint: "https://worker.westyx.dev"}
	fake := &multiSetupAPI{
		services: map[string]api.Service{"website-api": svcAPI, "website-worker": svcWorker},
		listed:   []api.Service{svcAPI, svcWorker},
		resources: map[string][]api.Resource{
			"s-api":    {{Kind: "config", Key: "API_KEY", Value: "api-val"}},
			"s-worker": {{Kind: "config", Key: "WORKER_KEY", Value: "worker-val"}},
		},
	}

	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{
		CredsDir: credsDir, OIDCToken: tok("jwt"), Service: "website-api",
	}))
	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{
		CredsDir: credsDir, OIDCToken: tok("jwt"),
	}))

	wxBytes, err := os.ReadFile(filepath.Join(dir, ".westyx", ".wx"))
	require.NoError(t, err)
	wxContent := string(wxBytes)
	assert.Contains(t, wxContent, `"website-api"`)
	assert.Contains(t, wxContent, `API_KEY`)
	assert.Contains(t, wxContent, `"website-worker"`)
	assert.Contains(t, wxContent, `WORKER_KEY`)
}

func TestRunDevSetup_ServiceFlagOnEmptyWorkspaceWxLeavesItAlone(t *testing.T) {
	dir := projectWithScripts(t)
	wxPath := filepath.Join(dir, ".westyx", ".wx")
	require.NoError(t, os.WriteFile(wxPath, []byte("# hand-written\n"), 0o600))

	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), &multiSetupAPI{services: threeServices()}, DevSetupOptions{
		CredsDir: t.TempDir(), OIDCToken: tok("jwt"), Service: "website-api",
	}))

	got, err := os.ReadFile(wxPath)
	require.NoError(t, err)
	assert.Equal(t, "# hand-written\n", string(got))
}

func TestResolveDevSetupOIDCToken(t *testing.T) {
	store, err := config.OpenAt(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, store.Save(&config.Config{
		Auth: config.AuthConfig{AccessToken: "profile-tok"},
	}))

	t.Run("falls back to profile access token when WESTYX_TOKEN is unset", func(t *testing.T) {
		t.Setenv("WESTYX_TOKEN", "")
		assert.Equal(t, "profile-tok", resolveDevSetupOIDCToken(store))
	})

	t.Run("prefers WESTYX_TOKEN bypass over profile token", func(t *testing.T) {
		t.Setenv("WESTYX_TOKEN", "env-bypass-tok")
		assert.Equal(t, "env-bypass-tok", resolveDevSetupOIDCToken(store))
	})

	t.Run("returns WESTYX_TOKEN even with nil store", func(t *testing.T) {
		t.Setenv("WESTYX_TOKEN", "env-only-tok")
		assert.Equal(t, "env-only-tok", resolveDevSetupOIDCToken(nil))
	})
}
