package httpclient_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"github.com/westyxdev/nexus-cli/internal/httpclient"
	"github.com/westyxdev/wxnet/pkg/proto"
)

func TestNormalizeHubURL(t *testing.T) {
	tests := []struct {
		raw      string
		wantWS   string
		wantHTTP string
		wantErr  bool
	}{
		{"wss://wxnet.local", "wss://wxnet.local/ws/client", "https://wxnet.local", false},
		{"wss://wxnet.local/", "wss://wxnet.local/ws/client", "https://wxnet.local", false},
		{"https://wxnet.local:8443/", "wss://wxnet.local:8443/ws/client", "https://wxnet.local:8443", false},
		{"wss://wxnet.local/custom/ws?a=1#b", "wss://wxnet.local/custom/ws", "https://wxnet.local", false},
		{"", "", "", true},
		{"http://wxnet.local", "", "", true},
		{"wss://user:pass@wxnet.local", "", "", true},
		{"wss:///no-host", "", "", true},
	}
	for _, tc := range tests {
		ws, httpBase, err := httpclient.NormalizeHubURL(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Errorf("NormalizeHubURL(%q): expected error", tc.raw)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeHubURL(%q): unexpected error: %v", tc.raw, err)
			continue
		}
		if ws != tc.wantWS || httpBase != tc.wantHTTP {
			t.Errorf("NormalizeHubURL(%q) = (%q, %q), want (%q, %q)", tc.raw, ws, httpBase, tc.wantWS, tc.wantHTTP)
		}
	}
}

