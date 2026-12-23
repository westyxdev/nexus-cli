package cmd

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"github.com/westyxdev/wxnet/pkg/proto"
)

func TestDeriveAllowedDomainFromEndpoint(t *testing.T) {
	if got := deriveAllowedDomainFromEndpoint("https://api.nexus.internal"); got != "nexus.internal" {
		t.Errorf("got %q, want nexus.internal", got)
	}
	if got := deriveAllowedDomainFromEndpoint("https://nexus.internal:8443"); got != "nexus.internal" {
		t.Errorf("got %q, want nexus.internal", got)
	}
	if got := deriveAllowedDomainFromEndpoint("https://127.0.0.1:8443"); got != "" {
		t.Errorf("expected empty for IP literal, got %q", got)
	}
}

func TestProxy_RequiresTenantInTicketMode(t *testing.T) {
	err := RunProxy(context.Background(), ProxyOptions{
		HubURL:         "wss://wxnet.local",
		AllowedDomains: []string{"nexus.internal"},
		TenantID:       "",
		MintTicket:     func(_ context.Context) (string, error) { return "tok", nil },
	})
	if err == nil {
		t.Fatal("expected error when tenant is missing in ticket mode")
	}
}

func TestProxy_ForwardsCONNECTOverTunnel(t *testing.T) {
	caCert, caKey, caPEM := makeTestCA(t)
	dir := t.TempDir()
	hubCAFile := filepath.Join(dir, "hub-ca.pem")
	if err := os.WriteFile(hubCAFile, caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)

	backendCert := makeTestServerCert(t, caCert, caKey, "svc.nexus.internal")
	backend := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Seen-Host", r.Host)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "proxied-ok")
	}))
	backend.TLS = &tls.Config{Certificates: []tls.Certificate{backendCert}, MinVersion: tls.VersionTLS13}
	backend.StartTLS()
	defer backend.Close()

	hubCert := makeTestServerCert(t, caCert, caKey, "127.0.0.1")
	hub := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/client" {
			http.NotFound(w, r)
			return
		}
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
			go func(stream *yamux.Stream) {
				defer stream.Close() //nolint:errcheck
				var req proto.StreamOpenRequest
				if err := proto.ReadFrame(stream, &req); err != nil {
					return
				}
				if req.Channel != proto.ChannelData {
					_ = proto.WriteFrame(stream, proto.StreamOpenResponse{OK: false, Code: "wrong_channel"})
					return
				}
				raw, err := net.Dial("tcp", backend.Listener.Addr().String())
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
			}(s)
		}
	}))
	hub.TLS = &tls.Config{Certificates: []tls.Certificate{hubCert}, MinVersion: tls.VersionTLS13}
	hub.StartTLS()
	defer hub.Close()

	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	done := make(chan error, 1)
	var out bytes.Buffer
	go func() {
		done <- RunProxy(ctx, ProxyOptions{
			HubURL:         hub.URL,
			HubCACert:      hubCAFile,
			ListenAddr:     "127.0.0.1:0",
			AllowedDomains: []string{"nexus.internal"},
			TenantID:       "11111111-1111-1111-1111-111111111111",
			MintTicket:     func(_ context.Context) (string, error) { return "ticket-xyz", nil },
			Out:            &out,
			OnReady:        func(addr string) { ready <- addr },
		})
	}()

	var proxyAddr string
	select {
	case proxyAddr = <-ready:
	case err := <-done:
		t.Fatalf("proxy exited early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for proxy")
	}

	proxyURL, _ := url.Parse("http://" + proxyAddr)
	hc := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13},
		},
	}
	resp, err := hc.Get("https://svc.nexus.internal/v1/sync")
	if err != nil {
		cancel()
		<-done
		t.Fatalf("GET via CONNECT proxy failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "proxied-ok" {
		t.Errorf("body = %q, want proxied-ok", body)
	}
	if got := resp.Header.Get("X-Seen-Host"); got != "svc.nexus.internal" {
		t.Errorf("X-Seen-Host = %q, want svc.nexus.internal", got)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunProxy shutdown returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for proxy shutdown")
	}
}
