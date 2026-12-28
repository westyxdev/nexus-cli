package cmd

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
	"github.com/westyxdev/nexus-cli/internal/projectdetect"
)

// proxyMarker is the path every dev-server proxy forwards; a config containing it is already set up.
const proxyMarker = "/__westyx"

const (
	angularProxyFile  = "proxy.conf.mjs"
	angularConfigFile = "angular.json"
	angularProxyEntry = "'/__westyx': { target: process.env.WESTYX_DEV_BROKER },"
	addProxyTitle     = "Add the Westyx dev proxy to "
)

const angularProxySource = `// Written by 'westyx dev setup': forwards /__westyx to the session broker 'westyx dev run' starts.
export default process.env.WESTYX_DEV_BROKER
  ? { '/__westyx': { target: process.env.WESTYX_DEV_BROKER } }
  : {};
`

var viteProxyLines = []string{
	"server: {",
	"  proxy: process.env.WESTYX_DEV_BROKER",
	"    ? { '/__westyx': process.env.WESTYX_DEV_BROKER }",
	"    : undefined,",
	"},",
}

var nextProxyLines = []string{
	"async rewrites() {",
	"  return process.env.WESTYX_DEV_BROKER",
	"    ? [{ source: '/__westyx/:path*', destination: `${process.env.WESTYX_DEV_BROKER}/__westyx/:path*` }]",
	"    : [];",
	"},",
}

const proxyWhy = "The browser SDK fetches its developer session from /__westyx on its own origin; only the dev server forwards it, so a production build never reaches a session."
const metroProxyWhy = "The React Native SDK fetches its developer session from /__westyx on the Metro dev server; only the dev server forwards it (dev-server-only, never in production builds). By default only loopback and local-interface callers with an expected Host/Origin are allowed; set WESTYX_DEV_ALLOW_LAN=1 only on a trusted LAN to let a physical device reach the dev broker (private/local callers and hosts only)."

func isESMConfig(dir, file string) bool {
	if strings.HasSuffix(file, ".mjs") {
		return true
	}
	if strings.HasSuffix(file, ".cjs") {
		return false
	}
	if strings.HasSuffix(file, ".ts") {
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err == nil {
			src := string(raw)
			if strings.Contains(src, "module.exports") || strings.Contains(src, "require(") {
				return false
			}
			if strings.Contains(src, "export default") || strings.Contains(src, "import ") {
				return true
			}
		}
		return true
	}
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return false
	}
	var pkg struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(raw, &pkg) == nil && pkg.Type == "module"
}

