package cmd

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/westyxdev/nexus-cli/internal/httpclient"
	"github.com/westyxdev/wxnet/pkg/proto"
	"github.com/westyxdev/wxnet/pkg/tunnelclient"
)

const (
	closedNetworkEnv = "WESTYX_CLOSED_NETWORK"
	proxyPortEnv     = "WESTYX_PROXY_PORT"
	caCertEnv        = "WESTYX_CA_CERT"
)

func envTicketMinter(env *Env) httpclient.TicketMinter {
	if env != nil && env.TicketMinter != nil {
		return env.TicketMinter
	}
	if env != nil && env.Client != nil {
		return func(ctx context.Context) (string, error) {
			tok, _, err := env.Client.MintTunnelToken(ctx)
			return tok, err
		}
	}
	return nil
}

// startDevRunTunnelClient creates a dedicated wxnet tunnel client bound to
// context.WithoutCancel(ctx) so it stays alive during child SIGTERM shutdown.
// Only workload certs (non-wildcard slugs) may use mTLS on ChannelData; admin_cli
// certs fall back to short-lived data-plane tickets.
func startDevRunTunnelClient(ctx context.Context, env *Env) (*tunnelclient.Client, func(), error) {
	wsURL, httpBaseURL, err := httpclient.NormalizeHubURL(env.HubURL)
	if err != nil {
		return nil, nil, err
	}
	hubCAs, err := httpclient.LoadCAPool(env.HubCACert, false)
	if err != nil {
		return nil, nil, err
	}

	log := httpclient.NewWarnLogger(env.Err)
	// Keep the tunnel alive across SIGINT/SIGTERM until cmd.Wait() finishes.
	tunnelCtx, cancelTunnel := context.WithCancel(context.WithoutCancel(ctx))

	var clientRef *tunnelclient.Client
	auth, rotator, err := resolveDevRunTunnelAuth(tunnelCtx, env, httpBaseURL, hubCAs, log, func() *tunnelclient.Client { return clientRef })
	if err != nil {
		cancelTunnel()
		return nil, nil, err
	}

	client, err := tunnelclient.New(tunnelclient.Config{
		HubURL:      wsURL,
		ConnectorID: env.ConnectorID,
		Auth:        auth,
		Logger:      log,
	})
	if err != nil {
		cancelTunnel()
		return nil, nil, err
	}
	clientRef = client
	if err := client.Start(tunnelCtx); err != nil {
		cancelTunnel()
		return nil, nil, fmt.Errorf("connect to wxnet-hub: %w", err)
	}

	rotatorDone := make(chan struct{})
	if rotator != nil {
		go func() {
			defer close(rotatorDone)
			rotator.Run(tunnelCtx)
		}()
	} else {
		close(rotatorDone)
	}

	cleanup := func() {
		cancelTunnel()
		<-rotatorDone
		_ = client.Close()
	}
	return client, cleanup, nil
}

func resolveDevRunTunnelAuth(ctx context.Context, env *Env, httpBaseURL string, hubCAs *x509.CertPool, log *slog.Logger, getClient func() *tunnelclient.Client) (tunnelclient.AuthProvider, *tunnelclient.CertRotator, error) {
	if env.Store != nil {
		if certFile, keyFile, _, pathErr := env.Store.TunnelCertPaths(); pathErr == nil && certFile != "" && keyFile != "" {
			if info, certErr := httpclient.InspectClientCert(certFile, keyFile); certErr == nil && info.CanUseDataChannel() {
				info = httpclient.RenewCertIfDue(ctx, info, httpclient.RenewOptions{
					HTTPBaseURL: httpBaseURL,
					ConnectorID: env.ConnectorID,
					CertPath:    certFile,
					KeyPath:     keyFile,
					HubCAs:      hubCAs,
					Logger:      log,
				})
				onRotated := httpclient.NewCertRotationHandler(certFile, keyFile, info.Leaf.SerialNumber.Text(16), getClient, log)
				rotator := tunnelclient.NewCertRotator(httpBaseURL, env.ConnectorID, info.Certificate, hubCAs, onRotated, log)
				return &tunnelclient.MTLSAuth{GetClientCert: rotator.GetCertificate, RootCAs: hubCAs}, rotator, nil
			}
		}
	}
	minter := envTicketMinter(env)
	if minter == nil {
		return nil, nil, errors.New("wxnet tunnel requires an enrolled workload certificate or authenticated API client to mint tickets")
	}
	return httpclient.NewTicketAuth(minter, hubCAs), nil, nil
}

// devRunEphemeralProxy starts a 127.0.0.1:0 CONNECT proxy scoped strictly to
// target.Endpoint's hostname for non-loopback backend scripts when hub_url is active.
func devRunEphemeralProxy(ctx context.Context, env *Env, target devRunTarget) (extraEnv []string, cleanup func(), err error) {
	if strings.TrimSpace(env.HubURL) == "" || target.Endpoint == "" || devRunIsFrontend(env, target) {
		return nil, nil, nil
	}
	targetHost := httpclient.HostFromURL(target.Endpoint)
	if targetHost == "" || httpclient.IsLoopbackHost(targetHost) {
		return nil, nil, nil
	}
	if net.ParseIP(targetHost) != nil {
		return nil, nil, fmt.Errorf("cannot start wxnet dev proxy for IP-literal endpoint %q", target.Endpoint)
	}

	log := httpclient.NewWarnLogger(env.Err)
	client, closeClient, err := startDevRunTunnelClient(ctx, env)
	if err != nil {
		if target.FromCredential {
			fmt.Fprintf(env.Err, "⚠ Could not start wxnet tunnel (%v) - running without proxy in offline mode\n", err)
			return nil, nil, nil
		}
		return nil, nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		closeClient()
		return nil, nil, fmt.Errorf("bind ephemeral wxnet proxy: %w", err)
	}
	proxy := tunnelclient.NewConnectProxy(client, tunnelclient.ProxyConfig{
		AllowedDomains: []string{targetHost},
		Channel:        proto.ChannelData,
		Logger:         log,
	})
	go func() {
		_ = proxy.Serve(ln)
	}()

	port := ln.Addr().(*net.TCPAddr).Port
	extraEnv = []string{
		closedNetworkEnv + "=true",
		proxyPortEnv + "=" + strconv.Itoa(port),
	}
	if strings.TrimSpace(env.CACertFile) != "" {
		extraEnv = append(extraEnv, caCertEnv+"="+env.CACertFile)
	}
	cleanup = func() {
		_ = proxy.Close()
		time.Sleep(proxyDrainWait)
		closeClient()
	}
	return extraEnv, cleanup, nil
}
