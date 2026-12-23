// Package httpclient provides the shared HTTP transport factory for the Westyx CLI,
// applying custom Root CAs (WESTYX_CA_CERT) and optional wxnet tunneling uniformly.
package httpclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/westyxdev/wxnet/pkg/proto"
	"github.com/westyxdev/wxnet/pkg/tunnelclient"
)

// Config configures a BaseTransport.
type Config struct {
	HubURL         string
	ConnectorID    string
	HubCACert      string
	CACertFile     string
	ClientCertFile string
	ClientKeyFile  string
	AdminHost      string
	Logger         *slog.Logger
	TicketMinter   TicketMinter
}

// ClientCertInfo holds parsed Tier 2 certificate metadata.
type ClientCertInfo struct {
	Certificate  tls.Certificate
	Leaf         *x509.Certificate
	Role         string
	TenantID     string
	AllowedSlugs []string
	Expired      bool
}

// CanUseDataChannel reports whether this certificate may open proto.ChannelData
// streams. wxnet-hub rejects wildcard (*) and empty slug lists on ChannelData.
func (c *ClientCertInfo) CanUseDataChannel() bool {
	if c == nil || c.Expired || c.Role != proto.RoleWorkload {
		return false
	}
	return len(c.AllowedSlugs) > 0 && !slices.Contains(c.AllowedSlugs, "*")
}

// NewWarnLogger returns a warning-level slog logger writing to w (or discard if nil).
func NewWarnLogger(w io.Writer) *slog.Logger {
	if w == nil {
		w = io.Discard
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

// RedactHubURL strips userinfo from a hub URL for safe display in status output.
func RedactHubURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "<invalid-url>"
	}
	return u.Redacted()
}

// NormalizeHubURL normalizes a configured wxnet hub URL into:
//   - wsURL: wss://<host>/ws/client (when path is empty or "/") or preserving an explicit path
//   - httpBaseURL: https://<host> (path, query, and fragment stripped)
func NormalizeHubURL(raw string) (wsURL, httpBaseURL string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", errors.New("hub_url is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", "", errors.New("invalid hub_url")
	}
	if parsed.Host == "" {
		return "", "", errors.New("invalid hub_url: missing host")
	}
	if parsed.User != nil {
		return "", "", errors.New("invalid hub_url: userinfo is not allowed")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "wss", "https":
	default:
		return "", "", errors.New("invalid hub_url: scheme must be wss:// or https://")
	}

	ws := *parsed
	ws.Scheme = "wss"
	ws.RawQuery = ""
	ws.Fragment = ""
	if ws.Path == "" || ws.Path == "/" {
		ws.Path = "/ws/client"
	} else {
		ws.Path = strings.TrimRight(ws.Path, "/")
	}

	httpBase := url.URL{
		Scheme: "https",
		Host:   parsed.Host,
	}
	return ws.String(), httpBase.String(), nil
}

// LoadCAPool loads a PEM CA bundle from path. When augmentSystem is true, the
// system root pool is used as a base (falling back to an empty pool when
// unavailable). Empty path returns (nil, nil).
func LoadCAPool(path string, augmentSystem bool) (*x509.CertPool, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, nil
	}
	pemBytes, err := os.ReadFile(trimmed)
	if err != nil {
		return nil, fmt.Errorf("read CA certificate %s: %w", trimmed, err)
	}
	var pool *x509.CertPool
	if augmentSystem {
		pool, err = x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
	} else {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pemBytes) {
		return nil, fmt.Errorf("no valid PEM certificates found in %s", trimmed)
	}
	return pool, nil
}

// InspectClientCert loads a Tier 2 mTLS key pair (preferring the single-file
// combined client.pem bundle when present) and parses its wxnet URI SANs.
// Returns os.ErrNotExist when no certificate files exist.
func InspectClientCert(certFile, keyFile string) (*ClientCertInfo, error) {
	if strings.TrimSpace(certFile) == "" || strings.TrimSpace(keyFile) == "" {
		return nil, os.ErrNotExist
	}
	var cert tls.Certificate
	var err error
	bundle := BundlePath(certFile)
	if data, readErr := os.ReadFile(bundle); readErr == nil {
		cert, err = tls.X509KeyPair(data, data)
		if err != nil {
			return nil, fmt.Errorf("load client certificate bundle: %w", err)
		}
	} else {
		if _, err := os.Stat(certFile); err != nil {
			return nil, err
		}
		if _, err := os.Stat(keyFile); err != nil {
			return nil, err
		}
		cert, err = tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, fmt.Errorf("load client certificate: %w", err)
		}
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("parse client certificate: %w", err)
	}
	cert.Leaf = leaf
	role, tenantID, slugs, err := proto.ParseClientCertSANs(leaf)
	if err != nil {
		return nil, fmt.Errorf("parse client certificate SANs: %w", err)
	}
	return &ClientCertInfo{
		Certificate:  cert,
		Leaf:         leaf,
		Role:         role,
		TenantID:     tenantID,
		AllowedSlugs: slugs,
		Expired:      !time.Now().Before(leaf.NotAfter),
	}, nil
}