func TestLoadCAPool_ValidAndInvalidPEM(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(bad, []byte("not-a-cert"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := httpclient.LoadCAPool(bad, true); err == nil {
		t.Fatal("expected error for invalid PEM")
	}
	if _, err := httpclient.LoadCAPool(filepath.Join(dir, "missing.pem"), true); err == nil {
		t.Fatal("expected error for missing CA file")
	}

	caCert, _, caPEM, _ := generateSelfSignedCA(t)
	good := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(good, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	pool, err := httpclient.LoadCAPool(good, false)
	if err != nil {
		t.Fatalf("LoadCAPool: %v", err)
	}
	if pool == nil {
		t.Fatal("expected non-nil pool")
	}
	_ = caCert
}

func TestBaseTransport_CustomRootCA(t *testing.T) {
	caCert, caKey, caPEM, _ := generateSelfSignedCA(t)
	dir := t.TempDir()
	caFile := filepath.Join(dir, "nexus-ca.pem")
	if err := os.WriteFile(caFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}

	srvCert := issueServerCert(t, caCert, caKey, "127.0.0.1")
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok-custom-ca")
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{srvCert}, MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	defer srv.Close()

	bt, err := httpclient.NewBaseTransport(context.Background(), httpclient.Config{CACertFile: caFile})
	if err != nil {
		t.Fatalf("NewBaseTransport: %v", err)
	}
	defer bt.Close() //nolint:errcheck

	hc := &http.Client{Transport: bt.RoundTripper(), Timeout: 5 * time.Second}
	resp, err := hc.Get(srv.URL)
	if err != nil {
		t.Fatalf("GET with custom CA failed: %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok-custom-ca" {
		t.Errorf("body = %q, want ok-custom-ca", body)
	}
}

func TestBaseTransport_AdminCLIChannelRoutingAndDataChannel(t *testing.T) {
	caCert, caKey, caPEM, _ := generateSelfSignedCA(t)
	dir := t.TempDir()
	hubCAFile := filepath.Join(dir, "hub-ca.pem")
	if err := os.WriteFile(hubCAFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	nexusCAFile := filepath.Join(dir, "nexus-ca.pem")
	if err := os.WriteFile(nexusCAFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}

	// Enrolled admin_cli Tier 2 cert.
	cliCertFile, cliKeyFile := issueClientCertFiles(t, dir, caCert, caKey, proto.RoleAdminCLI, "11111111-1111-1111-1111-111111111111", []string{"*"})

	var (
		mu       sync.Mutex
		seenReqs []proto.StreamOpenRequest
	)
	backendCert := issueServerCert(t, caCert, caKey, "api.nexus.internal", "auth.nexus.internal", "svc.nexus.internal")
	backendSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Seen-Host", r.Host)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))
	backendSrv.TLS = &tls.Config{Certificates: []tls.Certificate{backendCert}, MinVersion: tls.VersionTLS13}
	backendSrv.StartTLS()
	defer backendSrv.Close()
	backendAddr := backendSrv.Listener.Addr().String()

	hub := startMockHub(t, caCert, caKey, backendAddr, func(req proto.StreamOpenRequest) {
		mu.Lock()
		seenReqs = append(seenReqs, req)
		mu.Unlock()
	}, nil)
	defer hub.Close()

	bt, err := httpclient.NewBaseTransport(context.Background(), httpclient.Config{
		HubURL:         hub.URL,
		ConnectorID:    "conn-1",
		HubCACert:      hubCAFile,
		CACertFile:     nexusCAFile,
		ClientCertFile: cliCertFile,
		ClientKeyFile:  cliKeyFile,
		AdminHost:      "api.nexus.internal",
		TicketMinter: func(_ context.Context) (string, error) {
			return "data-plane-ticket", nil
		},
	})
	if err != nil {
		t.Fatalf("NewBaseTransport: %v", err)
	}
	defer bt.Close() //nolint:errcheck

	if !bt.AdminTunnelActive() {
		t.Fatal("expected AdminTunnelActive() = true")
	}
	bt.RegisterAuthHost("https://auth.nexus.internal/realms/main")

	hc := &http.Client{Transport: bt.RoundTripper(), Timeout: 5 * time.Second}
	for _, target := range []string{
		"https://api.nexus.internal/v1/admin/tenants",
		"https://auth.nexus.internal/realms/main/token",
		"https://svc.nexus.internal/v1/sync",
	} {
		resp, err := hc.Get(target)
		if err != nil {
			t.Fatalf("GET %s failed: %v", target, err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seenReqs) != 3 {
		t.Fatalf("seen %d tunnel requests, want 3: %+v", len(seenReqs), seenReqs)
	}
	wantChannels := map[string]proto.Channel{
		"api.nexus.internal":  proto.ChannelAdminCLI,
		"auth.nexus.internal": proto.ChannelAdminCLI,
		"svc.nexus.internal":  proto.ChannelData,
	}
	for _, req := range seenReqs {
		if want := wantChannels[req.TargetHost]; req.Channel != want {
			t.Errorf("host %s used channel %q, want %q", req.TargetHost, req.Channel, want)
		}
	}
}

func TestBaseTransport_LazyTicketModeDoesNotConnectForAdminHosts(t *testing.T) {
	caCert, caKey, caPEM, _ := generateSelfSignedCA(t)
	dir := t.TempDir()
	hubCAFile := filepath.Join(dir, "hub-ca.pem")
	if err := os.WriteFile(hubCAFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	nexusCAFile := filepath.Join(dir, "nexus-ca.pem")
	if err := os.WriteFile(nexusCAFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}

	var hubConns atomic.Int32
	var mintCalls atomic.Int32
	var lastAuth atomic.Value

	backendCert := issueServerCert(t, caCert, caKey, "svc.nexus.internal")
	backendSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "data-ok")
	}))
	backendSrv.TLS = &tls.Config{Certificates: []tls.Certificate{backendCert}, MinVersion: tls.VersionTLS13}
	backendSrv.StartTLS()
	defer backendSrv.Close()

	hub := startMockHub(t, caCert, caKey, backendSrv.Listener.Addr().String(), nil, func(r *http.Request) {
		hubConns.Add(1)
		lastAuth.Store(r.Header.Get("Authorization"))
	})
	defer hub.Close()

	bt, err := httpclient.NewBaseTransport(context.Background(), httpclient.Config{
		HubURL:     hub.URL,
		HubCACert:  hubCAFile,
		CACertFile: nexusCAFile,
		AdminHost:  "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("NewBaseTransport: %v", err)
	}
	defer bt.Close() //nolint:errcheck

	if bt.AdminTunnelActive() {
		t.Fatal("expected AdminTunnelActive() = false without enrolled admin_cli cert")
	}
	if hubConns.Load() != 0 {
		t.Fatalf("expected 0 hub connections before data-plane dial, got %d", hubConns.Load())
	}

	bt.SetTicketMinter(func(_ context.Context) (string, error) {
		mintCalls.Add(1)
		return "fresh-ticket-1", nil
	})

	hc := &http.Client{Transport: bt.RoundTripper(), Timeout: 5 * time.Second}
	resp, err := hc.Get("https://svc.nexus.internal/v1/sync")
	if err != nil {
		t.Fatalf("GET data-plane via lazy ticket tunnel failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "data-ok" {
		t.Errorf("body = %q, want data-ok", body)
	}
	if mintCalls.Load() != 1 {
		t.Errorf("mintCalls = %d, want 1", mintCalls.Load())
	}
	if got, _ := lastAuth.Load().(string); got != "Bearer fresh-ticket-1" {
		t.Errorf("hub Authorization = %q, want Bearer fresh-ticket-1", got)
	}
}

func TestBaseTransport_TicketMinterDialingAdminHostDoesNotDeadlock(t *testing.T) {
	caCert, caKey, caPEM, _ := generateSelfSignedCA(t)
	dir := t.TempDir()
	hubCAFile := filepath.Join(dir, "hub-ca.pem")
	nexusCAFile := filepath.Join(dir, "nexus-ca.pem")
	if err := os.WriteFile(hubCAFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nexusCAFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	cliCertFile, cliKeyFile := issueClientCertFiles(t, dir, caCert, caKey, proto.RoleAdminCLI, "11111111-1111-1111-1111-111111111111", []string{"*"})

	backendCert := issueServerCert(t, caCert, caKey, "api.nexus.internal", "svc.nexus.internal")
	backendSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/admin/tunnel/token" {
			_, _ = io.WriteString(w, "minted-via-admin-tunnel")
			return
		}
		_, _ = io.WriteString(w, "svc-ok")
	}))
	backendSrv.TLS = &tls.Config{Certificates: []tls.Certificate{backendCert}, MinVersion: tls.VersionTLS13}
	backendSrv.StartTLS()
	defer backendSrv.Close()

	hub := startMockHub(t, caCert, caKey, backendSrv.Listener.Addr().String(), nil, nil)
	defer hub.Close()

	bt, err := httpclient.NewBaseTransport(context.Background(), httpclient.Config{
		HubURL:         hub.URL,
		HubCACert:      hubCAFile,
		CACertFile:     nexusCAFile,
		ClientCertFile: cliCertFile,
		ClientKeyFile:  cliKeyFile,
		AdminHost:      "api.nexus.internal",
	})
	if err != nil {
		t.Fatalf("NewBaseTransport: %v", err)
	}
	defer bt.Close() //nolint:errcheck

	hc := &http.Client{Transport: bt.RoundTripper(), Timeout: 5 * time.Second}
	bt.SetTicketMinter(func(ctx context.Context) (string, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.nexus.internal/v1/admin/tunnel/token", nil)
		resp, err := hc.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close() //nolint:errcheck
		b, _ := io.ReadAll(resp.Body)
		return string(b), nil
	})

	resp, err := hc.Get("https://svc.nexus.internal/v1/sync")
	if err != nil {
		t.Fatalf("GET svc via data tunnel while minting via admin tunnel failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "svc-ok" {
		t.Errorf("body = %q, want svc-ok", body)
	}
}

func generateSelfSignedCA(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey, []byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return cert, key, certPEM, keyPEM
}

func issueServerCert(t *testing.T, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, names ...string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: names[0]},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func issueClientCertFiles(t *testing.T, dir string, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, role, tenantID string, slugs []string) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	uris := []*url.URL{
		{Scheme: "wxnet", Host: "role", Path: "/" + role},
		{Scheme: "wxnet", Host: "tenant", Path: "/" + tenantID},
	}
	for _, s := range slugs {
		uris = append(uris, &url.URL{Scheme: "wxnet", Host: "slug", Path: "/" + s})
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: "wxnet-client"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		URIs:         uris,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile = filepath.Join(dir, "client.crt")
	keyFile = filepath.Join(dir, "client.key")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile
}

func startMockHub(t *testing.T, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, backendAddr string, onStream func(proto.StreamOpenRequest), onWS func(*http.Request)) *httptest.Server {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	srvCert := issueServerCert(t, caCert, caKey, "127.0.0.1")

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/client" {
			http.NotFound(w, r)
			return
		}
		if onWS != nil {
			onWS(r)
		}
		serveMockHubWS(w, r, backendAddr, onStream)
	}))
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{srvCert},
		ClientCAs:    pool,
		ClientAuth:   tls.VerifyClientCertIfGiven,
		MinVersion:   tls.VersionTLS13,
	}
	srv.StartTLS()
	return srv
}

func serveMockHubWS(w http.ResponseWriter, r *http.Request, backendAddr string, onStream func(proto.StreamOpenRequest)) {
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
		stream, err := sess.AcceptStream()
		if err != nil {
			return
		}
		go relayMockStream(stream, backendAddr, onStream)
	}
}

func relayMockStream(s *yamux.Stream, backendAddr string, onStream func(proto.StreamOpenRequest)) {
	defer s.Close() //nolint:errcheck
	var req proto.StreamOpenRequest
	if err := proto.ReadFrame(s, &req); err != nil {
		return
	}
	if onStream != nil {
		onStream(req)
	}
	raw, err := net.Dial("tcp", backendAddr)
	if err != nil {
		_ = proto.WriteFrame(s, proto.StreamOpenResponse{OK: false, Code: "dial_failed", Message: err.Error()})
		return
	}
	defer raw.Close() //nolint:errcheck
	if err := proto.WriteFrame(s, proto.StreamOpenResponse{OK: true}); err != nil {
		return
	}
	go func() {
		_, _ = io.Copy(raw, s)
		_ = raw.Close()
	}()
	_, _ = io.Copy(s, raw)
}
