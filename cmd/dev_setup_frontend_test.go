package cmd

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

var frontendIssued = []devcreds.Entry{{ServiceName: "web", ServiceKind: "frontend"}}

const angularJSON = `{
  "$schema": "./node_modules/@angular/cli/lib/config/schema.json",
  "version": 1,
  "projects": {
    "web": {
      "projectType": "application",
      "architect": {
        "build": { "builder": "@angular/build:application" },
        "serve": {
          "builder": "@angular/build:dev-server",
          "options": { "port": 4200 }
        }
      }
    },
    "ui-kit": { "projectType": "library" }
  }
}
`

func frontendDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["package.json"] = `{"scripts":{"start":"ng serve"}}`
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}
	return dir
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return string(b)
}

func TestDevSetupFrontend_AngularIsWritten(t *testing.T) {
	dir := frontendDir(t, map[string]string{"angular.json": angularJSON})
	env := setupEnv(dir)

	actions, err := devSetupFrontend(env, frontendIssued)
	require.NoError(t, err)
	assert.Empty(t, actions)

	assert.Equal(t, angularProxySource, readFile(t, dir, angularProxyFile))
	got := readFile(t, dir, "angular.json")
	added := `,"proxyConfig":"proxy.conf.mjs"`
	assert.Equal(t, angularJSON, strings.Replace(got, added, "", 1), "only the proxyConfig key may change")
	assert.Contains(t, got, `"options": { "port": 4200 `+added+`}`)
	info, err := os.Stat(filepath.Join(dir, "angular.json"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o644), info.Mode().Perm())
	assert.Contains(t, env.Out.(*bytes.Buffer).String(), "✓ Angular dev server: proxyConfig -> proxy.conf.mjs")

	again, err := devSetupFrontend(env, frontendIssued)
	require.NoError(t, err)
	assert.Empty(t, again, "a second run finds the proxy in place")
}

func TestDevSetupFrontend_AngularTargetsKeyAndNoOptions(t *testing.T) {
	cfg := `{"projects":{"web":{"projectType":"application","targets":{"serve":{"builder":"x"}}}}}`
	dir := frontendDir(t, map[string]string{"angular.json": cfg})

	actions, err := devSetupFrontend(setupEnv(dir), frontendIssued)
	require.NoError(t, err)
	assert.Empty(t, actions)
	assert.Contains(t, readFile(t, dir, "angular.json"), `"serve":{"builder":"x","options":{"proxyConfig":"proxy.conf.mjs"}}`)
}

func TestDevSetupFrontend_AngularLeftUntouched(t *testing.T) {
	twoApps := strings.Replace(angularJSON, `"projectType": "library"`, `"projectType": "application"`, 1)
	withProxy := strings.Replace(angularJSON, `"port": 4200`, `"port": 4200, "proxyConfig": "src/proxy.json"`, 1)
	tests := []struct {
		name      string
		files     map[string]string
		wantFiles []string
		why       string
	}{
		{
			name:      "comments",
			files:     map[string]string{"angular.json": "// generated\n" + angularJSON},
			wantFiles: []string{angularProxyFile, "angular.json"},
			why:       "not plain JSON",
		},
		{
			name:      "two applications",
			files:     map[string]string{"angular.json": twoApps},
			wantFiles: []string{angularProxyFile, "angular.json"},
			why:       "2 application projects",
		},
		{
			name:      "existing proxyConfig",
			files:     map[string]string{"angular.json": withProxy, "src/proxy.json": "{}"},
			wantFiles: []string{"src/proxy.json"},
			why:       "already has a proxy configuration",
		},
		{
			name:      "existing proxy.conf.mjs",
			files:     map[string]string{"angular.json": angularJSON, angularProxyFile: "export default {};\n"},
			wantFiles: []string{angularProxyFile, "angular.json"},
			why:       "proxy.conf.mjs already exists",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.files["package.json"] = `{"scripts":{"start":"ng serve"}}`
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "src"), 0o755))
			for name, content := range tt.files {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
			}

			actions, err := devSetupFrontend(setupEnv(dir), frontendIssued)
			require.NoError(t, err)

			var files []string
			for _, a := range actions {
				files = append(files, a.File)
			}
			assert.Equal(t, tt.wantFiles, files)
			assert.Contains(t, actions[len(actions)-1].Why, tt.why)
			for name, content := range tt.files {
				assert.Equal(t, content, readFile(t, dir, name), "%s must be untouched", name)
			}
			if _, ok := tt.files[angularProxyFile]; !ok {
				_, err := os.Stat(filepath.Join(dir, angularProxyFile))
				assert.True(t, os.IsNotExist(err), "no proxy file may be created")
			}
		})
	}
}