// BaseTransport manages the shared *http.Transport, custom Root CAs, and
// lazy wxnet tunnel clients (with Tier 2 cert rotation) for one command run.
type BaseTransport struct {
	cfg         Config
	wsURL       string
	httpBaseURL string
	hubCAs      *x509.CertPool
	rootCAs     *x509.CertPool
	log         *slog.Logger
	tr          *http.Transport
	dialer      *net.Dialer

	runCtx    context.Context
	runCancel context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
	closeErr  error

	mu             sync.RWMutex
	adminInitMu    sync.Mutex
	dataInitMu     sync.Mutex
	adminHosts     map[string]struct{}
	ticketMinter   TicketMinter
	adminCertInfo  *ClientCertInfo
	adminClient    *tunnelclient.Client
	workloadInfo   *ClientCertInfo
	lazyDataClient *tunnelclient.Client
	closed         bool
}

// NewBaseTransport constructs a BaseTransport configured with optional custom
// Root CAs and lazy wxnet tunneling. Call Close when finished to release
// sockets and stop background cert rotation goroutines.
func NewBaseTransport(ctx context.Context, cfg Config) (*BaseTransport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rootCAs, err := LoadCAPool(cfg.CACertFile, true)
	if err != nil {
		return nil, err
	}
	hubCAs, err := LoadCAPool(cfg.HubCACert, false)
	if err != nil {
		return nil, err
	}

	var wsURL, httpBaseURL string
	if strings.TrimSpace(cfg.HubURL) != "" {
		wsURL, httpBaseURL, err = NormalizeHubURL(cfg.HubURL)
		if err != nil {
			return nil, err
		}
	}

	logger := cfg.Logger
	if logger == nil {
		logger = NewWarnLogger(io.Discard)
	}

	base := http.DefaultTransport.(*http.Transport).Clone()
	if rootCAs != nil {
		if base.TLSClientConfig == nil {
			base.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		base.TLSClientConfig.RootCAs = rootCAs
	}

	runCtx, runCancel := context.WithCancel(ctx)
	b := &BaseTransport{
		cfg:          cfg,
		wsURL:        wsURL,
		httpBaseURL:  httpBaseURL,
		hubCAs:       hubCAs,
		rootCAs:      rootCAs,
		log:          logger,
		tr:           base,
		dialer:       &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second},
		runCtx:       runCtx,
		runCancel:    runCancel,
		adminHosts:   map[string]struct{}{},
		ticketMinter: cfg.TicketMinter,
	}
	if h := normalizeHost(cfg.AdminHost); h != "" {
		b.adminHosts[h] = struct{}{}
	}

	if wsURL != "" {
		b.inspectConfiguredCert()
		// Never route tunneled hosts through ambient HTTPS_PROXY/HTTP_PROXY.
		b.tr.Proxy = b.proxyFunc
		// Clear DialTLSContext so net/http performs E2E TLS over our dialed tunnel conn.
		b.tr.DialTLSContext = nil
		b.tr.DialContext = b.dialContext
	}
	return b, nil
}

func (b *BaseTransport) inspectConfiguredCert() {
	info, err := InspectClientCert(b.cfg.ClientCertFile, b.cfg.ClientKeyFile)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			b.log.Warn("ignoring unusable wxnet client certificate", "error", err)
		}
		return
	}
	if info.Expired {
		b.log.Warn("enrolled wxnet client certificate has expired; run 'westyx tunnel enroll' to re-enroll", "role", info.Role, "expired_at", info.Leaf.NotAfter.UTC().Format(time.RFC3339))
		return
	}
	if info.Role == proto.RoleAdminCLI {
		b.adminCertInfo = info
		return
	}
	if info.CanUseDataChannel() {
		b.workloadInfo = info
	}
}

