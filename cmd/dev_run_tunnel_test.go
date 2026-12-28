package cmd

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
	"github.com/westyxdev/wxnet/pkg/proto"
)

type fakeDevRunServiceAPI struct {
	svc api.Service
}

func (f fakeDevRunServiceAPI) ListServices(context.Context, string, string) ([]api.Service, error) {
	return []api.Service{f.svc}, nil
}

func (f fakeDevRunServiceAPI) ListResources(context.Context, string, string) ([]api.Resource, error) {
	return nil, nil
}

func (f fakeDevRunServiceAPI) ListAllResources(context.Context, string) ([]api.Resource, error) {
	return nil, nil
}

func (f fakeDevRunServiceAPI) GetService(context.Context, string, string, string) (api.Service, error) {
	return f.svc, nil
}

func TestDevRun_BackendWithHubURL_StartsEphemeralProxyAndUsesSupervisedRun(t *testing.T) {
	caCert, caKey, caPEM := makeTestCA(t)
	dir := t.TempDir()
	hubCAFile := filepath.Join(dir, "hub-ca.pem")
	nexusCAFile := filepath.Join(dir, "nexus-ca.pem")
	if err := os.WriteFile(hubCAFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nexusCAFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)

	backendCert := makeTestServerCert(t, caCert, caKey, "pay.nexus.internal")
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "shutdown-ok")
	}))
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{backendCert}, MinVersion: tls.VersionTLS13}
	backend.StartTLS()
	defer backend.Close()

	hub := startMockDataHub(t, caCert, caKey, backend.Listener.Addr().String(), func(req proto.StreamOpenRequest) bool {
		return req.TargetHost == "pay.nexus.internal" && req.Channel == proto.ChannelData
	})
	defer hub.Close()

	cwd := filepath.Join(dir, "app")
	writeRunConfig(t, cwd, `workspace {
  tenant  = "acme"
  project = "backend"
}

run {
  default_script = "start"
}

script "start" {
  command = "go run ."
  service = "payments"
}
`)
	writeRunWx(t, cwd, ".wx", minimalWx)
	credsDir := filepath.Join(dir, "creds")
	if err := devcreds.Save(credsDir, []devcreds.Entry{{
		ServiceName: "payments",
		Endpoint:    "https://pay.nexus.internal",
		Token:       "dev-tok",
		ExpiresAt:   time.Now().Add(time.Hour),
		ServiceKind: "backend",
	}}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	env := &Env{
		CWD:        cwd,
		CredsDir:   credsDir,
		HubURL:     hub.URL,
		HubCACert:  hubCAFile,
		CACertFile: nexusCAFile,
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		TicketMinter: func(_ context.Context) (string, error) {
			return "ticket-dev-run", nil
		},
	}

	var execCalled, runCalled bool
	err := RunDevRun(ctx, env, fakeDevRunServiceAPI{
		svc: api.Service{ID: "s-1", Name: "payments", Endpoint: "https://pay.nexus.internal", Kind: "backend"},
	}, "", "",
		func(_, _ []string, _ string) error {
			execCalled = true
			return nil
		},
		func(_, extra []string, _ string) error {
			runCalled = true
			envMap := make(map[string]string, len(extra))
			for _, kv := range extra {
				k, v, _ := strings.Cut(kv, "=")
				envMap[k] = v
			}
			if envMap["WESTYX_CLOSED_NETWORK"] != "true" {
				t.Errorf("WESTYX_CLOSED_NETWORK = %q, want true", envMap["WESTYX_CLOSED_NETWORK"])
			}
			if envMap["WESTYX_CA_CERT"] != nexusCAFile {
				t.Errorf("WESTYX_CA_CERT = %q, want %q", envMap["WESTYX_CA_CERT"], nexusCAFile)
			}
			port := envMap["WESTYX_PROXY_PORT"]
			if port == "" {
				t.Fatal("missing WESTYX_PROXY_PORT")
			}

			// Cancel parent context to simulate SIGINT/SIGTERM and verify the
			// ephemeral proxy stays alive (context.WithoutCancel) until RunScript returns.
			cancel()
			time.Sleep(50 * time.Millisecond)
			assertEphemeralProxyAlive(t, port, pool)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("RunDevRun: %v", err)
	}
	if execCalled {
		t.Fatal("expected ExecScript NOT to be called when hub_url is active")
	}
	if !runCalled {
		t.Fatal("expected supervised RunScript to be called when hub_url is active")
	}
}

func assertEphemeralProxyAlive(t *testing.T, port string, pool *x509.CertPool) {
	t.Helper()
	proxyURL, _ := url.Parse("http://127.0.0.1:" + port)
	hc := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13},
		},
	}
	resp, reqErr := hc.Get("https://pay.nexus.internal/v1/sync")
	if reqErr != nil {
		t.Fatalf("proxy died before child exited: %v", reqErr)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "shutdown-ok" {
		t.Errorf("body = %q, want shutdown-ok", body)
	}
}

