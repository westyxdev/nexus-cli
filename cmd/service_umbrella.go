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

const umbrellaListHeader = "ID\tNAME\tKIND\tENV"

// ServiceUmbrellaAPI is the seam the `service umbrella` commands depend on.
type ServiceUmbrellaAPI interface {
	ListServices(ctx context.Context, projectID, environment string) ([]api.Service, error)
	GetService(ctx context.Context, idOrName, projectID, environment string) (api.Service, error)
	LinkUmbrella(ctx context.Context, serviceID, umbrellaID string) error
	UnlinkUmbrella(ctx context.Context, serviceID, umbrellaID string) error
}

var serviceUmbrellaCmd = &cobra.Command{
	Use:   "umbrella",
	Short: "Manage umbrella links for a service",
}

var serviceUmbrellaListCmd = &cobra.Command{
	Use:   "list <service>",
	Short: "List umbrellas linked to a service",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		noticeIfDefaultEnvironmentForArg(env, args[0])
		return RunServiceUmbrellaList(cmd.Context(), env, env.Client, args[0], env.Environment)
	},
}

// RunServiceUmbrellaList fetches GET /v1/admin/services/{id} for the resolved
// service and renders its linked umbrellas with resolved metadata.
func RunServiceUmbrellaList(ctx context.Context, env *Env, sapi ServiceUmbrellaAPI, serviceArg, envFilter string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	svc, err := sapi.GetService(ctx, serviceArg, env.ProjectID, envFilter)
	if err != nil {
		return err
	}
	// ListServices omits umbrella_ids on some endpoints; re-fetch by UUID when resolved by name.
	if !isUUID(serviceArg) {
		svc, err = sapi.GetService(ctx, svc.ID, env.ProjectID, "")
		if err != nil {
			return err
		}
	}

	umbrellas := make([]api.Service, 0, len(svc.UmbrellaIDs))
	if len(svc.UmbrellaIDs) > 0 {
		byID := make(map[string]api.Service)
		if listed, listErr := sapi.ListServices(ctx, env.ProjectID, svc.Env); listErr == nil {
			for _, item := range listed {
				byID[item.ID] = item
			}
		}
		for _, uid := range svc.UmbrellaIDs {
			if u, ok := byID[uid]; ok {
				umbrellas = append(umbrellas, u)
				continue
			}
			u, getErr := sapi.GetService(ctx, uid, env.ProjectID, "")
			if getErr != nil {
				if env.Err != nil {
					fmt.Fprintf(env.Err, "warning: could not resolve umbrella %s: %v\n", uid, getErr)
				}
				umbrellas = append(umbrellas, api.Service{ID: uid})
				continue
			}
			umbrellas = append(umbrellas, u)
		}
	}
	return output.Print(env.Out, umbrellaListHeader, output.WrapUmbrellas(umbrellas), env.Format, "")
}

var serviceUmbrellaLinkCmd = &cobra.Command{
	Use:   "link <service> <umbrella>",
	Short: "Link a service or umbrella to an own-kind or shared cross umbrella",
	Long: `Link a service (or an own-kind umbrella) to an umbrella service in the same environment.

Regular services (backend, frontend, mobile) can link directly to a same-kind
umbrella, directly to a shared cross umbrella (no intermediate umbrella needed),
or to both. Own-kind umbrellas can also link to a shared cross umbrella for
two-level inheritance.`,
	Example: `  # Link a regular service directly to a shared cross umbrella
  westyx service umbrella link backend platform-flags

  # Link a regular service to an own-kind umbrella
  westyx service umbrella link payments be-common

  # Link an own-kind umbrella to a shared cross umbrella (two-level inheritance)
  westyx service umbrella link be-common platform-flags`,
	Args: exactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		noticeIfDefaultEnvironmentForArg(env, args[0])
		return RunServiceUmbrellaLink(cmd.Context(), env, env.Client, args[0], args[1], env.Environment)
	},
}

