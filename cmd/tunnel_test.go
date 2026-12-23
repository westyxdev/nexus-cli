package cmd

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/wxnet/pkg/proto"
)

func TestTunnelEnrollAndStatus(t *testing.T) {
	caCert, caKey, caPEM := makeTestCA(t)
	srvCert := makeTestServerCert(t, caCert, caKey, "127.0.0.1")
	dir := t.TempDir()
	hubCAFile := filepath.Join(dir, "hub-ca.pem")
	if err := os.WriteFile(hubCAFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(dir, "secret.txt")
	const secret = "super-secret-bootstrap-value"
	if err := os.WriteFile(secretFile, []byte(secret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	const tenantID = "11111111-1111-1111-1111-111111111111"
	enrollSrv := testEnrollServer{caCert: caCert, caKey: caKey, caPEM: caPEM, secret: secret, tenantID: tenantID}
	hub := enrollSrv.start(t, srvCert)
	defer hub.Close()

	store, err := config.OpenAtProfile(filepath.Join(dir, "cfg"), "prod")
	if err != nil {
		t.Fatal(err)
	}
	readSecret, err := readBootstrapSecret(secretFile, false, nil)
	if err != nil {
		t.Fatal(err)
	}

	var enrollOut bytes.Buffer
	err = RunTunnelEnroll(context.Background(), TunnelEnrollOptions{
		Store:       store,
		HubURL:      hub.URL,
		ConnectorID: "conn-1",
		TokenID:     "22222222-2222-2222-2222-222222222222",
		TokenSecret: readSecret,
		HubCACert:   hubCAFile,
		Format:      "json",
		Out:         &enrollOut,
	})
	if err != nil {
		t.Fatalf("RunTunnelEnroll: %v", err)
	}
	if strings.Contains(enrollOut.String(), secret) {
		t.Fatal("token_secret leaked into enroll output")
	}

	certPath, keyPath, caPath, err := store.TunnelCertPaths()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{certPath, keyPath, caPath} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("expected file %s: %v", p, err)
		}
		if fi.Mode().Perm() != 0600 {
			t.Errorf("%s mode = %o, want 0600", p, fi.Mode().Perm())
		}
	}

	var statusOut bytes.Buffer
	err = RunTunnelStatus(context.Background(), TunnelStatusOptions{
		Store:       store,
		HubURL:      hub.URL,
		ConnectorID: "conn-1",
		HubCACert:   hubCAFile,
		Format:      "json",
		Out:         &statusOut,
	})
	if err != nil {
		t.Fatalf("RunTunnelStatus: %v", err)
	}
	var report TunnelStatusReport
	if err := json.Unmarshal(statusOut.Bytes(), &report); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if report.AuthMode != "admin_cli (mTLS)" {
		t.Errorf("AuthMode = %q, want admin_cli (mTLS)", report.AuthMode)
	}
	if !report.HubReachable {
		t.Errorf("expected HubReachable = true, got status %q", report.HubStatus)
	}
}

func makeTestCA(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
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
	return cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func makeTestServerCert(t *testing.T, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, names ...string) tls.Certificate {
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
	cert, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

type testEnrollServer struct {
	caCert   *x509.Certificate
	caKey    *ecdsa.PrivateKey
	caPEM    []byte
	secret   string
	tenantID string
}

func (s testEnrollServer) start(t *testing.T, srvCert tls.Certificate) *httptest.Server {
	t.Helper()
	hub := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/enroll":
			s.handleEnroll(t, w, r)
		case "/healthz":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		default:
			http.NotFound(w, r)
		}
	}))
	hub.TLS = &tls.Config{Certificates: []tls.Certificate{srvCert}, MinVersion: tls.VersionTLS13}
	hub.StartTLS()
	return hub
}

func (s testEnrollServer) handleEnroll(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	var req proto.EnrollRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	wantHMAC := proto.ComputeEnrollHMAC(s.secret, req.TokenID, req.ConnectorID, req.TimestampUnix, req.CSRPEM)
	if req.HMACSHA256B64 != wantHMAC {
		http.Error(w, "invalid hmac", http.StatusUnauthorized)
		return
	}
	issuedCertPEM := signTestCSR(t, req.CSRPEM, s.caCert, s.caKey, proto.RoleAdminCLI, s.tenantID, []string{"*"})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(proto.EnrollResponse{
		CertPEM:   string(issuedCertPEM),
		CACertPEM: string(s.caPEM),
		Serial:    "abc",
	})
}

func signTestCSR(t *testing.T, csrPEM string, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, role, tenantID string, slugs []string) []byte {
	t.Helper()
	block, _ := pem.Decode([]byte(csrPEM))
	if block == nil {
		t.Fatal("failed to decode CSR PEM")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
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
		SerialNumber: big.NewInt(4),
		Subject:      csr.Subject,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		URIs:         uris,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, csr.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