func metroMiddlewareLines(esm bool) []string {
	var lines []string
	if esm {
		lines = append(lines,
			"import http from 'node:http';",
			"import os from 'node:os';",
			"import { pipeline } from 'node:stream';",
		)
	} else {
		lines = append(lines,
			"const http = require('node:http');",
			"const os = require('node:os');",
			"const { pipeline } = require('node:stream');",
		)
	}
	return append(lines,
		"// Dev-server-only middleware (never runs in production builds); uses Node built-ins only.",
		"const westyxLocalAddrs = () => {",
		"  const addrs = new Set(['127.0.0.1', '::1']);",
		"  for (const list of Object.values(os.networkInterfaces())) {",
		"    for (const iface of list ?? []) addrs.add(iface.address.toLowerCase());",
		"  }",
		"  return addrs;",
		"};",
		"const westyxLocalHosts = () => {",
		"  const hosts = westyxLocalAddrs();",
		"  hosts.add('localhost'); hosts.add('10.0.2.2');",
		"  return hosts;",
		"};",
		"const westyxIsPrivateAddr = (addr) => {",
		"  const parts = addr.split('.');",
		"  if (parts.length === 4 && parts.every((p) => /^(?:0|[1-9]\\d{0,2})$/.test(p) && Number(p) <= 255)) {",
		"    const [a, b] = parts.map(Number);",
		"    return a === 10 || (a === 192 && b === 168) || (a === 172 && b >= 16 && b <= 31);",
		"  }",
		"  return /^(fe80:|fc|fd)/.test(addr);",
		"};",
		"const westyxNormAddr = (addr) => (addr ?? '').toLowerCase().replace(/^::ffff:/, '');",
		"const westyxParseHost = (h) => {",
		"  try { return new URL(`http://${h}`).hostname.toLowerCase().replace(/^\\[|\\]$/g, ''); } catch { return ''; }",
		"};",
		"const westyxIsLoopbackOrigin = (origin) => {",
		"  try {",
		"    const u = new URL(origin);",
		"    if (u.protocol !== 'http:' && u.protocol !== 'https:') return false;",
		"    const h = u.hostname.toLowerCase().replace(/^\\[|\\]$/g, '');",
		"    return h === 'localhost' || h === '127.0.0.1' || h === '::1';",
		"  } catch { return false; }",
		"};",
		"config.server = {",
		"  ...config.server,",
		"  enhanceMiddleware: (middleware) => (req, res, next) => {",
		"    const broker = process.env.WESTYX_DEV_BROKER;",
		"    if (!broker || !req.url?.startsWith('/__westyx/')) return middleware(req, res, next);",
		"    const allowLan = process.env.WESTYX_DEV_ALLOW_LAN === '1';",
		"    const localAddrs = westyxLocalAddrs();",
		"    const localHosts = westyxLocalHosts();",
		"    const remote = westyxNormAddr(req.socket?.remoteAddress);",
		"    const reqHost = westyxParseHost(req.headers.host ?? '');",
		"    const origin = req.headers.origin;",
		"    const remoteOk = localAddrs.has(remote) || (allowLan && westyxIsPrivateAddr(remote));",
		"    const hostOk = localHosts.has(reqHost) || (allowLan && (westyxIsPrivateAddr(reqHost) || reqHost.endsWith('.local')));",
		"    if (!remoteOk || !hostOk || (origin && !westyxIsLoopbackOrigin(origin))) {",
		"      res.statusCode = 403; res.end('forbidden'); return;",
		"    }",
		"    const base = broker.replace(/\\/+$/, '');",
		"    const target = new URL(base + req.url);",
		"    const proxy = http.request(target, { method: req.method, headers: { ...req.headers, host: target.host } }, (up) => {",
		"      res.writeHead(up.statusCode ?? 502, up.headers);",
		"      pipeline(up, res, () => {});",
		"    });",
		"    res.on('close', () => { if (!res.writableEnded) proxy.destroy(); });",
		"    proxy.on('error', () => {",
		"      if (res.headersSent) { res.destroy(); return; }",
		"      res.statusCode = 502; res.end();",
		"    });",
		"    req.on('error', () => proxy.destroy());",
		"    req.pipe(proxy);",
		"  },",
		"};",
	)
}

func metroProxyAction(dir string, fw projectdetect.Framework, cfgFile string) []setupAction {
	file := cmp.Or(cfgFile, "metro.config.js")
	if fileContains(filepath.Join(dir, file), proxyMarker) {
		return nil
	}
	esm := isESMConfig(dir, file)
	_, statErr := os.Stat(filepath.Join(dir, file))
	fileMissing := errors.Is(statErr, fs.ErrNotExist)
	var lines []string
	title := addProxyTitle + file
	where := "before exporting your Metro config object"
	if fileMissing {
		title = "Create " + file + " with the Westyx dev proxy"
		where = "as a new file (no metro.config file was found)"
		pkg := "@react-native/metro-config"
		if fw == projectdetect.FrameworkExpo {
			pkg = "expo/metro-config"
		}
		if esm {
			lines = append(lines, "import { getDefaultConfig } from '"+pkg+"';", "const config = getDefaultConfig(import.meta.dirname);")
		} else {
			lines = append(lines, "const { getDefaultConfig } = require('"+pkg+"');", "const config = getDefaultConfig(__dirname);")
		}
		lines = append(lines, metroMiddlewareLines(esm)...)
		if esm {
			lines = append(lines, "export default config;")
		} else {
			lines = append(lines, "module.exports = config;")
		}
	} else {
		lines = metroMiddlewareLines(esm)
	}
	return []setupAction{{
		Title: title,
		File:  file,
		Lines: lines,
		Why:   "Add it " + where + ". " + metroProxyWhy,
	}}
}