// RunServiceUmbrellaLink resolves both service and umbrella in envFilter and links them.
func RunServiceUmbrellaLink(ctx context.Context, env *Env, sapi ServiceUmbrellaAPI, serviceArg, umbrellaArg, envFilter string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	svc, err := sapi.GetService(ctx, serviceArg, env.ProjectID, envFilter)
	if err != nil {
		return err
	}
	umbEnv := svc.Env
	if umbEnv == "" {
		umbEnv = envFilter
	}
	umbrella, err := sapi.GetService(ctx, umbrellaArg, env.ProjectID, umbEnv)
	if err != nil {
		return err
	}
	if !umbrella.IsUmbrella {
		return clierror.ErrUsage(fmt.Sprintf("service %q is not an umbrella service", umbrella.Name))
	}
	if err := sapi.LinkUmbrella(ctx, svc.ID, umbrella.ID); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		switch env.Format {
		case "json":
			return json.NewEncoder(env.Out).Encode(struct {
				ServiceID  string `json:"service_id"`
				Service    string `json:"service"`
				UmbrellaID string `json:"umbrella_id"`
				Umbrella   string `json:"umbrella"`
				Kind       string `json:"kind"`
				Linked     bool   `json:"linked"`
			}{
				ServiceID:  svc.ID,
				Service:    svc.Name,
				UmbrellaID: umbrella.ID,
				Umbrella:   umbrella.Name,
				Kind:       umbrella.Kind,
				Linked:     true,
			})
		case "plain":
			fmt.Fprintln(env.Out, umbrella.ID)
		default:
			fmt.Fprintf(env.Out, "✓ Linked service %s to umbrella %s (%s).\n", svc.Name, umbrella.Name, umbrella.Kind)
		}
	}
	return nil
}

var serviceUmbrellaUnlinkCmd = &cobra.Command{
	Use:   "unlink <service> <umbrella>",
	Short: "Unlink an umbrella from a service",
	Args:  exactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		yes, _ := cmd.Flags().GetBool("yes")
		noticeIfDefaultEnvironmentForArg(env, args[0])
		return RunServiceUmbrellaUnlink(cmd.Context(), env, env.Client, args[0], args[1], env.Environment, yes)
	},
}

// RunServiceUmbrellaUnlink resolves both service and umbrella and unlinks them behind a confirmation gate.
func RunServiceUmbrellaUnlink(ctx context.Context, env *Env, sapi ServiceUmbrellaAPI, serviceArg, umbrellaArg, envFilter string, yes bool) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	svc, err := sapi.GetService(ctx, serviceArg, env.ProjectID, envFilter)
	if err != nil {
		return err
	}
	umbEnv := svc.Env
	if umbEnv == "" {
		umbEnv = envFilter
	}
	umbrella, err := sapi.GetService(ctx, umbrellaArg, env.ProjectID, umbEnv)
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
		Prompt:      fmt.Sprintf("Unlink umbrella %s from service %s?", umbrella.Name, svc.Name),
		NoTTYReason: fmt.Sprintf("Refusing to unlink umbrella %s from service %s without --yes.", umbrella.Name, svc.Name),
	})
	if gerr != nil {
		return gerr
	}
	if !proceed {
		return nil
	}

	if err := sapi.UnlinkUmbrella(ctx, svc.ID, umbrella.ID); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		switch env.Format {
		case "json":
			return json.NewEncoder(env.Out).Encode(struct {
				ServiceID  string `json:"service_id"`
				Service    string `json:"service"`
				UmbrellaID string `json:"umbrella_id"`
				Umbrella   string `json:"umbrella"`
				Unlinked   bool   `json:"unlinked"`
			}{
				ServiceID:  svc.ID,
				Service:    svc.Name,
				UmbrellaID: umbrella.ID,
				Umbrella:   umbrella.Name,
				Unlinked:   true,
			})
		case "plain":
			fmt.Fprintln(env.Out, umbrella.ID)
		default:
			fmt.Fprintf(env.Out, "✓ Unlinked umbrella %s from service %s.\n", umbrella.Name, svc.Name)
		}
	}
	return nil
}

func init() {
	for _, sub := range []*cobra.Command{serviceUmbrellaListCmd, serviceUmbrellaLinkCmd, serviceUmbrellaUnlinkCmd} {
		sub.Flags().String("env", "", "Disambiguate a service name that exists in multiple environments")
	}
	serviceUmbrellaUnlinkCmd.Flags().BoolP("yes", "y", false, "Skip the confirmation prompt")

	serviceUmbrellaCmd.AddCommand(serviceUmbrellaListCmd, serviceUmbrellaLinkCmd, serviceUmbrellaUnlinkCmd)
	serviceCmd.AddCommand(serviceUmbrellaCmd)
}
