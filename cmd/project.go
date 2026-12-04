package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/output"
	"github.com/westyxdev/nexus-cli/internal/projectconfig"
)

var projectCmd = &cobra.Command{
	Use:   "project",
	Short: "Manage projects",
}

var projectListCmd = &cobra.Command{
	Use:   "list",
	Short: "List available projects",
	Args:  noArgs(""),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunProjectList(cmd.Context(), env)
	},
}

var projectCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a new project",
	Long: `Create a new project in the active tenant.

By default, new projects are seeded with two environments: develop (non_prod,
Level 4) and prod (prod_grade, Level 1). Pass --no-default-envs to start with
0 environments.`,
	Args: exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		tier, _ := cmd.Flags().GetString("tier")
		noDefaultEnvs, _ := cmd.Flags().GetBool("no-default-envs")
		req := api.CreateProjectRequest{
			Name: args[0],
			Tier: tier,
		}
		if noDefaultEnvs {
			f := false
			req.CreateDefaultEnvironments = &f
		}
		return RunProjectCreate(cmd.Context(), env, req)
	},
}

var projectSetCmd = &cobra.Command{
	Use:   "set <id|name>",
	Short: "Set the active project",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}

		// Resolve --tenant: looks up name→ID via API to get both ID and Name
		// for an atomic tenant+project update. The standard resolveContext path
		// inside newEnv handles --tenant as a raw ID; this resolves it fully.
		var newTenantRef *config.NamedRef
		if tenantArg, _ := cmd.Flags().GetString("tenant"); tenantArg != "" {
			tenants, err := env.Client.GetTenants(cmd.Context())
			if err != nil {
				return err
			}
			resolved, err := api.ResolveArg(tenantArg, tenants)
			if err != nil {
				return err
			}
			env.TenantID = resolved.ID
			newTenantRef = &config.NamedRef{ID: resolved.ID, Name: resolved.Name}
		}

		return RunProjectSet(cmd.Context(), env, args[0], newTenantRef)
	},
}

var projectAuthModeCmd = &cobra.Command{
	Use:   "auth-mode <api_key|wif>",
	Short: "Set the active project's authentication mode",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunProjectAuthMode(cmd.Context(), env, args[0])
	},
}

const (
	usageOverrideTenant = "Override tenant"
	errNoActiveTenant   = "no active tenant - run 'westyx tenant set <name>' or pass --tenant"
)

func init() {
	projectListCmd.Flags().String("tenant", "", usageOverrideTenant)
	projectSetCmd.Flags().String("tenant", "", usageOverrideTenant)
	projectCreateCmd.Flags().String("tenant", "", usageOverrideTenant)
	projectCreateCmd.Flags().String("tier", "", "Project tier (optional; server default if omitted)")
	projectCreateCmd.Flags().Bool("no-default-envs", false, "Create project with 0 environments instead of default develop (Level 4) and prod (Level 1)")
	projectCmd.AddCommand(projectListCmd, projectCreateCmd, projectSetCmd, projectAuthModeCmd)
	rootCmd.AddCommand(projectCmd)
}

// RunProjectAuthMode is the testable entry point for westyx project auth-mode.
func RunProjectAuthMode(ctx context.Context, env *Env, mode string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	mode = strings.TrimSpace(mode)
	if mode != "api_key" && mode != "wif" {
		return clierror.ErrUsage("auth mode must be 'api_key' or 'wif'")
	}
	res, err := env.Client.UpdateProjectAuthMode(ctx, env.ProjectID, mode)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !res.OK {
		return fmt.Errorf("✗ server rejected auth mode change to %s", mode)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(res)
		}
		if res.NoChange {
			fmt.Fprintf(env.Out, "✓ Project auth mode is already %s.\n", mode)
			return nil
		}
		fmt.Fprintf(env.Out, "✓ Project auth mode set to %s.\n", mode)
	}
	return nil
}

// RunProjectList is the testable entry point for westyx project list.
func RunProjectList(ctx context.Context, env *Env) error {
	if env.TenantID == "" {
		return clierror.ErrUsage(errNoActiveTenant)
	}

	projects, err := env.Client.GetProjects(ctx, env.TenantID)
	if err != nil {
		return err
	}

	return output.Print(env.Out, "ID\tNAME\tTIER\tACTIVE", output.WrapProjects(projects), env.Format, env.ProjectID)
}

// RunProjectCreate is the testable entry point for westyx project create.
func RunProjectCreate(ctx context.Context, env *Env, req api.CreateProjectRequest) error {
	if env.TenantID == "" {
		return clierror.ErrUsage(errNoActiveTenant)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return clierror.ErrUsage("project name is required")
	}
	req.TenantID = env.TenantID

	project, err := env.Client.CreateProject(ctx, req)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(project)
		}
		fmt.Fprintf(env.Out, "✓ Project created: %s (%s)\n", project.Name, project.ID)
		if project.Tier != "" {
			fmt.Fprintf(env.Out, "  Tier:  %s\n", project.Tier)
		}
	}
	return nil
}

// RunProjectSet is the testable entry point for westyx project set.
// newTenantRef, when non-nil, triggers an atomic tenant + project update.
func RunProjectSet(ctx context.Context, env *Env, projectArg string, newTenantRef *config.NamedRef) error {
	if env.TenantID == "" {
		return clierror.ErrUsage(errNoActiveTenant)
	}

	projects, err := env.Client.GetProjects(ctx, env.TenantID)
	if err != nil {
		return err
	}

	resolved, err := api.ResolveArg(projectArg, projects)
	if err != nil {
		return err
	}

	cfg, err := env.Store.Load()
	if err != nil {
		return err
	}

	if newTenantRef != nil {
		cfg.Context.Tenant = *newTenantRef
	}
	cfg.Context.Project = config.NamedRef{ID: resolved.ID, Name: resolved.Name}

	if err := env.Store.Save(cfg); err != nil {
		return err
	}

	if err := projectConfigUpdate(env, func(c projectconfig.Config) projectconfig.Config {
		return projectconfig.Config{
			Tenant: cfg.Context.Tenant.ID, TenantName: cfg.Context.Tenant.Name,
			Project: resolved.ID, ProjectName: resolved.Name,
			Environment: c.Environment,
		}
	}); err != nil {
		return err
	}

	if !env.Quiet {
		fmt.Fprintf(env.Out, "✓ Active project set to: %s (%s)\n", resolved.Name, resolved.ID)
	}
	return nil
}

// projectConfigUpdate prompts to update .westyx/config, applying makeConfig to
// the currently-parsed config before writing it back. It is a no-op when the
// file is absent, when quiet, or when non-interactive (no input reader).
func projectConfigUpdate(env *Env, makeConfig func(current projectconfig.Config) projectconfig.Config) error {
	westYXConfig := workspaceConfigPath(env.CWD)
	if _, err := os.Stat(westYXConfig); err != nil {
		return nil
	}
	if env.Quiet || env.In == nil {
		return nil
	}
	if !confirm("Update .westyx/config?", env.In, env.Out) {
		return nil
	}
	current, err := projectconfig.Parse(westYXConfig)
	if err != nil {
		return err
	}
	return projectconfig.Write(westYXConfig, makeConfig(current))
}
