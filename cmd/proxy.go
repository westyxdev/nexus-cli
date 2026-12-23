package cmd

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
	"github.com/westyxdev/nexus-cli/internal/httpclient"
	"github.com/westyxdev/wxnet/pkg/proto"
	"github.com/westyxdev/wxnet/pkg/tunnelclient"
)

const (
	defaultProxyPort = 24790
	proxyDrainWait   = 100 * time.Millisecond
)

var proxyCmd = &cobra.Command{
	Use:   "proxy",
	Short: "Run a local loopback HTTP CONNECT proxy over the wxnet tunnel",
	Args:  noArgs("westyx proxy takes no positional arguments"),
	RunE: func(cmd *cobra.Command, _ []string) error {
		port, _ := cmd.Flags().GetInt("port")
		if port < 0 || port > 65535 {
			return clierror.ErrUsage(fmt.Sprintf("invalid --port %d: must be between 0 and 65535", port))
		}
		allowedDomains, _ := cmd.Flags().GetStringSlice("allowed-domain")

		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		defer env.Close() //nolint:errcheck

		if strings.TrimSpace(env.HubURL) == "" {
			return clierror.ErrUsage("hub_url is not configured - pass --hub-url, set WESTYX_HUB_URL, or run 'westyx tunnel enroll'")
		}

		if len(allowedDomains) == 0 {
			epOverride := resolveEndpointOverride(cmd, env.Store)
			apiBase := endpoint.ResolveAPIBase(epOverride)
			derived := deriveAllowedDomainFromEndpoint(apiBase)
			if derived == "" {
				return clierror.ErrUsage("could not derive --allowed-domain from endpoint; pass --allowed-domain explicitly")
			}
			allowedDomains = []string{derived}
		}

		sigCtx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()

		return RunProxy(sigCtx, ProxyOptions{
			Store:          env.Store,
			HubURL:         env.HubURL,
			ConnectorID:    env.ConnectorID,
			HubCACert:      env.HubCACert,
			ListenAddr:     fmt.Sprintf("127.0.0.1:%d", port),
			AllowedDomains: allowedDomains,
			TenantID:       env.TenantID,
			MintTicket: func(ctx context.Context) (string, error) {
				tok, _, err := env.Client.MintTunnelToken(ctx)
				return tok, err
			},
			Out: cmd.OutOrStdout(),
			Err: cmd.ErrOrStderr(),
		})
	},
}

func init() {
	proxyCmd.Flags().Int("port", defaultProxyPort, "Loopback port to listen on (0 for ephemeral)")
	proxyCmd.Flags().StringSlice("allowed-domain", nil, "Allowed target domain suffix (repeatable; defaults to endpoint host without api. prefix)")
	rootCmd.AddCommand(proxyCmd)
}

// ProxyOptions configures RunProxy.
type ProxyOptions struct {
	Store          *config.Store
	HubURL         string
	ConnectorID    string
	HubCACert      string
	ClientCertFile string
	ClientKeyFile  string
	ListenAddr     string
	AllowedDomains []string
	TenantID       string
	MintTicket     httpclient.TicketMinter
	Out            io.Writer
	Err            io.Writer
	OnReady        func(addr string)
}

// deriveAllowedDomainFromEndpoint strips a leading "api." prefix from the
// endpoint hostname so data-plane slugs (<slug>.<domain>) are allowed by default.
func deriveAllowedDomainFromEndpoint(rawEndpoint string) string {
	host := httpclient.HostFromURL(rawEndpoint)
	if host == "" || net.ParseIP(host) != nil {
		return ""
	}
	trimmed := strings.TrimPrefix(host, "api.")
	if trimmed == "" || !strings.Contains(trimmed, ".") {
		return host
	}
	return trimmed
}

