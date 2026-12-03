package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/output"
	"github.com/westyxdev/nexus-cli/internal/projectconfig"
)

var tenantCmd = &cobra.Command{
	Use:   "tenant",
	Short: "Manage tenants",
}

var tenantListCmd = &cobra.Command{
	Use:   "list",
	Short: "List available tenants",
	Args:  noArgs(""),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunTenantList(cmd.Context(), env)
	},
}

var tenantSetCmd = &cobra.Command{
	Use:   "set <id|name>",
	Short: "Set the active tenant",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunTenantSet(cmd.Context(), env, args[0])
	},
}

func init() {
	tenantCmd.AddCommand(tenantListCmd, tenantSetCmd)
	rootCmd.AddCommand(tenantCmd)
}

// RunTenantList is the testable entry point for westyx tenant list.
func RunTenantList(ctx context.Context, env *Env) error {
	tenants, err := env.Client.GetTenants(ctx)
	if err != nil {
		return err
	}
	return output.Print(env.Out, "ID\tNAME\tROLE\tACTIVE", output.WrapTenants(tenants), env.Format, env.TenantID)
}

// RunTenantSet is the testable entry point for westyx tenant set.
func RunTenantSet(ctx context.Context, env *Env, arg string) error {
	tenants, err := env.Client.GetTenants(ctx)
	if err != nil {
		return err
	}

	resolved, err := api.ResolveArg(arg, tenants)
	if err != nil {
		return err
	}

	cfg, err := env.Store.Load()
	if err != nil {
		return err
	}

	if cfg.Context.Tenant.ID != resolved.ID {
		cfg.Context.Project = config.NamedRef{}
	}
	cfg.Context.Tenant = config.NamedRef{ID: resolved.ID, Name: resolved.Name}

	if err := env.Store.Save(cfg); err != nil {
		return err
	}

	if err := projectConfigUpdate(env, func(c projectconfig.Config) projectconfig.Config {
		// The project follows the global context, which a tenant change clears:
		// a project of another tenant must not stay in the workspace.
		return projectconfig.Config{
			Tenant: resolved.ID, TenantName: resolved.Name,
			Project: cfg.Context.Project.ID, ProjectName: cfg.Context.Project.Name,
			Environment: c.Environment,
		}
	}); err != nil {
		return err
	}

	if !env.Quiet {
		fmt.Fprintf(env.Out, "✓ Active tenant set to: %s (%s)\n", resolved.Name, resolved.ID)
	}
	return nil
}
