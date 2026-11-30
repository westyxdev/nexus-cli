package cmd

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/output"
	"github.com/westyxdev/nexus-cli/internal/projectconfig"
)

const environmentHeader = "NAME\tACTIVE"

// EnvironmentAPI is the read seam environment list/set depend on.
type EnvironmentAPI interface {
	ListEnvironments(ctx context.Context, projectID string) (api.ProjectEnvironments, error)
}

var environmentCmd = &cobra.Command{
	Use:   "environment",
	Short: "Manage the active default environment",
}

var environmentListCmd = &cobra.Command{
	Use:   "list",
	Short: "List environments allowed for the active project's tier",
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunEnvironmentList(cmd.Context(), env, env.Client)
	},
}

// RunEnvironmentList prints the project's tier (table format only - a
// preface line would break json/plain parsing) and its allowed environments,
// marking whichever one is currently active - from any resolution tier, not
// only a persisted default, since the point of this command is showing the
// full picture (see noticeIfDefaultEnvironment for the narrower "only warn
// about a persisted default" case other commands use).
func RunEnvironmentList(ctx context.Context, env *Env, eapi EnvironmentAPI) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	envs, err := eapi.ListEnvironments(ctx, env.ProjectID)
	if err != nil {
		return err
	}
	if env.Format == "table" {
		fmt.Fprintf(env.Out, "TIER: %s\n\n", envs.Tier)
	}
	return output.Print(env.Out, environmentHeader, output.WrapEnvironments(envs.Tier, envs.AllowedEnvironments), env.Format, env.Environment)
}

var environmentSetCmd = &cobra.Command{
	Use:   "set <name|all>",
	Short: `Set the active default environment ("all" clears it)`,
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunEnvironmentSet(cmd.Context(), env, env.Client, args[0])
	},
}

// RunEnvironmentSet validates name against the project's allowed
// environments - unless name is "all", which clears the persisted default
// (an absent value resolves identically, see resolveEnvironment; "all" is
// purely a legible, explicit way to ask for that, and to undo a previous
// set). On success it persists the choice: the global config store, and -
// with the existing confirmation prompt - the .westyx/config workspace
// block, exactly like project set / tenant set already do.
func RunEnvironmentSet(ctx context.Context, env *Env, eapi EnvironmentAPI, name string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}

	clearing := strings.EqualFold(name, "all")
	if !clearing {
		envs, err := eapi.ListEnvironments(ctx, env.ProjectID)
		if err != nil {
			return err
		}
		if !slices.Contains(envs.AllowedEnvironments, name) {
			return clierror.ErrUsage(fmt.Sprintf(
				"%q is not an allowed environment for this project's tier (%s) - run 'westyx environment list' to see options",
				name, envs.Tier))
		}
	}
	persisted := name
	if clearing {
		persisted = ""
	}

	cfg, err := env.Store.Load()
	if err != nil {
		return err
	}
	cfg.Context.Environment = persisted
	if err := env.Store.Save(cfg); err != nil {
		return err
	}

	if err := projectConfigUpdate(env, func(c projectconfig.Config) projectconfig.Config {
		return projectconfig.Config{Tenant: c.Tenant, Project: c.Project, Environment: persisted}
	}); err != nil {
		return err
	}

	if !env.Quiet {
		if clearing {
			fmt.Fprintln(env.Out, "✓ Active environment cleared - commands default to every environment unless --env is given")
		} else {
			fmt.Fprintf(env.Out, "✓ Active environment set to: %s\n", name)
		}
	}
	return nil
}

func init() {
	environmentCmd.AddCommand(environmentListCmd, environmentSetCmd)
	rootCmd.AddCommand(environmentCmd)
}
