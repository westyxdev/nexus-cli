package cmd

import (
	"cmp"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/westyxdev/nexus-cli/internal/devbroker"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
	"github.com/westyxdev/nexus-cli/internal/httpclient"
	"github.com/westyxdev/nexus-cli/internal/projectdetect"
	"github.com/westyxdev/nexus-cli/internal/runner"
	"github.com/westyxdev/wxnet/pkg/proto"
)

// devBrokerEnv carries the session broker's URL, secret included, to the dev server's proxy.
const devBrokerEnv = "WESTYX_DEV_BROKER"

// devRunBroker starts the session broker for a frontend target, or returns nil for any other.
// When hub_url is active, it attaches a dedicated tunnel upstream transport and returns a
// cleanup function that closes the broker before closing the underlying tunnel client.
func devRunBroker(ctx context.Context, env *Env, target devRunTarget) (*devbroker.Broker, func(), error) {
	if target.Endpoint == "" || !devRunIsFrontend(env, target) {
		return nil, nil, nil
	}
	if file := devRunProxyMissing(env.CWD); file != "" {
		fmt.Fprintf(env.Err, "⚠ %s has no /__westyx proxy - the browser SDK cannot reach its session; run 'westyx dev setup'\n", file)
	}

	tunnelUpstream, closeTunnel, err := setupDevRunBrokerTunnel(ctx, env, target)
	if err != nil {
		return nil, nil, err
	}

	broker, err := devbroker.StartWithOptions(devbroker.Options{
		ServiceName: target.Name,
		Endpoint:    target.Endpoint,
		Lookup: func() ([]devcreds.Entry, error) {
			entries, err := devcreds.Load(env.CredsDir)
			if err != nil {
				return nil, err
			}
			return devcreds.FilterByProfile(entries, env.Profile), nil
		},
		Now:            time.Now,
		TunnelUpstream: tunnelUpstream,
	})
	if err != nil {
		if closeTunnel != nil {
			closeTunnel()
		}
		return nil, nil, fmt.Errorf("start the dev session broker: %w", err)
	}
	cleanup := func() {
		// Always close broker (canceling active SSE streams) before closing tunnelclient.
		_ = broker.Close()
		if closeTunnel != nil {
			closeTunnel()
		}
	}
	return broker, cleanup, nil
}

func setupDevRunBrokerTunnel(ctx context.Context, env *Env, target devRunTarget) (*http.Transport, func(), error) {
	targetHost := httpclient.HostFromURL(target.Endpoint)
	if strings.TrimSpace(env.HubURL) == "" || targetHost == "" || httpclient.IsLoopbackHost(targetHost) {
		return nil, nil, nil
	}
	rootCAs, err := httpclient.LoadCAPool(env.CACertFile, true)
	if err != nil {
		return nil, nil, err
	}
	client, closeClient, err := startDevRunTunnelClient(ctx, env)
	if err != nil {
		if target.FromCredential {
			fmt.Fprintf(env.Err, "⚠ Could not start wxnet tunnel (%v) - running dev broker without tunnel proxy in offline mode\n", err)
			return nil, nil, nil
		}
		return nil, nil, err
	}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13,
			RootCAs:    rootCAs,
		},
		DialContext: func(dialCtx context.Context, _, addr string) (net.Conn, error) {
			host := addr
			if h, _, splitErr := net.SplitHostPort(addr); splitErr == nil {
				host = h
			}
			return client.DialTunnel(dialCtx, proto.ChannelData, host)
		},
	}
	return tr, func() {
		tr.CloseIdleConnections()
		closeClient()
	}, nil
}

// devRunSupervisor is the injected runFn, or runner.RunScript.
func devRunSupervisor(runFn func(base, extra []string, command string) error) func(base, extra []string, command string) error {
	if runFn == nil {
		return runner.RunScript
	}
	return runFn
}

// devRunIsFrontend is the service's kind ("mobile" returns false so the browser broker never starts);
// a credential from an older CLI records none, and then a recognised browser framework decides.
func devRunIsFrontend(env *Env, target devRunTarget) bool {
	if target.Kind != "" {
		return target.Kind == "frontend"
	}
	project, err := projectdetect.Detect(env.CWD)
	return err == nil && project.Framework != projectdetect.FrameworkNone
}

// devRunProxyMissing names the dev-server config that does not forward /__westyx, or "".
func devRunProxyMissing(dir string) string {
	project, err := projectdetect.Detect(dir)
	if err != nil {
		return ""
	}
	switch project.Framework {
	case projectdetect.FrameworkAngular:
		raw, err := os.ReadFile(filepath.Join(dir, angularConfigFile))
		if err != nil {
			return angularConfigFile
		}
		serve, reason := findAngularServe(raw)
		if reason != "" || serve.proxyConfig == "" {
			return angularConfigFile
		}
		return missingMarker(dir, serve.proxyConfig)
	case projectdetect.FrameworkVite:
		return missingMarker(dir, cmp.Or(project.FrameworkConfig, "vite.config.ts"))
	case projectdetect.FrameworkNext:
		return missingMarker(dir, cmp.Or(project.FrameworkConfig, "next.config.mjs"))
	default:
		return ""
	}
}

func missingMarker(dir, file string) string {
	if fileContains(filepath.Join(dir, file), proxyMarker) {
		return ""
	}
	return file
}