func TestDevSetupFrontend_ViteAndNextArePrinted(t *testing.T) {
	tests := []struct {
		name, config string
		want         []string
	}{
		{"vite", "vite.config.ts", viteProxyLines},
		{"next", "next.config.mjs", nextProxyLines},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := frontendDir(t, map[string]string{tt.config: "export default {}\n"})
			actions, err := devSetupFrontend(setupEnv(dir), frontendIssued)
			require.NoError(t, err)
			require.Len(t, actions, 1)
			assert.Equal(t, tt.config, actions[0].File)
			assert.Equal(t, tt.want, actions[0].Lines)
		})
	}
}

func TestDevSetupFrontend_ConfigAlreadyProxiedIsQuiet(t *testing.T) {
	dir := frontendDir(t, map[string]string{"vite.config.ts": "proxy: { '/__westyx': x }\n"})
	actions, err := devSetupFrontend(setupEnv(dir), frontendIssued)
	require.NoError(t, err)
	assert.Empty(t, actions)
}

func TestDevSetupFrontend_UnknownFrameworkGetsTheGenericAction(t *testing.T) {
	dir := frontendDir(t, map[string]string{})
	actions, err := devSetupFrontend(setupEnv(dir), frontendIssued)
	require.NoError(t, err)
	require.Len(t, actions, 1)
	assert.Empty(t, actions[0].File)
	assert.Contains(t, actions[0].Why, "WESTYX_DEV_BROKER")
}

func TestDevSetupFrontend_BackendOnlyDoesNothing(t *testing.T) {
	dir := frontendDir(t, map[string]string{"angular.json": angularJSON})
	actions, err := devSetupFrontend(setupEnv(dir), []devcreds.Entry{{ServiceName: "api", ServiceKind: "backend"}})
	require.NoError(t, err)
	assert.Empty(t, actions)
	assert.Equal(t, angularJSON, readFile(t, dir, "angular.json"))
}

var goldenActions = []setupAction{{
	Title: "Add the Westyx dev proxy to vite.config.ts",
	File:  "vite.config.ts",
	Lines: []string{"a", "b"},
	Why:   "The browser SDK fetches its session from /__westyx.",
}}

const goldenPlain = `
!!! IMPORTANT - finish setup by hand

1. Add the Westyx dev proxy to vite.config.ts
   The browser SDK fetches its session from /__westyx.
   In vite.config.ts:
     a
     b
`

func TestPrintSetupActions(t *testing.T) {
	var plain bytes.Buffer
	printSetupActions(&plain, false, goldenActions)
	assert.Equal(t, goldenPlain, plain.String())
	assert.NotContains(t, plain.String(), "\x1b")

	var coloured bytes.Buffer
	printSetupActions(&coloured, true, goldenActions)
	assert.Equal(t, strings.Replace(goldenPlain, "!!! IMPORTANT - finish setup by hand", "\x1b[1;33m!!! IMPORTANT - finish setup by hand\x1b[0m", 1), coloured.String())

	var none bytes.Buffer
	printSetupActions(&none, true, nil)
	assert.Empty(t, none.String())
}

func TestWriteSetupActionsJSON(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, writeSetupActionsJSON(&out, goldenActions))
	assert.JSONEq(t, `{"actions":[{"title":"Add the Westyx dev proxy to vite.config.ts","file":"vite.config.ts","lines":["a","b"],"why":"The browser SDK fetches its session from /__westyx."}]}`, out.String())

	out.Reset()
	require.NoError(t, writeSetupActionsJSON(&out, nil))
	assert.JSONEq(t, `{"actions":[]}`, out.String())
}

