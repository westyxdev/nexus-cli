package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

type frontendRun struct {
	execCalled, runCalled bool
	extra                 []string
	session               string // what the broker answered while the process ran
	brokerURL             string
	stderr                string
}

// runFrontend runs the "start" script for service "website" of the given kind in a project
// directory holding files, with a live credential for it.
func runFrontend(t *testing.T, kind, credentialKind string, files map[string]string) (frontendRun, error) {
	t.Helper()
	dir := t.TempDir()
	writeRunConfig(t, dir, serviceConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}
	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	withCredential(t, env, devcreds.Entry{ServiceID: "s-1", ServiceName: "website", ProjectID: "p-1",
		Endpoint: "https://neon-ocean.westyx.dev", Token: "session-token", ExpiresAt: time.Now().Add(8 * time.Hour), ServiceKind: credentialKind})
	runAPI := &fakeRunAPI{services: map[string]api.Service{
		"website": {ID: "s-1", Name: "website", Kind: kind, Endpoint: "https://neon-ocean.westyx.dev"},
	}}

	var got frontendRun
	execFn := func(_, extra []string, _ string) error {
		got.execCalled, got.extra = true, extra
		return nil
	}
	runFn := func(_, extra []string, _ string) error {
		got.runCalled, got.extra = true, extra
		got.brokerURL = envValue(extra, devBrokerEnv)
		if got.brokerURL != "" {
			resp, err := http.Get(got.brokerURL + "/__westyx/session")
			require.NoError(t, err)
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			got.session = string(body)
		}
		return nil
	}
	err := RunDevRun(context.Background(), env, runAPI, "", "", execFn, runFn)
	got.stderr = env.Err.(*bytes.Buffer).String()
	return got, err
}

