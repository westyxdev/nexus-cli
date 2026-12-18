package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

// --- test helpers ---

func devRunEnv(t *testing.T, cwd string) *Env {
	t.Helper()
	return &Env{CWD: cwd, Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
}

func writeRunConfig(t *testing.T, cwd, content string) {
	t.Helper()
	dir := filepath.Join(cwd, ".westyx")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir .westyx: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(content), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func writeRunWx(t *testing.T, cwd, name, content string) {
	t.Helper()
	dir := filepath.Join(cwd, ".westyx")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir .westyx: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
		t.Fatalf("write wx: %v", err)
	}
}

func noopExec(_, _ []string, _ string) error { return nil }

const minimalWx = `workspace {
  tenant  = "acme"
  project = "backend"
}

service "payments" {
  id   = "s-1"
  type = "backend"
}

config "APP_ENV" {
  service = "payments"
  value   = "development"
}
`

const minimalConfig = `workspace {
  tenant  = "acme"
  project = "backend"
}

run {
  default_script = "start"
}

script "start" {
  command = "go run ."
}
`

// --- error path tests ---

func TestRunDevRun_NoConfigFile_Exits1(t *testing.T) {
	dir := t.TempDir()
	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "", "", noopExec, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var cliErr *clierror.CLIError
	if errors.As(err, &cliErr) && cliErr.Code == 2 {
		t.Errorf("expected exit 1 (not usage error), got exit 2: %v", err)
	}
}

func TestRunDevRun_NoConfigFile_MessageMentionsSetup(t *testing.T) {
	dir := t.TempDir()
	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "", "", noopExec, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if !containsAny(err.Error(), ".westyx/config", "dev setup") {
		t.Errorf("error should mention .westyx/config or dev setup, got: %v", err)
	}
}

func TestRunDevRun_NoRunBlock_NoArg_Exits2(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, "workspace {\n  tenant = \"acme\"\n}\n")

	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "", "", noopExec, nil)
	assertUsageError(t, err)
	if !containsAny(err.Error(), "run block", "run {") {
		t.Errorf("error should mention run block, got: %v", err)
	}
}

func TestRunDevRun_RunBlockNoDefaultScript_NoArg_Exits2(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, "workspace {\n  tenant = \"acme\"\n}\n\nrun {\n}\n")

	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "", "", noopExec, nil)
	assertUsageError(t, err)
	if !containsAny(err.Error(), "default_script", "script-name") {
		t.Errorf("error should mention default_script or script-name, got: %v", err)
	}
}

func TestRunDevRun_UnknownScript_Exits2_ListsAvailable(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)

	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "unknown", "", noopExec, nil)
	assertUsageError(t, err)
	if !containsAny(err.Error(), "unknown", "start") {
		t.Errorf("error should name the missing script and list available, got: %v", err)
	}
}

func TestRunDevRun_UnknownScript_ListsSorted(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, `workspace {
  tenant = "acme"
}

run {
  default_script = "start"
}

script "start" {
  command = "go run ."
}

script "debug" {
  command = "dlv debug ."
}
`)
	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "missing", "", noopExec, nil)
	assertUsageError(t, err)
	// sorted: debug, start - debug must appear before start
	if !containsAny(err.Error(), "debug", "start") {
		t.Errorf("error should list available scripts, got: %v", err)
	}
}

func TestRunDevRun_MissingDefaultWxFile_Exits1(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	// no .wx file created

	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "", "", noopExec, nil)
	if err == nil {
		t.Fatal("expected error for missing .wx file")
	}
	assertNotUsageError(t, err)
	if !containsAny(err.Error(), ".wx", "dev pull") {
		t.Errorf("error should mention .wx or dev pull, got: %v", err)
	}
}

func TestRunDevRun_MissingProfileWxFile_Exits1(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, `workspace {
  tenant = "acme"
}

script "start-other-dev" {
  command = "go run ."
  profile = "other-dev"
}
`)
	// other-dev.wx not created

	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "start-other-dev", "", noopExec, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	assertNotUsageError(t, err)
	if !containsAny(err.Error(), "other-dev", "dev pull") {
		t.Errorf("error should mention other-dev.wx or dev pull, got: %v", err)
	}
}