// The whole setup: a frontend service's session records its kind, and the Angular proxy follows.
func TestRunDevSetup_FrontendServicePreparesTheDevServer(t *testing.T) {
	dir := frontendDir(t, map[string]string{"angular.json": angularJSON})
	writeRunConfig(t, dir, "workspace {\n  tenant  = \"t\"\n}\n\nscript \"dev\" {\n  command = \"npm start\"\n  service = \"web\"\n}\n")
	credsDir := t.TempDir()
	fake := &multiSetupAPI{services: map[string]api.Service{"web": {ID: "s-web", Name: "web", Kind: "frontend", Endpoint: "https://web.westyx.dev"}}}

	require.NoError(t, RunDevSetup(context.Background(), setupEnv(dir), fake, DevSetupOptions{CredsDir: credsDir, OIDCToken: tok("jwt")}))

	entries, err := devcreds.Load(credsDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "frontend", entries[0].ServiceKind)
	assert.Equal(t, angularProxySource, readFile(t, dir, angularProxyFile))
}

func TestRunDevSetup_JSONFormatEmitsTheActions(t *testing.T) {
	dir := frontendDir(t, map[string]string{"vite.config.ts": "export default {}\n"})
	writeRunConfig(t, dir, "workspace {\n  tenant  = \"t\"\n}\n\nscript \"dev\" {\n  command = \"npm run dev\"\n  service = \"web\"\n}\n")
	env := setupEnv(dir)
	env.Format = "json"
	fake := &multiSetupAPI{services: map[string]api.Service{"web": {ID: "s-web", Name: "web", Kind: "frontend", Endpoint: "https://web.westyx.dev"}}}

	require.NoError(t, RunDevSetup(context.Background(), env, fake, DevSetupOptions{CredsDir: t.TempDir(), OIDCToken: tok("jwt")}))

	out := env.Out.(*bytes.Buffer).String()
	assert.NotContains(t, out, setupActionsHeader)
	assert.Contains(t, out, `{"actions":[{"title":"Add the Westyx dev proxy to vite.config.ts","file":"vite.config.ts"`)
}

func TestDevSetupFrontend_MobilePrintsMetroProxySnippet(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies":{"expo":"~52.0.0","react-native":"0.76.0"}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metro.config.js"), []byte("module.exports = {};\n"), 0o644))

	actions, err := devSetupFrontend(setupEnv(dir), []devcreds.Entry{{ServiceName: "ios", ServiceKind: "mobile"}})
	require.NoError(t, err)
	require.Len(t, actions, 1)
	assert.Equal(t, "metro.config.js", actions[0].File)
	assert.Contains(t, actions[0].Why, "dev-server-only")
	assert.Contains(t, actions[0].Why, "WESTYX_DEV_ALLOW_LAN=1")
	joined := strings.Join(actions[0].Lines, "\n")
	assert.Contains(t, joined, "require('node:http')")
	assert.Contains(t, joined, "pipeline(up, res")
	assert.Contains(t, joined, "config.server = {")
}

func TestDevSetupFrontend_MobileMissingMetroConfigEmitsFullFile(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies":{"expo":"~52.0.0"}}`), 0o644))

	actions, err := devSetupFrontend(setupEnv(dir), []devcreds.Entry{{ServiceName: "ios", ServiceKind: "mobile"}})
	require.NoError(t, err)
	require.Len(t, actions, 1)
	assert.Equal(t, "metro.config.js", actions[0].File)
	assert.Contains(t, actions[0].Title, "Create metro.config.js")
	joined := strings.Join(actions[0].Lines, "\n")
	assert.Contains(t, joined, "expo/metro-config")
	assert.Contains(t, joined, "module.exports = config;")
}

func TestDevSetupFrontend_MobileESMConfigUsesImports(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module","dependencies":{"react-native":"0.76.0"}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metro.config.mjs"), []byte("export default {};\n"), 0o644))

	actions, err := devSetupFrontend(setupEnv(dir), []devcreds.Entry{{ServiceName: "ios", ServiceKind: "mobile"}})
	require.NoError(t, err)
	require.Len(t, actions, 1)
	assert.Equal(t, "metro.config.mjs", actions[0].File)
	joined := strings.Join(actions[0].Lines, "\n")
	assert.Contains(t, joined, "import http from 'node:http';")
	assert.NotContains(t, joined, "require(")
}

