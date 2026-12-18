package cmd

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/westyxdev/nexus-cli/internal/devbroker"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
	"github.com/westyxdev/nexus-cli/internal/projectdetect"
	"github.com/westyxdev/nexus-cli/internal/runner"
)

// devBrokerEnv carries the session broker's URL, secret included, to the dev server's proxy.
const devBrokerEnv = "WESTYX_DEV_BROKER"

// devRunBroker starts the session broker for a frontend target, or returns nil for any other.
func devRunBroker(env *Env, target devRunTarget) (*devbroker.Broker, error) {
	if target.Endpoint == "" || !devRunIsFrontend(env, target) {
		return nil, nil
	}
	if file := devRunProxyMissing(env.CWD); file != "" {
		fmt.Fprintf(env.Err, "⚠ %s has no /__westyx proxy - the browser SDK cannot reach its session; run 'westyx dev setup'\n", file)
	}
	broker, err := devbroker.Start(target.Name, target.Endpoint, func() ([]devcreds.Entry, error) {
		entries, err := devcreds.Load(env.CredsDir)
		if err != nil {
			return nil, err
		}
		return devcreds.FilterByProfile(entries, env.Profile), nil
	}, time.Now)
	if err != nil {
		return nil, fmt.Errorf("start the dev session broker: %w", err)
	}
	return broker, nil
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