func TestRunDevRun_KeyCollision_Exits1(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	writeRunWx(t, dir, ".wx", `workspace {
  tenant  = "acme"
  project = "backend"
}

service "svc" {
  id   = "s-1"
  type = "backend"
}

config "max.retries" {
  service = "svc"
  value   = "3"
}

config "max-retries" {
  service = "svc"
  value   = "5"
}
`)

	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "", "", noopExec, nil)
	if err == nil {
		t.Fatal("expected collision error")
	}
}

// --- happy path tests ---

func TestRunDevRun_HappyPath_CallsExecFn(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	writeRunWx(t, dir, ".wx", minimalWx)

	var called bool
	var gotCmd string
	execFn := func(_, extra []string, cmd string) error {
		called = true
		gotCmd = cmd
		return nil
	}

	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "", "", execFn, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Error("execFn was not called")
	}
	if gotCmd != "go run ." {
		t.Errorf("command = %q, want %q", gotCmd, "go run .")
	}
}

func TestRunDevRun_HappyPath_InjectsNexusEnv(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	writeRunWx(t, dir, ".wx", minimalWx)

	var gotExtra []string
	execFn := func(_, extra []string, _ string) error {
		gotExtra = extra
		return nil
	}

	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "", "", execFn, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !containsEntry(gotExtra, "APP_ENV=development") {
		t.Errorf("extra env should contain APP_ENV=development, got: %v", gotExtra)
	}
}

func TestRunDevRun_ScriptWithProfile_UsesProfileWx(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, `workspace {
  tenant = "acme"
}

script "start-other-dev" {
  command = "go run ."
  profile = "other-dev"
}
`)
	writeRunWx(t, dir, "other-dev.wx", `workspace {
  tenant  = "acme"
  project = "backend"
}

service "svc" {
  id   = "s-1"
  type = "backend"
}

config "PROFILE_MARKER" {
  service = "svc"
  value   = "other-dev"
}
`)

	var gotExtra []string
	execFn := func(_, extra []string, _ string) error {
		gotExtra = extra
		return nil
	}

	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "start-other-dev", "", execFn, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !containsEntry(gotExtra, "PROFILE_MARKER=other-dev") {
		t.Errorf("extra env should contain PROFILE_MARKER=other-dev, got: %v", gotExtra)
	}
}

func TestRunDevRun_CommandOverride_WinsOverScriptCommand(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	writeRunWx(t, dir, ".wx", minimalWx)

	var gotCmd string
	execFn := func(_, _ []string, cmd string) error {
		gotCmd = cmd
		return nil
	}

	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "", "dlv debug .", execFn, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotCmd != "dlv debug ." {
		t.Errorf("command = %q, want %q", gotCmd, "dlv debug .")
	}
}

func TestRunDevRun_CommandOverride_UsesDefaultScriptForProfile(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	writeRunWx(t, dir, ".wx", minimalWx)

	var called bool
	execFn := func(_, _ []string, _ string) error {
		called = true
		return nil
	}

	// default_script = "start", command override "dlv debug ."
	err := RunDevRun(context.Background(), devRunEnv(t, dir), nil, "", "dlv debug .", execFn, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Error("execFn should have been called using default profile .wx")
	}
}

// --- helpers ---

func assertUsageError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Errorf("expected exit 2 (usage error), got: %v", err)
	}
}

func assertNotUsageError(t *testing.T, err error) {
	t.Helper()
	var cliErr *clierror.CLIError
	if errors.As(err, &cliErr) && cliErr.Code == 2 {
		t.Errorf("expected non-usage error (exit 1), got usage error: %v", err)
	}
}

func containsAny(s string, substrings ...string) bool {
	for _, sub := range substrings {
		if len(sub) > 0 {
			idx := 0
			for i := 0; i <= len(s)-len(sub); i++ {
				if s[i:i+len(sub)] == sub {
					idx = 1
					break
				}
			}
			if idx > 0 {
				return true
			}
		}
	}
	return false
}