func TestDevSetupFrontend_MobileWithAngularOrNativeIsIgnored(t *testing.T) {
	t.Run("angular project", func(t *testing.T) {
		dir := frontendDir(t, map[string]string{"angular.json": angularJSON})
		actions, err := devSetupFrontend(setupEnv(dir), []devcreds.Entry{{ServiceName: "ios", ServiceKind: "mobile"}})
		require.NoError(t, err)
		assert.Empty(t, actions)
		assert.Equal(t, angularJSON, readFile(t, dir, "angular.json"))
		_, statErr := os.Stat(filepath.Join(dir, angularProxyFile))
		assert.True(t, os.IsNotExist(statErr))
	})
	t.Run("native swift project", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "Package.swift"), []byte("// swift\n"), 0o644))
		actions, err := devSetupFrontend(setupEnv(dir), []devcreds.Entry{{ServiceName: "ios", ServiceKind: "mobile"}})
		require.NoError(t, err)
		assert.Empty(t, actions)
	})
}

func TestDevSetupFrontend_MetroSnippetRuntimeBehavior(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module","dependencies":{"react-native":"0.76.0"}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metro.config.mjs"), []byte("export default {};\n"), 0o644))
	actions, err := devSetupFrontend(setupEnv(dir), []devcreds.Entry{{ServiceName: "ios", ServiceKind: "mobile"}})
	require.NoError(t, err)
	require.Len(t, actions, 1)

	snippet := strings.Join(actions[0].Lines, "\n")
	harness := strings.Replace(snippet, "config.server = {", "const config = {}; config.server = {", 1) + `
import assert from 'node:assert/strict';
let upstreamClosed = false;
let upstreamDropRes;
const broker = http.createServer((req, res) => {
  assert.ok(req.url.startsWith('/secret/__westyx/'), 'secret prefix preserved: ' + req.url);
  if (req.url.endsWith('/session')) {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ ok: true }));
    return;
  }
  if (req.url.endsWith('/stream')) {
    res.writeHead(200, { 'Content-Type': 'text/event-stream' });
    res.write('data: hi\n\n');
    req.on('close', () => { upstreamClosed = true; });
    return;
  }
  if (req.url.endsWith('/drop')) {
    res.writeHead(200, { 'Content-Type': 'text/plain' });
    res.write('partial');
    upstreamDropRes = res;
    setTimeout(() => res.destroy(), 30);
    return;
  }
  res.writeHead(404); res.end();
});
await new Promise((r) => broker.listen(0, '127.0.0.1', r));
process.env.WESTYX_DEV_BROKER = 'http://127.0.0.1:' + broker.address().port + '/secret';
const mw = config.server.enhanceMiddleware((_req, res) => { res.statusCode = 204; res.end(); });
const server = http.createServer((req, res) => mw(req, res, () => {}));
await new Promise((r) => server.listen(0, '127.0.0.1', r));
const port = server.address().port;

const req = (path, headers = {}) => new Promise((resolve, reject) => {
  const r = http.request({ host: '127.0.0.1', port, path, headers }, (res) => {
    let body = '';
    res.on('data', (c) => { body += c; });
    res.on('end', () => resolve({ status: res.statusCode, body }));
    res.on('error', reject);
  });
  r.on('error', reject);
  r.end();
});

// 1. Valid loopback request forwards with secret path.
const ok = await req('/__westyx/session');
assert.equal(ok.status, 200);
assert.equal(ok.body, '{"ok":true}');

// 2. Unexpected Host (DNS rebinding) rejected.
const badHost = await req('/__westyx/session', { Host: 'evil.example.com' });
assert.equal(badHost.status, 403);

// 3. Cross-origin Origin rejected.
const badOrigin = await req('/__westyx/session', { Origin: 'https://evil.example.com' });
assert.equal(badOrigin.status, 403);

// 4. Client disconnect destroys upstream stream.
await new Promise((resolve) => {
  const r = http.request({ host: '127.0.0.1', port, path: '/__westyx/stream' }, (res) => {
    res.once('data', () => { r.destroy(); setTimeout(resolve, 100); });
  });
  r.end();
});
assert.equal(upstreamClosed, true, 'upstream stream must close on client disconnect');

// 5. Upstream abort destroys client response instead of hanging.
await assert.rejects(() => req('/__westyx/drop'));

// 6. Remote non-local IP rejected directly via unit invocation (including 10.0.2.2 as remote).
for (const remoteAddress of ['203.0.113.9', '10.0.2.2']) {
  let deniedStatus = 0;
  mw({ url: '/__westyx/session', headers: { host: '127.0.0.1:' + port }, socket: { remoteAddress } },
     { statusCode: 0, end() { deniedStatus = this.statusCode; } }, () => {});
  assert.equal(deniedStatus, 403, 'must deny remote ' + remoteAddress);
}

// 7. With WESTYX_DEV_ALLOW_LAN=1, public remote IP and public Host are still rejected.
process.env.WESTYX_DEV_ALLOW_LAN = '1';
for (const tc of [
  { remoteAddress: '203.0.113.9', host: '192.168.1.10:8081' },
  { remoteAddress: '192.168.1.50', host: 'evil.example.com' },
]) {
  let deniedStatus = 0;
  mw({ url: '/__westyx/session', headers: { host: tc.host }, socket: { remoteAddress: tc.remoteAddress } },
     { statusCode: 0, end() { deniedStatus = this.statusCode; } }, () => {});
  assert.equal(deniedStatus, 403, 'must deny ' + JSON.stringify(tc));
}
delete process.env.WESTYX_DEV_ALLOW_LAN;

server.close();
broker.close();
`
	mjsPath := filepath.Join(dir, "test-metro.mjs")
	require.NoError(t, os.WriteFile(mjsPath, []byte(harness), 0o600))
	cmd := exec.Command(nodePath, mjsPath)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "node harness failed:\n%s", string(out))
}

