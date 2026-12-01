package cmd

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/output"
	"github.com/westyxdev/nexus-cli/internal/projectconfig"
)

const (
	environmentHeader         = "NAME\tACTIVE"
	environmentDetailedHeader = "SLUG\tNAME\tLEVEL\tCLASS\tACTIVE"
)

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
	Short: "List environments configured for the active project",
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunEnvironmentList(cmd.Context(), env, env.Client)
	},
}

func formatEnvironmentQuota(count, limit int) string {
	if limit < 0 {
		return fmt.Sprintf("%d/unlimited", count)
	}
	return fmt.Sprintf("%d/%d", count, limit)
}

func printEnvironmentPreface(w io.Writer, envs api.ProjectEnvironments) {
	fmt.Fprintf(w, "TIER: %s\n", envs.Tier)
	if envs.MaxEnvironments != 0 {
		fmt.Fprintf(w, "ENVIRONMENTS: %s\n", formatEnvironmentQuota(len(envs.Environments), envs.MaxEnvironments))
	}
	fmt.Fprintln(w)
}

// RunEnvironmentList prints the project's tier and quota (table format only -
// preface lines would break json/plain parsing) and its environments, marking
// whichever one is currently active from any resolution tier.
func RunEnvironmentList(ctx context.Context, env *Env, eapi EnvironmentAPI) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	envs, err := eapi.ListEnvironments(ctx, env.ProjectID)
	if err != nil {
		return err
	}
	if env.Format == "table" {
		printEnvironmentPreface(env.Out, envs)
	}
	if len(envs.Environments) > 0 {
		rows := output.WrapProjectEnvironments(envs.Tier, envs.Environments, envs.AllowedEnvironments)
		if len(rows) == 0 && env.Format == "table" {
			fmt.Fprintln(env.Out, "No environments configured for this project.")
			return nil
		}
		return output.Print(env.Out, environmentDetailedHeader, rows, env.Format, env.Environment)
	}
	if len(envs.AllowedEnvironments) == 0 && env.Format == "table" {
		fmt.Fprintln(env.Out, "No environments configured for this project.")
		return nil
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
				"%q is not an enabled environment in this project - run 'westyx environment list' to see options",
				name))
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