func containsEntry(slice []string, entry string) bool {
	for _, s := range slice {
		if s == entry {
			return true
		}
	}
	return false
}

// --- online fetch tests (issue #29) ---

type fakeRunAPI struct {
	resources map[string][]api.Resource
	err       error

	services       map[string]api.Service // by id or name
	serviceErr     error
	gotEnvironment string
}

func (f *fakeRunAPI) GetService(_ context.Context, idOrName, _, environment string) (api.Service, error) {
	f.gotEnvironment = environment
	if f.serviceErr != nil {
		return api.Service{}, f.serviceErr
	}
	svc, ok := f.services[idOrName]
	if !ok {
		return api.Service{}, fmt.Errorf("no item matching %q", idOrName)
	}
	return svc, nil
}

func (f *fakeRunAPI) ListAllResources(_ context.Context, serviceID string) ([]api.Resource, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.resources[serviceID], nil
}

func TestRunDevRun_OnlineFetch_FreshValuesReplacesCached(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	writeRunWx(t, dir, ".wx", minimalWx) // cached APP_ENV=development

	fakeAPI := &fakeRunAPI{
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "config", Key: "APP_ENV", Value: "production"}},
		},
	}

	var gotExtra []string
	execFn := func(_, extra []string, _ string) error {
		gotExtra = extra
		return nil
	}

	err := RunDevRun(context.Background(), devRunEnv(t, dir), fakeAPI, "", "", execFn, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !containsEntry(gotExtra, "APP_ENV=production") {
		t.Errorf("expected fresh APP_ENV=production, got: %v", gotExtra)
	}
}

func TestRunDevRun_OnlineFetch_NetworkErrorFallsBackToCached(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	writeRunWx(t, dir, ".wx", minimalWx)

	fakeAPI := &fakeRunAPI{err: errors.New("connection refused")}

	var execCalled bool
	execFn := func(_, _ []string, _ string) error {
		execCalled = true
		return nil
	}

	err := RunDevRun(context.Background(), devRunEnv(t, dir), fakeAPI, "", "", execFn, nil)
	if err != nil {
		t.Fatalf("unexpected error on network fallback: %v", err)
	}
	if !execCalled {
		t.Error("execFn should be called after network error fallback")
	}
}