func TestDevSetupFrontend_MobileTSConfigMatchesStyle(t *testing.T) {
	t.Run("commonjs ts", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies":{"react-native":"0.76.0"}}`), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "metro.config.ts"), []byte("const x = require('@react-native/metro-config');\nmodule.exports = x;\n"), 0o644))
		actions, err := devSetupFrontend(setupEnv(dir), []devcreds.Entry{{ServiceName: "ios", ServiceKind: "mobile"}})
		require.NoError(t, err)
		require.Len(t, actions, 1)
		joined := strings.Join(actions[0].Lines, "\n")
		assert.Contains(t, joined, "require('node:http')")
		assert.NotContains(t, joined, "import http from")
	})
	t.Run("esm ts", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies":{"react-native":"0.76.0"}}`), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "metro.config.ts"), []byte("import { getDefaultConfig } from '@react-native/metro-config';\nexport default getDefaultConfig(__dirname);\n"), 0o644))
		actions, err := devSetupFrontend(setupEnv(dir), []devcreds.Entry{{ServiceName: "ios", ServiceKind: "mobile"}})
		require.NoError(t, err)
		require.Len(t, actions, 1)
		joined := strings.Join(actions[0].Lines, "\n")
		assert.Contains(t, joined, "import http from 'node:http';")
		assert.NotContains(t, joined, "require(")
	})
}

func TestDevSetupFrontend_MobileWithExistingMetroProxyIsQuiet(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies":{"react-native":"0.76.0"}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metro.config.js"), []byte("// proxies /__westyx\n"), 0o644))

	actions, err := devSetupFrontend(setupEnv(dir), []devcreds.Entry{{ServiceName: "ios", ServiceKind: "mobile"}})
	require.NoError(t, err)
	assert.Empty(t, actions)
}

func TestRunDevSetup_MobileServiceRecordsKindAndEmitsMetroAction(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"start":"expo start"},"dependencies":{"expo":"~52.0.0"}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metro.config.js"), []byte("module.exports = {};\n"), 0o644))
	writeRunConfig(t, dir, "workspace {\n  tenant  = \"t\"\n}\n\nscript \"dev\" {\n  command = \"npm start\"\n  service = \"ios\"\n}\n")
	credsDir := t.TempDir()
	env := setupEnv(dir)
	env.Format = "json"
	fake := &multiSetupAPI{services: map[string]api.Service{"ios": {ID: "s-mob", Name: "ios", Kind: "mobile", Endpoint: "https://ios.westyx.dev"}}}

	require.NoError(t, RunDevSetup(context.Background(), env, fake, DevSetupOptions{CredsDir: credsDir, OIDCToken: tok("jwt")}))

	entries, err := devcreds.Load(credsDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "mobile", entries[0].ServiceKind)
	out := env.Out.(*bytes.Buffer).String()
	assert.Contains(t, out, `"file":"metro.config.js"`)
	assert.Contains(t, out, `enhanceMiddleware`)
}