// devSetupFrontend prepares the project's dev server when a frontend or JS mobile service's session was issued.
func devSetupFrontend(env *Env, issued []devcreds.Entry) ([]setupAction, error) {
	if env.CWD == "" {
		return nil, nil
	}
	hasFrontend := anyKind(issued, "frontend")
	hasMobile := anyKind(issued, "mobile")
	if !hasFrontend && !hasMobile {
		return nil, nil
	}
	kind := ""
	if hasFrontend && !hasMobile {
		kind = "frontend"
	} else if hasMobile && !hasFrontend {
		kind = "mobile"
	}
	project, err := projectdetect.DetectForKind(env.CWD, kind)
	if err != nil {
		return nil, err
	}
	if !hasFrontend && !isMobileFramework(project.Framework) {
		return nil, nil
	}
	switch project.Framework {
	case projectdetect.FrameworkAngular:
		return angularProxy(env)
	case projectdetect.FrameworkVite:
		return configAction(env.CWD, project.FrameworkConfig, "vite.config.ts", "inside defineConfig({ ... })", viteProxyLines), nil
	case projectdetect.FrameworkNext:
		return configAction(env.CWD, project.FrameworkConfig, "next.config.mjs", "inside the exported nextConfig object", nextProxyLines), nil
	case projectdetect.FrameworkExpo, projectdetect.FrameworkReactNative:
		return metroProxyAction(env.CWD, project.Framework, project.FrameworkConfig), nil
	default:
		return []setupAction{{
			Title: "Proxy /__westyx in your dev server",
			Why:   "No supported framework was recognised. Forward the path /__westyx to the URL in WESTYX_DEV_BROKER, which 'westyx dev run' sets; " + proxyWhy,
		}}, nil
	}
}

func anyKind(issued []devcreds.Entry, kind string) bool {
	for _, e := range issued {
		if e.ServiceKind == kind {
			return true
		}
	}
	return false
}

// configAction asks for the proxy lines in a code config file, unless the file already has them.
func configAction(dir, file, fallback, where string, lines []string) []setupAction {
	if file == "" {
		file = fallback
	}
	if fileContains(filepath.Join(dir, file), proxyMarker) {
		return nil
	}
	return []setupAction{{
		Title: addProxyTitle + file,
		File:  file,
		Lines: lines,
		Why:   "Add it " + where + ". " + proxyWhy,
	}}
}

func fileContains(path, s string) bool {
	b, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(b), s)
}

// angularServe locates the one application's serve target in angular.json.
type angularServe struct {
	path        string // gjson/sjson path of the serve target
	proxyConfig string
}

// angularProxy writes proxy.conf.mjs and sets proxyConfig when that cannot clobber anything;
// otherwise it returns what the person has to add.
func angularProxy(env *Env) ([]setupAction, error) {
	jsonPath := filepath.Join(env.CWD, angularConfigFile)
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		return nil, err
	}
	serve, reason := findAngularServe(raw)
	if reason == "" && serve.proxyConfig != "" {
		if fileContains(filepath.Join(env.CWD, serve.proxyConfig), proxyMarker) {
			return nil, nil
		}
		return []setupAction{{
			Title: addProxyTitle + serve.proxyConfig,
			File:  serve.proxyConfig,
			Lines: []string{angularProxyEntry},
			Why:   "angular.json already has a proxy configuration, so it was left as it is; add the entry to it, only when WESTYX_DEV_BROKER is set. " + proxyWhy,
		}}, nil
	}
	proxyPath := filepath.Join(env.CWD, angularProxyFile)
	_, statErr := os.Stat(proxyPath)
	proxyExists := statErr == nil
	if reason == "" && proxyExists {
		reason = angularProxyFile + " already exists"
	}
	if reason != "" {
		return angularByHand(reason, proxyExists, fileContains(proxyPath, proxyMarker)), nil
	}
	if err := writeAngularProxy(jsonPath, proxyPath, raw, serve.path); err != nil {
		return nil, err
	}
	fmt.Fprintf(env.Out, "✓ Angular dev server: proxyConfig -> %s\n", angularProxyFile)
	return nil, nil
}