func envValue(env []string, key string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

const viteWithProxy = "export default { server: { proxy: { '/__westyx': process.env.WESTYX_DEV_BROKER } } }\n"

func TestRunDevRun_FrontendRunsUnderTheBroker(t *testing.T) {
	got, err := runFrontend(t, "frontend", "", map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`, "vite.config.ts": viteWithProxy})
	require.NoError(t, err)

	assert.True(t, got.runCalled)
	assert.False(t, got.execCalled, "a frontend script is supervised, not exec'd")
	assert.True(t, strings.HasPrefix(got.brokerURL, "http://127.0.0.1:"))
	assert.Contains(t, got.session, `"token":"session-token"`)
	assert.Equal(t, "https://neon-ocean.westyx.dev", envValue(got.extra, serviceEndpointEnv))
	assert.Contains(t, got.stderr, "browser      /__westyx -> session broker ("+devBrokerEnv+")")
	assert.NotContains(t, got.stderr, got.brokerURL, "the broker URL carries its secret")
	assert.NotContains(t, got.stderr, "has no /__westyx proxy")

	_, err = http.Get(got.brokerURL + "/__westyx/session")
	assert.Error(t, err, "the broker is closed once the process ends")
}

func TestRunDevRun_BackendKeepsExec(t *testing.T) {
	got, err := runFrontend(t, "backend", "", map[string]string{"go.mod": "module x\n"})
	require.NoError(t, err)
	assert.True(t, got.execCalled)
	assert.False(t, got.runCalled)
	assert.Empty(t, envValue(got.extra, devBrokerEnv))
	assert.NotContains(t, got.stderr, "browser")
}

func TestRunDevRun_MobileStartsBrokerAndSetsEnv(t *testing.T) {
	got, err := runFrontend(t, "mobile", "", map[string]string{
		"package.json":    `{"scripts":{"start":"expo start"},"dependencies":{"expo":"~52.0.0"}}`,
		"metro.config.js": "module.exports = { server: { enhanceMiddleware: (m) => (req, res, next) => req.url?.startsWith('/__westyx') ? next() : m(req, res, next) } };\n",
	})
	require.NoError(t, err)
	assert.True(t, got.runCalled, "a mobile script is supervised under the session broker")
	assert.False(t, got.execCalled)
	assert.True(t, strings.HasPrefix(got.brokerURL, "http://127.0.0.1:"))
	assert.Contains(t, got.session, `"token":"session-token"`)
	assert.Equal(t, "https://neon-ocean.westyx.dev", envValue(got.extra, serviceEndpointEnv))
	assert.NotContains(t, got.stderr, got.brokerURL, "the broker URL carries its secret")
	assert.NotContains(t, got.stderr, "has no /__westyx proxy")
	for _, kv := range got.extra {
		assert.NotContains(t, kv, "wxp_")
		assert.NotContains(t, kv, "wxs_")
	}

	_, err = http.Get(got.brokerURL + "/__westyx/session")
	assert.Error(t, err, "the broker is closed once the process ends")
}

func TestRunDevRun_MobileKindFromCredentialStartsBroker(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, serviceConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"start":"react-native start"},"dependencies":{"react-native":"0.76.0"}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metro.config.js"), []byte("module.exports = {};\n"), 0o644))
	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	withCredential(t, env, devcreds.Entry{ServiceID: "s-1", ServiceName: "website", ProjectID: "p-1",
		Endpoint: "https://neon-ocean.westyx.dev", Token: "t", ExpiresAt: time.Now().Add(time.Hour), ServiceKind: "mobile"})
	ran := false
	var brokerURL string
	err := RunDevRun(context.Background(), env, &fakeRunAPI{serviceErr: errors.New("connection refused")}, "", "",
		func(_, _ []string, _ string) error {
			t.Error("mobile service must run under the session broker, not exec")
			return nil
		},
		func(_, extra []string, _ string) error {
			ran = true
			brokerURL = envValue(extra, devBrokerEnv)
			for _, kv := range extra {
				assert.NotContains(t, kv, "wxp_")
				assert.NotContains(t, kv, "wxs_")
			}
			return nil
		})
	require.NoError(t, err)
	assert.True(t, ran)
	assert.True(t, strings.HasPrefix(brokerURL, "http://127.0.0.1:"))
	assert.Contains(t, env.Err.(*bytes.Buffer).String(), "⚠ metro.config.js has no /__westyx proxy")
}

func TestRunDevRun_FrontendKindFromTheCredential(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, serviceConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	withCredential(t, env, devcreds.Entry{ServiceID: "s-1", ServiceName: "website", ProjectID: "p-1",
		Endpoint: "https://neon-ocean.westyx.dev", Token: "t", ExpiresAt: time.Now().Add(time.Hour), ServiceKind: "frontend"})
	ran := false
	err := RunDevRun(context.Background(), env, &fakeRunAPI{serviceErr: errors.New("connection refused")}, "", "",
		func(_, _ []string, _ string) error { t.Error("exec must not be used"); return nil },
		func(_, _ []string, _ string) error { ran = true; return nil })
	require.NoError(t, err)
	assert.True(t, ran)
}

func TestRunDevRun_UnknownKindWithAFrameworkIsFrontend(t *testing.T) {
	got, err := runFrontend(t, "", "", map[string]string{"package.json": `{"devDependencies":{"vite":"7"}}`, "vite.config.ts": viteWithProxy})
	require.NoError(t, err)
	assert.True(t, got.runCalled)
}

func TestRunDevRun_MissingProxyIsAWarning(t *testing.T) {
	tests := []struct {
		name    string
		kind    string
		files   map[string]string
		file    string
		subject string
	}{
		{"vite", "frontend", map[string]string{"package.json": `{}`, "vite.config.ts": "export default {}\n"}, "vite.config.ts", "the browser SDK"},
		{"next without config", "frontend", map[string]string{"package.json": `{"dependencies":{"next":"15"}}`}, "next.config.mjs", "the browser SDK"},
		{"angular without proxyConfig", "frontend", map[string]string{"package.json": `{}`, "angular.json": angularJSON}, "angular.json", "the browser SDK"},
		{"expo without metro config", "mobile", map[string]string{"package.json": `{"dependencies":{"expo":"~52.0.0"}}`}, "metro.config.js", "the React Native SDK"},
		{"react-native with metro.config.ts", "mobile", map[string]string{"package.json": `{"dependencies":{"react-native":"0.76.0"}}`, "metro.config.ts": "module.exports = {};\n"}, "metro.config.ts", "the React Native SDK"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := runFrontend(t, tt.kind, "", tt.files)
			require.NoError(t, err)
			assert.True(t, got.runCalled, "a warning never stops the run")
			assert.Contains(t, got.stderr, "⚠ "+tt.file+" has no /__westyx proxy - "+tt.subject+" cannot reach its session; run 'westyx dev setup'")
		})
	}
}

func TestRunDevRun_NativeMobileKeepsExecAndSkipsBroker(t *testing.T) {
	got, err := runFrontend(t, "mobile", "mobile", map[string]string{"Package.swift": "// swift-tools-version:5.9\n"})
	require.NoError(t, err)
	assert.True(t, got.execCalled)
	assert.False(t, got.runCalled)
	assert.Empty(t, envValue(got.extra, devBrokerEnv))
	assert.NotContains(t, got.stderr, "has no /__westyx proxy")
}

func TestRunDevRun_AngularProxyInPlaceIsQuiet(t *testing.T) {
	withProxy := strings.Replace(angularJSON, `"port": 4200`, `"port": 4200, "proxyConfig": "proxy.conf.mjs"`, 1)
	got, err := runFrontend(t, "frontend", "", map[string]string{"package.json": `{}`, "angular.json": withProxy, angularProxyFile: angularProxySource})
	require.NoError(t, err)
	assert.NotContains(t, got.stderr, "has no /__westyx proxy")
}

func TestRunDevRun_ChildExitPassesThrough(t *testing.T) {
	dir := t.TempDir()
	writeRunConfig(t, dir, serviceConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	env := devRunEnv(t, dir)
	env.ProjectID = "p-1"
	liveCredential(env, t, time.Now().Add(time.Hour))
	runAPI := &fakeRunAPI{services: map[string]api.Service{"website": {ID: "s-1", Name: "website", Kind: "frontend", Endpoint: "https://neon-ocean.westyx.dev"}}}
	want := errors.New("child failed")
	err := RunDevRun(context.Background(), env, runAPI, "", "", nil, func(_, _ []string, _ string) error { return want })
	assert.ErrorIs(t, err, want)
}

// --- a session that does not reach the script's environment ---

func runInEnvironment(t *testing.T, serviceEnv string, sessionEnvs []string, quiet bool) (stderr string, ran bool) {
	t.Helper()
	dir := t.TempDir()
	writeRunConfig(t, dir, serviceConfig)
	writeRunWx(t, dir, ".wx", minimalWx)
	env := devRunEnv(t, dir)
	env.ProjectID, env.Environment, env.Quiet = "p-1", serviceEnv, quiet
	withCredential(t, env, devcreds.Entry{ServiceID: "s-1", ServiceName: "website", ProjectID: "p-1",
		Endpoint: "https://neon-ocean.westyx.dev", Token: "t", ExpiresAt: time.Now().Add(8 * time.Hour), Environments: sessionEnvs})
	runAPI := &fakeRunAPI{services: map[string]api.Service{
		"website": {ID: "s-1", Name: "website", Env: serviceEnv, Endpoint: "https://neon-ocean.westyx.dev"},
	}}
	err := RunDevRun(context.Background(), env, runAPI, "", "", func(_, _ []string, _ string) error { ran = true; return nil }, nil)
	require.NoError(t, err)
	return env.Err.(*bytes.Buffer).String(), ran
}

func TestRunDevRun_WarnsWhenTheSessionDoesNotReachTheEnvironment(t *testing.T) {
	stderr, ran := runInEnvironment(t, "prod", []string{"develop", "dev-me"}, false)

	assert.True(t, ran, "a warning never stops the run")
	assert.Contains(t, stderr, `⚠ The Developer WIF session for website does not reach environment "prod" (it reaches develop, dev-me) - a Nexus SDK using it is refused; switch with 'westyx environment set <name>'`)
	assert.Contains(t, stderr, `auth         Developer WIF session - does not reach environment "prod"`)
	assert.NotContains(t, stderr, "valid until")
}

func TestRunDevRun_TheEnvironmentWarningSurvivesQuiet(t *testing.T) {
	stderr, _ := runInEnvironment(t, "prod", []string{"develop"}, true)
	assert.Contains(t, stderr, "does not reach environment")
}

func TestRunDevRun_ReachableOrUnknownEnvironmentIsQuiet(t *testing.T) {
	for name, envs := range map[string][]string{"reachable": {"develop"}, "older credential without a list": nil} {
		t.Run(name, func(t *testing.T) {
			stderr, _ := runInEnvironment(t, "develop", envs, false)
			assert.NotContains(t, stderr, "does not reach")
			assert.Contains(t, stderr, "auth         Developer WIF session, valid until")
		})
	}
}
