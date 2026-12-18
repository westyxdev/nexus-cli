package cmd

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/output"
)

const (
	serviceHeader       = "ID\tNAME\tKIND\tENV\tENDPOINT\tUMBRELLA"
	serviceKindBackend  = "backend"
	serviceKindFrontend = "frontend"
	serviceKindMobile   = "mobile"
)

// ServiceAPI is the seam the service commands depend on. *api.Client
// satisfies it; tests substitute a fake.
type ServiceAPI interface {
	ListServices(ctx context.Context, projectID, environment string) ([]api.Service, error)
	GetService(ctx context.Context, idOrName, projectID, environment string) (api.Service, error)
	CreateService(ctx context.Context, req api.NewServiceRequest) (api.ServiceCreated, error)
	DeleteService(ctx context.Context, serviceID string) error
}

var serviceCmd = &cobra.Command{
	Use:   "service",
	Short: "Manage services",
}

var serviceListCmd = &cobra.Command{
	Use:   "list",
	Short: "List services",
	Args:  noArgs("use --env <name> to filter by environment"),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		noticeIfDefaultEnvironment(env)
		return RunServiceList(cmd.Context(), env, env.Client, env.Environment)
	},
}

// RunServiceList lists a project's services, optionally narrowed to one
// environment. Unlike snapshot list, filtering happens server-side - the
// services endpoint already accepts an env query param.
func RunServiceList(ctx context.Context, env *Env, sapi ServiceAPI, envFilter string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	services, err := sapi.ListServices(ctx, env.ProjectID, envFilter)
	if err != nil {
		return err
	}
	return output.Print(env.Out, serviceHeader, output.WrapServices(services), env.Format, "")
}

var serviceGetCmd = &cobra.Command{
	Use:   "get <id|name>",
	Short: "Show one service's details",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		noticeIfDefaultEnvironmentForArg(env, args[0])
		return RunServiceGet(cmd.Context(), env, env.Client, args[0], env.Environment)
	},
}

// RunServiceGet resolves and prints a single service. idOrName follows the
// same resolution rule every --service flag already uses: a UUID resolves
// directly and ignores envFilter; a name is matched by listing, and envFilter
// disambiguates a same-named service across environments.
func RunServiceGet(ctx context.Context, env *Env, sapi ServiceAPI, idOrName, envFilter string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	svc, err := sapi.GetService(ctx, idOrName, env.ProjectID, envFilter)
	if err != nil {
		return err
	}
	if env.Format == "json" {
		return json.NewEncoder(env.Out).Encode(svc)
	}
	return output.Print(env.Out, serviceHeader, output.WrapServices([]api.Service{svc}), env.Format, "")
}

var serviceCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a service",
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		name, _ := cmd.Flags().GetString("name")
		kind, _ := cmd.Flags().GetString("kind")
		description, _ := cmd.Flags().GetString("description")
		authMode, _ := cmd.Flags().GetString("auth-mode")
		umbrella, _ := cmd.Flags().GetBool("umbrella")
		noticeIfDefaultEnvironment(env)
		return RunServiceCreate(cmd.Context(), env, env.Client, api.NewServiceRequest{
			Name:        name,
			Env:         env.Environment,
			Kind:        kind,
			Description: description,
			AuthMode:    authMode,
			IsUmbrella:  umbrella,
		})
	},
}

func validateServiceFormat(format string) error {
	switch format {
	case "", "table", "json", "plain":
		return nil
	default:
		return clierror.ErrUsage(fmt.Sprintf("unknown format %q: must be table, json, or plain", format))
	}
}