// findAngularServe returns the serve target, or why angular.json is not edited.
func findAngularServe(raw []byte) (angularServe, string) {
	if !gjson.ValidBytes(raw) {
		return angularServe{}, "angular.json is not plain JSON (comments?), so it was not edited"
	}
	var apps []string
	gjson.GetBytes(raw, "projects").ForEach(func(name, project gjson.Result) bool {
		if project.Get("projectType").String() == "application" {
			apps = append(apps, name.String())
		}
		return true
	})
	if len(apps) != 1 {
		return angularServe{}, fmt.Sprintf("angular.json has %d application projects, so the one to serve is not known", len(apps))
	}
	project := "projects." + escapeJSONPath(apps[0])
	for _, key := range []string{"architect", "targets"} {
		path := project + "." + key + ".serve"
		if serve := gjson.GetBytes(raw, path); serve.IsObject() {
			return angularServe{path: path, proxyConfig: serve.Get("options.proxyConfig").String()}, ""
		}
	}
	return angularServe{}, "angular.json has no serve target for " + apps[0]
}

func escapeJSONPath(key string) string {
	var b strings.Builder
	for _, r := range key {
		if strings.ContainsRune(`.*?|#@\!=<>%`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// writeAngularProxy creates the proxy file first, so angular.json never points at a missing file.
func writeAngularProxy(jsonPath, proxyPath string, raw []byte, servePath string) error {
	f, err := os.OpenFile(proxyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(angularProxySource)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = setAngularProxyConfig(jsonPath, raw, servePath)
	}
	if werr != nil {
		_ = os.Remove(proxyPath)
	}
	return werr
}

func setAngularProxyConfig(jsonPath string, raw []byte, servePath string) error {
	updated, err := sjson.SetBytes(raw, servePath+".options.proxyConfig", angularProxyFile)
	if err != nil {
		return err
	}
	info, err := os.Stat(jsonPath)
	if err != nil {
		return err
	}
	return writeFileAtomic(jsonPath, updated, info.Mode().Perm())
}

func angularByHand(reason string, proxyExists, proxied bool) []setupAction {
	var actions []setupAction
	switch {
	case !proxyExists:
		actions = append(actions, setupAction{
			Title: "Create " + angularProxyFile,
			File:  angularProxyFile,
			Lines: strings.Split(strings.TrimSuffix(angularProxySource, "\n"), "\n"),
			Why:   proxyWhy,
		})
	case !proxied:
		actions = append(actions, setupAction{
			Title: addProxyTitle + angularProxyFile,
			File:  angularProxyFile,
			Lines: []string{angularProxyEntry},
			Why:   "Add the entry only when WESTYX_DEV_BROKER is set. " + proxyWhy,
		})
	}
	return append(actions, setupAction{
		Title: "Point ng serve at " + angularProxyFile,
		File:  angularConfigFile,
		Lines: []string{`"proxyConfig": "` + angularProxyFile + `"`},
		Why:   "Add it to the serve target's options: " + reason + ".",
	})
}

// writeFileAtomic replaces path through a temporary file in the same directory.
func writeFileAtomic(path string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".westyx-*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), perm)
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return errors.Join(fmt.Errorf("write %s", filepath.Base(path)), werr)
	}
	return nil
}