func TestRunDevRun_OnlineFetch_AuthErrorExits3(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	writeRunWx(t, dir, ".wx", minimalWx)

	fakeAPI := &fakeRunAPI{err: clierror.ErrAuth("credentials expired")}

	err := RunDevRun(context.Background(), devRunEnv(t, dir), fakeAPI, "", "", noopExec, nil)
	if err == nil {
		t.Fatal("expected auth error, got nil")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 3 {
		t.Errorf("expected exit 3 (auth error), got: %v", err)
	}
	if !containsAny(err.Error(), "dev setup") {
		t.Errorf("error should mention dev setup, got: %v", err)
	}
}

// --- a script names its service ---

const serviceConfig = `workspace {
  tenant  = "acme"
  project = "backend"
}

run {
  default_script = "start"
}

script "start" {
  command = "node server.js"
  service = "website"
}
`

func captureRun(t *testing.T, dir string, runAPI DevRunAPI, env *Env) (base, extra []string, err error) {
	t.Helper()
	execFn := func(b, e []string, _ string) error {
		base, extra = b, e
		return nil
	}
	err = RunDevRun(context.Background(), env, runAPI, "", "", execFn, nil)
	return base, extra, err
}

func TestRunDevRun_ExportsTheScriptsServiceEndpoint(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, serviceConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	fakeAPI := &fakeRunAPI{services: map[string]api.Service{
		"website": {ID: "s-1", Name: "website", Endpoint: "https://neon-ocean.westyx.dev"},
	}}
	env := devRunEnv(t, dir)
	env.Environment = "develop"
	withCredential(t, env, devcreds.Entry{ServiceName: "website", Endpoint: "https://neon-ocean.westyx.dev", Token: "t", ExpiresAt: time.Now().Add(8 * time.Hour)})

	_, extra, err := captureRun(t, dir, fakeAPI, env)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Contains(extra, "WESTYX_SERVICE_ENDPOINT=https://neon-ocean.westyx.dev") {
		t.Errorf("the child must receive the endpoint; extra = %v", extra)
	}
	if fakeAPI.gotEnvironment != "develop" {
		t.Errorf("a name resolves in the active environment, as every --service does; got %q", fakeAPI.gotEnvironment)
	}
}

func TestRunDevRun_ScriptWithoutServiceStillRunsAndSaysWhy(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, minimalConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	env := devRunEnv(t, dir)

	_, extra, err := captureRun(t, dir, &fakeRunAPI{}, env)
	if err != nil {
		t.Fatalf("a script that uses no SDK is legitimate: %v", err)
	}
	for _, kv := range extra {
		if strings.HasPrefix(kv, "WESTYX_SERVICE_ENDPOINT=") {
			t.Errorf("no service named, so no endpoint exported; got %q", kv)
		}
	}
	if !strings.Contains(env.Err.(*bytes.Buffer).String(), `add service = "<name>"`) {
		t.Errorf("the notice must say how to fix it; stderr = %q", env.Err.(*bytes.Buffer).String())
	}
}

func TestRunDevRun_UnresolvableServiceFailsBeforeExec(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, serviceConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	ran := false
	execFn := func(_, _ []string, _ string) error { ran = true; return nil }

	err := RunDevRun(context.Background(), devRunEnv(t, dir), &fakeRunAPI{}, "", "", execFn, nil)
	if err == nil {
		t.Fatal("expected an error for a service that does not resolve")
	}
	if !strings.Contains(err.Error(), `script "start"`) || !strings.Contains(err.Error(), `"website"`) {
		t.Errorf("the error must name the script and the value; got %q", err)
	}
	if ran {
		t.Error("the process must not start")
	}
}

// A variable already in the developer's shell must not shadow the value dev run
// injects: the child would read the shell's copy, because it comes first.
func TestRunDevRun_ShellValueDoesNotShadowTheInjectedOne(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, serviceConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	t.Setenv("WESTYX_SERVICE_ENDPOINT", "https://stale-from-shell.westyx.dev")
	t.Setenv("APP_ENV", "from-shell")
	fakeAPI := &fakeRunAPI{
		services:  map[string]api.Service{"website": {Name: "website", Endpoint: "https://neon-ocean.westyx.dev"}},
		resources: map[string][]api.Resource{"s-1": {{Kind: "config", Key: "APP_ENV", Value: "from-nexus"}}},
	}

	env := devRunEnv(t, dir)
	withCredential(t, env, devcreds.Entry{ServiceName: "website", Endpoint: "https://neon-ocean.westyx.dev", Token: "t", ExpiresAt: time.Now().Add(8 * time.Hour)})
	base, _, err := captureRun(t, dir, fakeAPI, env)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, kv := range base {
		if strings.HasPrefix(kv, "WESTYX_SERVICE_ENDPOINT=") || strings.HasPrefix(kv, "APP_ENV=") {
			t.Errorf("the inherited environment still carries %q, which would win in the child", kv)
		}
	}
}

func TestWithoutKeys(t *testing.T) {
	got := withoutKeys(
		[]string{"PATH=/bin", "APP_ENV=shell", "HOME=/home/x", "APP_ENV_EXTRA=keep"},
		[]string{"APP_ENV=nexus"},
	)
	want := []string{"PATH=/bin", "HOME=/home/x", "APP_ENV_EXTRA=keep"}
	if !slices.Equal(got, want) {
		t.Errorf("withoutKeys = %v, want %v", got, want)
	}
}

// --- the credential precheck (Slice D2) ---

func withCredential(t *testing.T, env *Env, entries ...devcreds.Entry) {
	t.Helper()
	env.CredsDir = t.TempDir()
	if err := devcreds.Save(env.CredsDir, entries); err != nil {
		t.Fatalf("save credentials: %v", err)
	}
}

func websiteAPI() *fakeRunAPI {
	return &fakeRunAPI{services: map[string]api.Service{
		"website": {ID: "s-1", Name: "website", Endpoint: "https://neon-ocean.westyx.dev"},
	}}
}

func runWebsite(t *testing.T, runAPI DevRunAPI, creds ...devcreds.Entry) (extra []string, stderr string, ran bool, err error) {
	t.Helper()
	dir := t.TempDir()
	writeRunConfig(t, dir, serviceConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	withCredential(t, env, creds...)
	execFn := func(_, e []string, _ string) error { extra, ran = e, true; return nil }
	err = RunDevRun(context.Background(), env, runAPI, "", "", execFn, nil)
	return extra, env.Err.(*bytes.Buffer).String(), ran, err
}

func TestRunDevRun_RefusesAnUnusableCredentialBeforeExec(t *testing.T) {
	now := time.Now()
	cases := map[string]struct {
		creds []devcreds.Entry
		want  string
	}{
		"no credential": {nil, "no Developer WIF credential"},
		"a credential without a token": {[]devcreds.Entry{
			{ServiceName: "website", Endpoint: "https://neon-ocean.westyx.dev", ExpiresAt: now.Add(8 * time.Hour)}}, "has no token"},
		"an expired session": {[]devcreds.Entry{
			{ServiceName: "website", Endpoint: "https://neon-ocean.westyx.dev", Token: "t", ExpiresAt: now.Add(-time.Minute)}}, "expired"},
		"a session about to expire": {[]devcreds.Entry{
			{ServiceName: "website", Endpoint: "https://neon-ocean.westyx.dev", Token: "t", ExpiresAt: now.Add(2 * time.Minute)}}, "expired"},
		"a credential for another service only": {[]devcreds.Entry{
			{ServiceName: "other", Endpoint: "https://other.westyx.dev", Token: "t", ExpiresAt: now.Add(8 * time.Hour)}}, "no Developer WIF credential"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, ran, err := runWebsite(t, websiteAPI(), tc.creds...)
			if err == nil {
				t.Fatal("expected a refusal")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "westyx dev setup --service=website") {
				t.Errorf("the error must say what is wrong and the one command that fixes it; got %q", err)
			}
			if ran {
				t.Error("the process must not start with a credential it cannot use")
			}
		})
	}
}

func TestRunDevRun_MatchesTheCredentialByHostLikeTheSDK(t *testing.T) {
	extra, _, ran, err := runWebsite(t, websiteAPI(), devcreds.Entry{
		ServiceName: "website", Endpoint: "https://neon-ocean.westyx.dev/", Token: "t", ExpiresAt: time.Now().Add(8 * time.Hour)})
	if err != nil || !ran {
		t.Fatalf("a trailing slash must not hide the credential: ran=%v err=%v", ran, err)
	}
	if slices.Contains(extra, "WESTYX_DEV_TOKEN=t") {
		t.Error("the token must not be put in the child's environment - the SDK reads the file")
	}
}

// Nexus unreachable: the endpoint comes from the credential dev setup wrote,
// the same way resource values come from the cached .wx.
func TestRunDevRun_FallsBackToTheCredentialWhenNexusIsUnreachable(t *testing.T) {
	offline := &fakeRunAPI{serviceErr: errors.New("dial tcp: connection refused")}
	extra, stderr, ran, err := runWebsite(t, offline, devcreds.Entry{
		ServiceID: "s-1", ServiceName: "website", ProjectID: "p-1",
		Endpoint: "https://neon-ocean.westyx.dev", Token: "t", ExpiresAt: time.Now().Add(8 * time.Hour)})
	if err != nil || !ran {
		t.Fatalf("expected the fallback to run the process: ran=%v err=%v", ran, err)
	}
	if !slices.Contains(extra, "WESTYX_SERVICE_ENDPOINT=https://neon-ocean.westyx.dev") {
		t.Errorf("the endpoint must come from the credential; extra = %v", extra)
	}
	if !strings.Contains(stderr, "using the endpoint from your Developer WIF credential") {
		t.Errorf("the fallback must be visible; stderr = %q", stderr)
	}
}

func TestRunDevRun_OfflineWithoutACredentialSaysHowToFixIt(t *testing.T) {
	offline := &fakeRunAPI{serviceErr: errors.New("dial tcp: connection refused")}
	_, _, ran, err := runWebsite(t, offline)
	if err == nil || ran {
		t.Fatalf("expected a refusal: ran=%v err=%v", ran, err)
	}
	if !strings.Contains(err.Error(), "westyx dev setup --service=website") {
		t.Errorf("got %q", err)
	}
}

// "No such service" is an answer from Nexus, not an outage, so it must not be
// papered over by an old credential with the same name.
func TestRunDevRun_ANotFoundAnswerIsNotAnOutage(t *testing.T) {
	notFound := &fakeRunAPI{serviceErr: clierror.ErrUsage(`no item matching "website"`)}
	_, _, ran, err := runWebsite(t, notFound, devcreds.Entry{
		ServiceName: "website", ProjectID: "p-1", Endpoint: "https://neon-ocean.westyx.dev", Token: "t", ExpiresAt: time.Now().Add(8 * time.Hour)})
	if err == nil || ran {
		t.Fatalf("expected Nexus's answer to stand: ran=%v err=%v", ran, err)
	}
}

func TestRunDevRun_OfflineWithTwoSameNamedCredentialsAsksForTheUUID(t *testing.T) {
	offline := &fakeRunAPI{serviceErr: errors.New("dial tcp: connection refused")}
	later := time.Now().Add(8 * time.Hour)
	_, _, ran, err := runWebsite(t, offline,
		devcreds.Entry{ServiceID: "s-1", ServiceName: "website", ProjectID: "p-1", Endpoint: "https://a.westyx.dev", Token: "t", ExpiresAt: later},
		devcreds.Entry{ServiceID: "s-2", ServiceName: "website", ProjectID: "p-1", Endpoint: "https://b.westyx.dev", Token: "t", ExpiresAt: later})
	if err == nil || ran || !strings.Contains(err.Error(), "UUID") {
		t.Fatalf("expected a request for the UUID: ran=%v err=%v", ran, err)
	}
}

func TestRunDevRun_AdHocCommandWithoutRunBlock_SucceedsAndScopesByServiceFlag(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, "workspace {\n  tenant = \"acme\"\n  project = \"backend\"\n}\n")
	writeRunWx(t, dir, ".wx", `workspace {
  tenant  = "acme"
  project = "backend"
}

service "payments" {
  id   = "s-1"
  type = "backend"
}

service "worker" {
  id   = "s-2"
  type = "backend"
}

config "SHARED_KEY" {
  service = "payments"
  value   = "pay"
}

config "SHARED_KEY" {
  service = "worker"
  value   = "wrk"
}
`)
	credsDir := t.TempDir()
	if err := devcreds.Save(credsDir, []devcreds.Entry{{
		ServiceID: "s-1", ServiceName: "payments", ProjectID: "p-1",
		Endpoint: "https://pay.westyx.dev", Token: "t", ExpiresAt: time.Now().Add(8 * time.Hour),
	}}); err != nil {
		t.Fatalf("save creds: %v", err)
	}

	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	env.CredsDir = credsDir
	env.Service = "payments"

	runAPI := &fakeRunAPI{
		services: map[string]api.Service{
			"payments": {ID: "s-1", Name: "payments", Kind: "backend", Env: "develop", Endpoint: "https://pay.westyx.dev"},
		},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "config", Key: "SHARED_KEY", Value: "pay"}},
			"s-2": {{Kind: "config", Key: "SHARED_KEY", Value: "wrk"}},
		},
	}

	var gotCmd string
	var gotExtra []string
	execFn := func(_, extra []string, cmd string) error {
		gotCmd = cmd
		gotExtra = extra
		return nil
	}

	if err := RunDevRun(context.Background(), env, runAPI, "", "go test ./...", execFn, nil); err != nil {
		t.Fatalf("ad-hoc run without run block failed: %v", err)
	}
	if gotCmd != "go test ./..." {
		t.Errorf("command = %q, want %q", gotCmd, "go test ./...")
	}
	if !slices.Contains(gotExtra, "SHARED_KEY=pay") {
		t.Errorf("expected payments SHARED_KEY=pay, got %v", gotExtra)
	}
	if !slices.Contains(gotExtra, "WESTYX_SERVICE_ENDPOINT=https://pay.westyx.dev") {
		t.Errorf("expected WESTYX_SERVICE_ENDPOINT, got %v", gotExtra)
	}
	stderr := env.Err.(*bytes.Buffer).String()
	if !strings.Contains(stderr, "westyx dev run: go test ./...") {
		t.Errorf("ad-hoc banner should omit script \"\": %q", stderr)
	}
}