func startMockDataHub(t *testing.T, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, backendAddr string, allow func(proto.StreamOpenRequest) bool) *httptest.Server {
	t.Helper()
	hubCert := makeTestServerCert(t, caCert, caKey, "127.0.0.1")
	hub := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/client" {
			http.NotFound(w, r)
			return
		}
		serveMockDataHubWS(w, r, backendAddr, allow)
	}))
	hub.TLS = &tls.Config{Certificates: []tls.Certificate{hubCert}, MinVersion: tls.VersionTLS13}
	hub.StartTLS()
	return hub
}

func serveMockDataHubWS(w http.ResponseWriter, r *http.Request, backendAddr string, allow func(proto.StreamOpenRequest) bool) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	nc := websocket.NetConn(r.Context(), conn, websocket.MessageBinary)
	ycfg := yamux.DefaultConfig()
	ycfg.LogOutput = io.Discard
	sess, err := yamux.Server(nc, ycfg)
	if err != nil {
		_ = nc.Close()
		return
	}
	defer sess.Close() //nolint:errcheck
	for {
		s, err := sess.AcceptStream()
		if err != nil {
			return
		}
		go relayMockDataStream(s, backendAddr, allow)
	}
}

func relayMockDataStream(stream *yamux.Stream, backendAddr string, allow func(proto.StreamOpenRequest) bool) {
	defer stream.Close() //nolint:errcheck
	var req proto.StreamOpenRequest
	if err := proto.ReadFrame(stream, &req); err != nil {
		return
	}
	if allow != nil && !allow(req) {
		_ = proto.WriteFrame(stream, proto.StreamOpenResponse{OK: false, Code: "denied"})
		return
	}
	raw, err := net.Dial("tcp", backendAddr)
	if err != nil {
		_ = proto.WriteFrame(stream, proto.StreamOpenResponse{OK: false, Code: "dial_failed"})
		return
	}
	defer raw.Close() //nolint:errcheck
	_ = proto.WriteFrame(stream, proto.StreamOpenResponse{OK: true})
	go func() {
		_, _ = io.Copy(raw, stream)
		_ = raw.Close()
	}()
	_, _ = io.Copy(stream, raw)
}

