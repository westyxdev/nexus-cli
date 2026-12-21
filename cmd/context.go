package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/projectconfig"
)

// resolvedContextValue pairs a resolved context value (and optional display
// name from global config) with the tier that produced it.
type resolvedContextValue struct {
	Value  string
	Name   string
	Source environmentSource
}

// resolveContext returns the active tenant and project IDs by applying the
// priority chain: flag → env var → .westyx/config workspace → global config.
// When WESTYX_TOKEN is set, the global config layer is skipped.
func resolveContext(cmd *cobra.Command, store *config.Store, cwd string) (tenantID, projectID string) {
	tenant, project := resolveContextWithSource(cmd, store, cwd)
	return tenant.Value, project.Value
}

// resolveContextWithSource returns the active tenant and project along with the
// configuration tier that provided each value.
func resolveContextWithSource(cmd *cobra.Command, store *config.Store, cwd string) (tenant, project resolvedContextValue) {
	tenant, project = resolveTenantTierWithSource(cmd, store, cwd)
	if cmd != nil {
		if v, _ := cmd.Flags().GetString("project"); v != "" {
			return tenant, resolvedContextValue{Value: v, Source: envSourceFlag}
		}
	}
	if v := os.Getenv("WESTYX_PROJECT"); v != "" {
		return tenant, resolvedContextValue{Value: v, Source: envSourceEnvVar}
	}
	return tenant, project
}

func resolveTenantTierWithSource(cmd *cobra.Command, store *config.Store, cwd string) (tenant, project resolvedContextValue) {
	// 1. --tenant flag
	if cmd != nil {
		if v, _ := cmd.Flags().GetString("tenant"); v != "" {
			return resolvedContextValue{Value: v, Source: envSourceFlag}, resolvedContextValue{}
		}
	}
	// 2. Env var
	if v := os.Getenv("WESTYX_TENANT"); v != "" {
		return resolvedContextValue{Value: v, Source: envSourceEnvVar}, resolvedContextValue{}
	}
	// 3. .westyx/config workspace block
	if wsTenant, wsProject, ok := workspaceTenantTier(cwd); ok {
		return wsTenant, wsProject
	}
	// 4. Global config (skipped when WESTYX_TOKEN is set)
	if os.Getenv("WESTYX_TOKEN") != "" {
		return resolvedContextValue{}, resolvedContextValue{}
	}
	return globalTenantTier(store)
}

func workspaceTenantTier(cwd string) (tenant, project resolvedContextValue, ok bool) {
	if cwd == "" {
		return resolvedContextValue{}, resolvedContextValue{}, false
	}
	cfg, err := projectconfig.Parse(workspaceConfigPath(cwd))
	if err != nil || cfg.Tenant == "" {
		return resolvedContextValue{}, resolvedContextValue{}, false
	}
	tenant = resolvedContextValue{Value: cfg.Tenant, Source: envSourceWorkspace}
	if cfg.Project != "" {
		project = resolvedContextValue{Value: cfg.Project, Source: envSourceWorkspace}
	}
	return tenant, project, true
}

func globalTenantTier(store *config.Store) (tenant, project resolvedContextValue) {
	if store == nil {
		return resolvedContextValue{}, resolvedContextValue{}
	}
	cfg, err := store.Load()
	if err != nil {
		return resolvedContextValue{}, resolvedContextValue{}
	}
	if cfg.Context.Tenant.ID != "" {
		tenant = resolvedContextValue{
			Value:  cfg.Context.Tenant.ID,
			Name:   cfg.Context.Tenant.Name,
			Source: envSourceGlobal,
		}
	}
	if cfg.Context.Project.ID != "" {
		project = resolvedContextValue{
			Value:  cfg.Context.Project.ID,
			Name:   cfg.Context.Project.Name,
			Source: envSourceGlobal,
		}
	}
	return tenant, project
}

// environmentSource names which tier resolveEnvironment matched, so callers
// can decide whether the result needs a notice (see noticeIfDefaultEnvironment).
type environmentSource string

const (
	envSourceNone      environmentSource = ""
	envSourceFlag      environmentSource = "flag"
	envSourceEnvVar    environmentSource = "envvar"
	envSourceWorkspace environmentSource = "workspace"
	envSourceGlobal    environmentSource = "global"
)

// resolveEnvironment returns the active environment and which tier produced
// it, applying the same shaped priority chain as resolveContext: a command's
// own --env flag (only commands that register one see a match here; others
// silently fall through) → WESTYX_ENV → .westyx/config workspace →
// global config's persisted default → "" (server resolves the caller's
// personal dev environment). Global config is skipped when WESTYX_TOKEN is
// set, same reasoning as resolveContext: that tier is developer-machine
// state, not appropriate for CI/CD.
func resolveEnvironment(cmd *cobra.Command, store *config.Store, cwd string) (string, environmentSource) {
	if cmd != nil {
		if v, _ := cmd.Flags().GetString("env"); v != "" {
			return v, envSourceFlag
		}
	}
	if v := os.Getenv("WESTYX_ENV"); v != "" {
		return v, envSourceEnvVar
	}
	if cwd != "" {
		if cfg, err := projectconfig.Parse(workspaceConfigPath(cwd)); err == nil {
			if cfg.Environment != "" {
				return cfg.Environment, envSourceWorkspace
			}
		}
	}
	if os.Getenv("WESTYX_TOKEN") != "" {
		return "", envSourceNone
	}
	if store != nil {
		cfg, err := store.Load()
		if err == nil && cfg.Context.Environment != "" {
			return cfg.Context.Environment, envSourceGlobal
		}
	}
	return "", envSourceNone
}

// noticeIfDefaultEnvironment prints a one-line notice to env.Err when
// env.Environment came from a persisted default (.westyx/config or the
// global config) rather than something the user typed or exported this
// invocation - so a persisted default never silently narrows a command's
// scope without the user seeing it. No-op for "flag"/"envvar" (already
// visible in what the user ran), for --quiet, and when no environment
// resolved at all. Printed to Err (not Out) so it never lands in --format
// json/plain output that might be piped.
func noticeIfDefaultEnvironment(env *Env) {
	if env.Quiet || env.Environment == "" {
		return
	}
	if env.EnvironmentSource != envSourceWorkspace && env.EnvironmentSource != envSourceGlobal {
		return
	}
	fmt.Fprintf(env.Err, "using default environment %q (run 'westyx environment set all' to clear)\n", env.Environment)
}

// noticeIfDefaultEnvironmentForArg is noticeIfDefaultEnvironment for a command
// whose id-or-name argument decides whether the environment is consulted at
// all: a UUID resolves directly, so the notice would announce a filter that
// had no effect - and then contradict itself by returning a service from
// another environment.
func noticeIfDefaultEnvironmentForArg(env *Env, idOrName string) {
	if _, err := uuid.Parse(idOrName); err == nil {
		return
	}
	noticeIfDefaultEnvironment(env)
}

// westyxDir is the per-project directory the CLI keeps its files in.
const westyxDir = ".westyx"

func workspaceConfigPath(cwd string) string { return filepath.Join(cwd, westyxDir, "config") }

func defaultWxPath(cwd string) string { return filepath.Join(cwd, westyxDir, ".wx") }