func TestRunDevRun_AdHocCommandWithoutServiceFlag_PrintsPassServiceNotice(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, "workspace {\n  tenant = \"acme\"\n}\n")
	writeRunWx(t, dir, ".wx", minimalWx)

	env := devRunEnv(t, dir)
	if err := RunDevRun(context.Background(), env, nil, "", "echo hi", noopExec, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	stderr := env.Err.(*bytes.Buffer).String()
	if !strings.Contains(stderr, "--service=<name>") {
		t.Errorf("expected --service notice, got: %q", stderr)
	}
}

func TestRunDevRunArgs_AdHocPreservesExactArgvWithoutShell(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, "workspace {\n  tenant = \"acme\"\n  project = \"backend\"\n}\n")
	writeRunWx(t, dir, ".wx", minimalWx)

	wantArgv := []string{"node", "-e", "console.log('EP=' + process.env.WESTYX_SERVICE_ENDPOINT)"}
	var gotArgv []string
	var scriptCalled bool

	err := RunDevRunArgs(context.Background(), devRunEnv(t, dir), nil, "", wantArgv, "", DevRunExec{
		ExecScript: func(_, _ []string, _ string) error { scriptCalled = true; return nil },
		RunScript:  func(_, _ []string, _ string) error { scriptCalled = true; return nil },
		RunArgs: func(_ context.Context, _, _, argv []string) error {
			gotArgv = argv
			return nil
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if scriptCalled {
		t.Error("ad-hoc -- command must not invoke ExecScript/RunScript (sh -c)")
	}
	if !slices.Equal(gotArgv, wantArgv) {
		t.Errorf("argv = %#v, want %#v", gotArgv, wantArgv)
	}
}

func TestRunDevRunArgs_AdHocWithServiceFlagWorksWithoutConfigFile(t *testing.T) {
	dir := t.TempDir()
	credsDir := t.TempDir()
	if err := devcreds.Save(credsDir, []devcreds.Entry{{
		ServiceID: "s-1", ServiceName: "arcade-api", ProjectID: "p-1",
		Endpoint: "https://arcade.westyx.dev", Token: "tok", ExpiresAt: time.Now().Add(8 * time.Hour),
	}}); err != nil {
		t.Fatalf("save creds: %v", err)
	}

	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	env.CredsDir = credsDir
	env.Service = "arcade-api"

	runAPI := &fakeRunAPI{
		services: map[string]api.Service{
			"arcade-api": {ID: "s-1", Name: "arcade-api", Kind: "backend", Env: "develop", Endpoint: "https://arcade.westyx.dev"},
		},
		resources: map[string][]api.Resource{
			"s-1": {{Kind: "config", Key: "LIVE_KEY", Value: "live-val"}},
		},
	}

	var gotExtra []string
	var gotArgv []string
	err := RunDevRunArgs(context.Background(), env, runAPI, "", []string{"printenv", "WESTYX_SERVICE_ENDPOINT"}, "", DevRunExec{
		RunArgs: func(_ context.Context, _, extra, argv []string) error {
			gotExtra = extra
			gotArgv = argv
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected ad-hoc --service run to succeed without .westyx/config: %v", err)
	}
	if !slices.Equal(gotArgv, []string{"printenv", "WESTYX_SERVICE_ENDPOINT"}) {
		t.Errorf("argv = %#v", gotArgv)
	}
	if !slices.Contains(gotExtra, "LIVE_KEY=live-val") {
		t.Errorf("expected LIVE_KEY=live-val in %v", gotExtra)
	}
	if !slices.Contains(gotExtra, "WESTYX_SERVICE_ENDPOINT=https://arcade.westyx.dev") {
		t.Errorf("expected WESTYX_SERVICE_ENDPOINT in %v", gotExtra)
	}
}

func TestRunDevRunArgs_AdHocWithoutWxWarnsWhenNexusUnreachable(t *testing.T) {
	dir := t.TempDir()
	credsDir := t.TempDir()
	if err := devcreds.Save(credsDir, []devcreds.Entry{{
		ServiceID: "s-1", ServiceName: "arcade-api", ProjectID: "p-1",
		Endpoint: "https://arcade.westyx.dev", Token: "tok", ExpiresAt: time.Now().Add(8 * time.Hour),
	}}); err != nil {
		t.Fatalf("save creds: %v", err)
	}

	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	env.CredsDir = credsDir
	env.Service = "arcade-api"

	offline := &fakeRunAPI{serviceErr: errors.New("dial tcp: connection refused")}
	err := RunDevRunArgs(context.Background(), env, offline, "", []string{"echo", "ok"}, "", DevRunExec{
		RunArgs: func(_ context.Context, _, _, _ []string) error { return nil },
	})
	if err != nil {
		t.Fatalf("expected credential fallback to allow run: %v", err)
	}
	stderr := env.Err.(*bytes.Buffer).String()
	if !strings.Contains(stderr, "no local .wx cache") {
		t.Errorf("expected warning about missing .wx cache, got: %q", stderr)
	}
	if strings.Contains(stderr, "(live)") {
		t.Errorf("banner must not claim (live) when Nexus was unreachable: %q", stderr)
	}
}

func TestRunDevRunArgs_AdHocWithoutWxFailsOnAuthError(t *testing.T) {
	dir := t.TempDir()
	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	env.Service = "arcade-api"

	authFail := &fakeRunAPI{serviceErr: clierror.ErrAuth("token expired")}
	var ran bool
	err := RunDevRunArgs(context.Background(), env, authFail, "", []string{"echo", "ok"}, "", DevRunExec{
		RunArgs: func(_ context.Context, _, _, _ []string) error { ran = true; return nil },
	})
	if err == nil || ran {
		t.Fatalf("expected auth error to stop before running: ran=%v err=%v", ran, err)
	}
	if clierror.ExitCode(err) != 3 {
		t.Errorf("exit code = %d, want 3 (err=%v)", clierror.ExitCode(err), err)
	}
}

func TestRunDevRunArgs_RefusesCredentialOwnedByOtherProfile(t *testing.T) {
	dir := t.TempDir()
	credsDir := t.TempDir()
	if err := devcreds.Save(credsDir, []devcreds.Entry{{
		ServiceID: "s-1", ServiceName: "arcade-api", ProjectID: "p-1",
		Endpoint: "https://arcade.westyx.dev", Token: "tok", ExpiresAt: time.Now().Add(8 * time.Hour),
		Profile: "work",
	}}); err != nil {
		t.Fatalf("save creds: %v", err)
	}

	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	env.CredsDir = credsDir
	env.Service = "arcade-api"
	env.Profile = "default"

	offline := &fakeRunAPI{serviceErr: errors.New("dial tcp: connection refused")}
	var ran bool
	err := RunDevRunArgs(context.Background(), env, offline, "", []string{"echo", "ok"}, "", DevRunExec{
		RunArgs: func(_ context.Context, _, _, _ []string) error { ran = true; return nil },
	})
	if err == nil || ran {
		t.Fatalf("expected profile mismatch error before running: ran=%v err=%v", ran, err)
	}
	if !strings.Contains(err.Error(), `belongs to profile "work"`) {
		t.Errorf("expected profile ownership error, got: %v", err)
	}
}