func runMobileWithHubTest(t *testing.T, files map[string]string) (extra []string, sessionBody string) {
	t.Helper()
	caCert, caKey, caPEM := makeTestCA(t)
	dir := t.TempDir()
	hubCAFile := filepath.Join(dir, "hub-ca.pem")
	nexusCAFile := filepath.Join(dir, "nexus-ca.pem")
	if err := os.WriteFile(hubCAFile, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nexusCAFile, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	backendCert := makeTestServerCert(t, caCert, caKey, "mob.nexus.internal")
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{backendCert}, MinVersion: tls.VersionTLS13}
	backend.StartTLS()
	defer backend.Close()

	hub := startMockDataHub(t, caCert, caKey, backend.Listener.Addr().String(), func(req proto.StreamOpenRequest) bool {
		return req.TargetHost == "mob.nexus.internal" && req.Channel == proto.ChannelData
	})
	defer hub.Close()

	cwd := filepath.Join(dir, "app")
	writeRunConfig(t, cwd, "workspace {\n  tenant = \"acme\"\n  project = \"mob\"\n}\nrun {\n  default_script = \"start\"\n}\nscript \"start\" {\n  command = \"echo ok\"\n  service = \"mobile-app\"\n}\n")
	writeRunWx(t, cwd, ".wx", minimalWx)
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(cwd, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	credsDir := filepath.Join(dir, "creds")
	if err := devcreds.Save(credsDir, []devcreds.Entry{{
		ServiceName: "mobile-app",
		Endpoint:    "https://mob.nexus.internal",
		Token:       "dev-tok",
		ExpiresAt:   time.Now().Add(time.Hour),
		ServiceKind: "mobile",
	}}); err != nil {
		t.Fatal(err)
	}
	env := &Env{
		CWD:        cwd,
		CredsDir:   credsDir,
		HubURL:     hub.URL,
		HubCACert:  hubCAFile,
		CACertFile: nexusCAFile,
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		TicketMinter: func(_ context.Context) (string, error) {
			return "ticket-dev-run", nil
		},
	}
	err := RunDevRun(context.Background(), env, fakeDevRunServiceAPI{
		svc: api.Service{ID: "s-1", Name: "mobile-app", Endpoint: "https://mob.nexus.internal", Kind: "mobile"},
	}, "", "",
		func(_, e []string, _ string) error {
			t.Error("expected supervised RunScript, not ExecScript")
			extra = e
			return nil
		},
		func(_, e []string, _ string) error {
			extra = e
			if b := envValue(e, devBrokerEnv); b != "" {
				resp, reqErr := http.Get(b + "/__westyx/session")
				if reqErr != nil {
					t.Fatalf("GET session: %v", reqErr)
				}
				body, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				sessionBody = string(body)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("RunDevRun: %v", err)
	}
	return extra, sessionBody
}

func TestDevRun_NativeMobileWithHubURL_StartsEphemeralProxy(t *testing.T) {
	extra, _ := runMobileWithHubTest(t, map[string]string{
		"Package.swift": "// swift-tools-version:5.9\n",
	})
	if envValue(extra, "WESTYX_CLOSED_NETWORK") != "true" {
		t.Errorf("WESTYX_CLOSED_NETWORK = %q, want true", envValue(extra, "WESTYX_CLOSED_NETWORK"))
	}
	if envValue(extra, "WESTYX_PROXY_PORT") == "" {
		t.Error("expected WESTYX_PROXY_PORT for native mobile with hub")
	}
	if envValue(extra, devBrokerEnv) != "" {
		t.Error("expected no WESTYX_DEV_BROKER for native mobile")
	}
}

func TestDevRun_ExpoWithHubURL_StartsBrokerWithRelativeAPIEndpoint(t *testing.T) {
	extra, sessionBody := runMobileWithHubTest(t, map[string]string{
		"package.json":    `{"scripts":{"start":"expo start"},"dependencies":{"expo":"~52.0.0"}}`,
		"metro.config.js": "// proxies /__westyx\n",
	})
	if !strings.HasPrefix(envValue(extra, devBrokerEnv), "http://127.0.0.1:") {
		t.Errorf("expected WESTYX_DEV_BROKER, got %q", envValue(extra, devBrokerEnv))
	}
	if envValue(extra, "WESTYX_PROXY_PORT") != "" {
		t.Error("expected no WESTYX_PROXY_PORT for Expo dev broker mode")
	}
	if !strings.Contains(sessionBody, `"endpoint":"/__westyx/api"`) {
		t.Errorf("expected relative /__westyx/api session endpoint, got %s", sessionBody)
	}
}
