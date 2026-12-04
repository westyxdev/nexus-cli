package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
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

var tenantCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a new tenant",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		billingEmail, _ := cmd.Flags().GetString("billing-email")
		currency, _ := cmd.Flags().GetString("currency")
		country, _ := cmd.Flags().GetString("country")
		proceedDespiteSoft, _ := cmd.Flags().GetBool("proceed-despite-soft")
		return RunTenantCreate(cmd.Context(), env, api.CreateTenantRequest{
			Name:               args[0],
			BillingEmail:       billingEmail,
			BillingCurrency:    currency,
			BillingCountry:     country,
			ProceedDespiteSoft: proceedDespiteSoft,
		})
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
	tenantCreateCmd.Flags().String("billing-email", "", "Billing email address (defaults to your account email)")
	tenantCreateCmd.Flags().String("currency", "", "Billing currency: EUR or USD (server default if omitted)")
	tenantCreateCmd.Flags().String("country", "", "Billing country (ISO 3166-1 alpha-2, optional)")
	tenantCreateCmd.Flags().Bool("proceed-despite-soft", false, "Proceed if another tenant shares your email domain")
	tenantCmd.AddCommand(tenantListCmd, tenantCreateCmd, tenantSetCmd)
	rootCmd.AddCommand(tenantCmd)
}

// RunTenantCreate is the testable entry point for westyx tenant create.
func RunTenantCreate(ctx context.Context, env *Env, req api.CreateTenantRequest) error {
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return clierror.ErrUsage("tenant name is required")
	}
	if req.BillingCurrency != "" {
		req.BillingCurrency = strings.ToUpper(strings.TrimSpace(req.BillingCurrency))
		if req.BillingCurrency != "EUR" && req.BillingCurrency != "USD" {
			return clierror.ErrUsage("--currency must be EUR or USD")
		}
	}

	created, err := env.Client.CreateTenant(ctx, req)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(created)
		}
		fmt.Fprintf(env.Out, "✓ Tenant created: %s (%s)\n", created.Name, created.ID)
		if created.BillingCurrency != "" {
			fmt.Fprintf(env.Out, "  Currency: %s\n", created.BillingCurrency)
		}
	}
	return nil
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