// RunServiceCreate creates a service. Tier limits, WIF prerequisites and
// name collisions are the server's call - its message is surfaced as-is
// rather than re-derived here.
func RunServiceCreate(ctx context.Context, env *Env, sapi ServiceAPI, req api.NewServiceRequest) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	if req.Name == "" {
		return clierror.ErrUsage("--name is required")
	}
	if req.Env == "" {
		return clierror.ErrUsage("--env is required (or set a default with 'westyx environment set <name>')")
	}
	req.ProjectID = env.ProjectID

	svc, err := sapi.CreateService(ctx, req)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(svc)
		}
		printServiceCreated(env, svc)
	}
	return nil
}

func printServiceCreated(env *Env, svc api.ServiceCreated) {
	fmt.Fprintf(env.Out, "✓ Service created: %s %q\n", svc.ID, svc.Name)
	fmt.Fprintf(env.Out, "  Kind:      %s\n", svc.Kind)
	fmt.Fprintf(env.Out, "  Env:       %s\n", svc.Env)
	fmt.Fprintf(env.Out, "  Umbrella:  %s\n", yesNo(svc.IsUmbrella))
}

var serviceDeleteCmd = &cobra.Command{
	Use:   "delete <id|name>",
	Short: "Delete a service and everything scoped to it",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		yes, _ := cmd.Flags().GetBool("yes")
		noticeIfDefaultEnvironmentForArg(env, args[0])
		return RunServiceDelete(cmd.Context(), env, env.Client, args[0], env.Environment, yes)
	},
}

// RunServiceDelete deletes a service after a confirmation gate (skipped with
// yes=true). idOrName resolves the same way every --service flag does, so the
// gate can name the service rather than echo back what was typed. Deleting an
// umbrella that still has services linked to it is refused server-side.
func RunServiceDelete(ctx context.Context, env *Env, sapi ServiceAPI, idOrName, envFilter string, yes bool) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	svc, err := sapi.GetService(ctx, idOrName, env.ProjectID, envFilter)
	if err != nil {
		return err
	}
	promptOut := env.Out
	if env.Format == "json" && env.Err != nil {
		promptOut = env.Err
	}
	proceed, gerr := Gate(env.In, promptOut, GateOpts{
		Yes:         yes,
		Default:     false,
		Prompt:      fmt.Sprintf("Delete service %s and all its secrets, configs, flags and keys?", svc.Name),
		NoTTYReason: fmt.Sprintf("Refusing to delete service %s without --yes.", svc.Name),
	})
	if gerr != nil {
		return gerr
	}
	if !proceed {
		return nil
	}
	if err := sapi.DeleteService(ctx, svc.ID); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Env     string `json:"env,omitempty"`
				Deleted bool   `json:"deleted"`
			}{
				ID:      svc.ID,
				Name:    svc.Name,
				Env:     svc.Env,
				Deleted: true,
			})
		}
		fmt.Fprintf(env.Out, "✓ Service %s deleted.\n", svc.Name)
	}
	return nil
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func init() {
	serviceListCmd.Flags().String("env", "", "Filter by environment")
	serviceGetCmd.Flags().String("env", "", "Disambiguate a name that exists in multiple environments")

	serviceCreateCmd.Flags().String("name", "", "Service name (required)")
	serviceCreateCmd.Flags().String("env", "", "Environment the service belongs to (required)")
	serviceCreateCmd.Flags().String("kind", "", "Service kind: backend (default), frontend, mobile, or shared (with --umbrella)")
	serviceCreateCmd.Flags().String("description", "", "Description, max 500 characters")
	serviceCreateCmd.Flags().String("auth-mode", "", "Authentication mode: api_key (default) or wif")
	serviceCreateCmd.Flags().Bool("umbrella", false, "Create an umbrella service (shared config parent)")

	serviceDeleteCmd.Flags().Bool("yes", false, "Skip the confirmation prompt")
	serviceDeleteCmd.Flags().String("env", "", "Disambiguate a name that exists in multiple environments")

	serviceCmd.AddCommand(serviceListCmd, serviceGetCmd, serviceCreateCmd, serviceDeleteCmd)
	rootCmd.AddCommand(serviceCmd)
}