func (b *BaseTransport) startMTLSClient(info *ClientCertInfo) (*tunnelclient.Client, error) {
	var clientRef *tunnelclient.Client
	var clientMu sync.RWMutex
	onRotated := NewCertRotationHandler(
		b.cfg.ClientCertFile,
		b.cfg.ClientKeyFile,
		info.Leaf.SerialNumber.Text(16),
		func() *tunnelclient.Client {
			clientMu.RLock()
			defer clientMu.RUnlock()
			return clientRef
		},
		b.log,
	)

	rotator := tunnelclient.NewCertRotator(b.httpBaseURL, b.cfg.ConnectorID, info.Certificate, b.hubCAs, onRotated, b.log)
	client, err := tunnelclient.New(tunnelclient.Config{
		HubURL:      b.wsURL,
		ConnectorID: b.cfg.ConnectorID,
		Auth: &tunnelclient.MTLSAuth{
			GetClientCert: rotator.GetCertificate,
			RootCAs:       b.hubCAs,
		},
		Logger: b.log,
	})
	if err != nil {
		return nil, err
	}
	if err := client.Start(b.runCtx); err != nil {
		return nil, err
	}
	clientMu.Lock()
	clientRef = client
	clientMu.Unlock()

	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		rotator.Run(b.runCtx)
	}()
	return client, nil
}

// RoundTripper returns the underlying http.RoundTripper.
func (b *BaseTransport) RoundTripper() http.RoundTripper { return b.tr }

// HTTPTransport returns the underlying *http.Transport.
func (b *BaseTransport) HTTPTransport() *http.Transport { return b.tr }

// RootCAs returns the configured Nexus custom Root CA pool (nil if unset).
func (b *BaseTransport) RootCAs() *x509.CertPool { return b.rootCAs }

// HubCAs returns the configured wxnet-hub CA pool (nil if unset).
func (b *BaseTransport) HubCAs() *x509.CertPool { return b.hubCAs }

// HasHubURL reports whether a wxnet hub URL is configured on this transport.
func (b *BaseTransport) HasHubURL() bool { return b.wsURL != "" }

// HasWorkloadCert reports whether a valid, unexpired workload cert usable on ChannelData is loaded.
func (b *BaseTransport) HasWorkloadCert() bool { return b.workloadInfo != nil }

// AdminTunnelActive reports whether admin/auth hosts are configured to tunnel via an enrolled admin_cli cert.
func (b *BaseTransport) AdminTunnelActive() bool { return b.adminCertInfo != nil }

// RegisterAuthHost registers an OAuth/Keycloak host (or URL) so admin_cli tunnels
// route requests for that host over proto.ChannelAdminCLI.
func (b *BaseTransport) RegisterAuthHost(hostOrURL string) {
	if h := normalizeHost(hostOrURL); h != "" {
		b.mu.Lock()
		b.adminHosts[h] = struct{}{}
		b.mu.Unlock()
	}
}

// SetTicketMinter configures the late-bound POST /v1/admin/tunnel/token callback.
func (b *BaseTransport) SetTicketMinter(fn TicketMinter) {
	b.mu.Lock()
	b.ticketMinter = fn
	b.mu.Unlock()
}

func (b *BaseTransport) getAdminClient() (*tunnelclient.Client, error) {
	b.adminInitMu.Lock()
	defer b.adminInitMu.Unlock()

	b.mu.RLock()
	closed := b.closed
	existing := b.adminClient
	info := b.adminCertInfo
	b.mu.RUnlock()
	if closed {
		return nil, errors.New("wxnet: transport is closed")
	}
	if existing != nil {
		return existing, nil
	}
	if info == nil {
		return nil, errors.New("wxnet: no enrolled admin_cli certificate")
	}
	info = RenewCertIfDue(b.runCtx, info, RenewOptions{
		HTTPBaseURL: b.httpBaseURL,
		ConnectorID: b.cfg.ConnectorID,
		CertPath:    b.cfg.ClientCertFile,
		KeyPath:     b.cfg.ClientKeyFile,
		HubCAs:      b.hubCAs,
		Logger:      b.log,
	})
	client, err := b.startMTLSClient(info)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = client.Close()
		return nil, errors.New("wxnet: transport is closed")
	}
	b.adminCertInfo = info
	b.adminClient = client
	b.mu.Unlock()
	return client, nil
}