// RunProxy starts a loopback HTTP/1.1 CONNECT proxy (no Proxy-Authorization: Basic)
// backed by a wxnet tunnelclient.Client on proto.ChannelData, and shuts down
// cleanly when ctx is canceled: proxy.Close() -> brief drain -> client.Close().
func RunProxy(ctx context.Context, opts ProxyOptions) error {
	wsURL, httpBaseURL, err := httpclient.NormalizeHubURL(opts.HubURL)
	if err != nil {
		return clierror.ErrUsage(err.Error())
	}
	if len(opts.AllowedDomains) == 0 {
		return clierror.ErrUsage("at least one --allowed-domain is required")
	}
	hubCAs, err := httpclient.LoadCAPool(opts.HubCACert, false)
	if err != nil {
		return err
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	log := httpclient.NewWarnLogger(opts.Err)

	var clientRef *tunnelclient.Client
	auth, rotator, err := resolveProxyAuth(runCtx, opts, httpBaseURL, hubCAs, log, func() *tunnelclient.Client { return clientRef })
	if err != nil {
		return err
	}

	client, err := tunnelclient.New(tunnelclient.Config{
		HubURL:      wsURL,
		ConnectorID: opts.ConnectorID,
		Auth:        auth,
		Logger:      log,
	})
	if err != nil {
		return err
	}
	clientRef = client
	if err := client.Start(runCtx); err != nil {
		return fmt.Errorf("connect to wxnet-hub: %w", err)
	}

	rotatorDone := make(chan struct{})
	if rotator != nil {
		go func() {
			defer close(rotatorDone)
			rotator.Run(runCtx)
		}()
	} else {
		close(rotatorDone)
	}

	listenAddr := opts.ListenAddr
	if listenAddr == "" {
		listenAddr = fmt.Sprintf("127.0.0.1:%d", defaultProxyPort)
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		cancelRun()
		<-rotatorDone
		_ = client.Close()
		return fmt.Errorf("listen on %s: %w", listenAddr, err)
	}

	serveErr := serveConnectProxy(ctx, opts, client, ln, log)
	time.Sleep(proxyDrainWait)
	cancelRun()
	<-rotatorDone
	_ = client.Close()
	return serveErr
}

func resolveProxyAuth(ctx context.Context, opts ProxyOptions, httpBaseURL string, hubCAs *x509.CertPool, log *slog.Logger, getClient func() *tunnelclient.Client) (tunnelclient.AuthProvider, *tunnelclient.CertRotator, error) {
	certFile, keyFile := opts.ClientCertFile, opts.ClientKeyFile
	if (certFile == "" || keyFile == "") && opts.Store != nil {
		if c, k, _, pathErr := opts.Store.TunnelCertPaths(); pathErr == nil {
			certFile, keyFile = c, k
		}
	}
	if certFile != "" && keyFile != "" {
		// Only workload certs with explicit non-wildcard slugs may open ChannelData streams.
		if info, certErr := httpclient.InspectClientCert(certFile, keyFile); certErr == nil && info.CanUseDataChannel() {
			info = httpclient.RenewCertIfDue(ctx, info, httpclient.RenewOptions{
				HTTPBaseURL: httpBaseURL,
				ConnectorID: opts.ConnectorID,
				CertPath:    certFile,
				KeyPath:     keyFile,
				HubCAs:      hubCAs,
				Logger:      log,
			})
			onRotated := httpclient.NewCertRotationHandler(certFile, keyFile, info.Leaf.SerialNumber.Text(16), getClient, log)
			rotator := tunnelclient.NewCertRotator(httpBaseURL, opts.ConnectorID, info.Certificate, hubCAs, onRotated, log)
			return &tunnelclient.MTLSAuth{GetClientCert: rotator.GetCertificate, RootCAs: hubCAs}, rotator, nil
		}
	}
	// Validate active tenant upfront in ticket mode before dialing wxnet-hub.
	if !isUUID(opts.TenantID) {
		return nil, nil, clierror.ErrUsage("no active tenant selected - run 'westyx tenant set <tenant>' or enroll a workload certificate with 'westyx tunnel enroll'")
	}
	if opts.MintTicket == nil {
		return nil, nil, errors.New("tunnel ticket minter is required in ticket mode")
	}
	return httpclient.NewTicketAuth(opts.MintTicket, hubCAs), nil, nil
}

func serveConnectProxy(ctx context.Context, opts ProxyOptions, client *tunnelclient.Client, ln net.Listener, log *slog.Logger) error {
	proxy := tunnelclient.NewConnectProxy(client, tunnelclient.ProxyConfig{
		AllowedDomains: opts.AllowedDomains,
		Channel:        proto.ChannelData,
		Logger:         log,
	})
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- proxy.Serve(ln)
	}()

	addr := ln.Addr().String()
	if opts.Out != nil {
		fmt.Fprintf(opts.Out, "wxnet CONNECT proxy listening on http://%s (allowed: %s)\n", addr, strings.Join(opts.AllowedDomains, ", "))
	}
	if opts.OnReady != nil {
		opts.OnReady(addr)
	}

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-serveDone:
	}
	_ = proxy.Close()
	return serveErr
}