// DataTunnelClient returns the active data-plane tunnelclient.Client, starting
// it lazily. Never uses an admin_cli cert (wxnet-hub rejects wildcard * slugs on ChannelData).
func (b *BaseTransport) DataTunnelClient(_ context.Context) (*tunnelclient.Client, error) {
	if b.wsURL == "" {
		return nil, errors.New("wxnet: hub_url is not configured")
	}

	b.dataInitMu.Lock()
	defer b.dataInitMu.Unlock()

	b.mu.RLock()
	closed := b.closed
	existing := b.lazyDataClient
	workloadInfo := b.workloadInfo
	b.mu.RUnlock()
	if closed {
		return nil, errors.New("wxnet: transport is closed")
	}
	if existing != nil {
		return existing, nil
	}

	var client *tunnelclient.Client
	var err error
	if workloadInfo != nil {
		workloadInfo = RenewCertIfDue(b.runCtx, workloadInfo, RenewOptions{
			HTTPBaseURL: b.httpBaseURL,
			ConnectorID: b.cfg.ConnectorID,
			CertPath:    b.cfg.ClientCertFile,
			KeyPath:     b.cfg.ClientKeyFile,
			HubCAs:      b.hubCAs,
			Logger:      b.log,
		})
		client, err = b.startMTLSClient(workloadInfo)
	} else {
		auth := NewTicketAuth(b.mintTicket, b.hubCAs)
		client, err = tunnelclient.New(tunnelclient.Config{
			HubURL:      b.wsURL,
			ConnectorID: b.cfg.ConnectorID,
			Auth:        auth,
			Logger:      b.log,
		})
		if err == nil {
			if startErr := client.Start(b.runCtx); startErr != nil {
				err = startErr
			}
		}
	}
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		_ = client.Close()
		return nil, errors.New("wxnet: transport is closed")
	}
	if workloadInfo != nil {
		b.workloadInfo = workloadInfo
	}
	b.lazyDataClient = client
	b.mu.Unlock()
	return client, nil
}

func (b *BaseTransport) mintTicket(ctx context.Context) (string, error) {
	b.mu.RLock()
	fn := b.ticketMinter
	b.mu.RUnlock()
	if fn == nil {
		return "", errors.New("wxnet: tunnel ticket minter is not configured")
	}
	return fn(ctx)
}

func (b *BaseTransport) isAdminOrAuthHost(host string) bool {
	b.mu.RLock()
	_, ok := b.adminHosts[host]
	b.mu.RUnlock()
	return ok
}

func (b *BaseTransport) shouldTunnelHost(host string) bool {
	if b.wsURL == "" || host == "" || IsLoopbackHost(host) {
		return false
	}
	if b.isAdminOrAuthHost(host) {
		return b.adminCertInfo != nil
	}
	return true
}

func (b *BaseTransport) proxyFunc(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	if b.shouldTunnelHost(extractHost(req.URL.Host)) {
		return nil, nil
	}
	return http.ProxyFromEnvironment(req)
}

func (b *BaseTransport) isEnvProxyHost(host string) bool {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
			if normalizeHost(raw) == host {
				return true
			}
		}
	}
	return false
}

func (b *BaseTransport) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host := extractHost(addr)
	if IsLoopbackHost(host) {
		return b.dialer.DialContext(ctx, network, addr)
	}
	if b.isAdminOrAuthHost(host) {
		if b.adminCertInfo != nil {
			client, err := b.getAdminClient()
			if err != nil {
				return nil, err
			}
			return client.DialTunnel(ctx, proto.ChannelAdminCLI, host)
		}
		return b.dialer.DialContext(ctx, network, addr)
	}
	if b.isEnvProxyHost(host) {
		return b.dialer.DialContext(ctx, network, addr)
	}
	client, err := b.DataTunnelClient(ctx)
	if err != nil {
		return nil, err
	}
	return client.DialTunnel(ctx, proto.ChannelData, host)
}

// Close shuts down any active tunnel clients, waits for cert rotation goroutines,
// and closes idle HTTP connections. Safe to call multiple times.
func (b *BaseTransport) Close() error {
	b.closeOnce.Do(func() {
		b.mu.Lock()
		b.closed = true
		adminClient := b.adminClient
		b.adminClient = nil
		lazyClient := b.lazyDataClient
		b.lazyDataClient = nil
		b.mu.Unlock()

		b.runCancel()
		var errs []error
		if adminClient != nil {
			if err := adminClient.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if lazyClient != nil {
			if err := lazyClient.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		b.wg.Wait()
		b.tr.CloseIdleConnections()
		b.closeErr = errors.Join(errs...)
	})
	return b.closeErr
}

// HostFromURL extracts the lowercase hostname from a URL string or bare host.
func HostFromURL(raw string) string {
	return normalizeHost(raw)
}

// IsLoopbackHost reports whether host is localhost or a loopback IP literal.
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.Trim(strings.TrimSpace(host), "[]"), "."))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func normalizeHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, "://") {
		if u, err := url.Parse(trimmed); err == nil && u.Hostname() != "" {
			return strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		}
	}
	return extractHost(trimmed)
}

func extractHost(hostport string) string {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
}
