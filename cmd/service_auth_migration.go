package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/output"
)

const (
	flagCleanupTrustPolicies     = "cleanup-trust-policies"
	flagAcknowledgeMissingAPIKey = "acknowledge-missing-api-key"
)

// AuthMigrationFinalizeOpts holds CLI flags for auth-migration complete and cancel.
type AuthMigrationFinalizeOpts struct {
	Yes                         bool
	CleanupServiceTrustPolicies bool
	AcknowledgeMissingAPIKey    bool
}

// AuthMigrationAPI is the seam the service auth-migration commands depend on.
type AuthMigrationAPI interface {
	GetService(ctx context.Context, idOrName, projectID, environment string) (api.Service, error)
	GetAuthMigration(ctx context.Context, serviceID string) (api.AuthMigrationStatus, error)
	StartAuthMigration(ctx context.Context, serviceID, target string) error
	CompleteAuthMigration(ctx context.Context, serviceID string, opts api.AuthMigrationFinalizeRequest) error
	CancelAuthMigration(ctx context.Context, serviceID string, opts api.AuthMigrationFinalizeRequest) error
	ExtendAuthMigration(ctx context.Context, serviceID string, additionalDays int) error
}

var serviceAuthMigrationCmd = &cobra.Command{
	Use:   "auth-migration",
	Short: "Manage a service's authentication mode migration (api_key <-> wif)",
}

var serviceAuthMigrationGetCmd = &cobra.Command{
	Use:   "get <service-id|name>",
	Short: "Show a service's current authentication mode and migration status",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		noticeIfDefaultEnvironmentForArg(env, args[0])
		return RunServiceAuthMigrationGet(cmd.Context(), env, env.Client, args[0], env.Environment)
	},
}

var serviceAuthMigrationStartCmd = &cobra.Command{
	Use:   "start <service-id|name>",
	Short: "Start dual-mode auth migration for a service",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		target, _ := cmd.Flags().GetString("target")
		noticeIfDefaultEnvironmentForArg(env, args[0])
		return RunServiceAuthMigrationStart(cmd.Context(), env, env.Client, args[0], env.Environment, target)
	},
}

var serviceAuthMigrationCompleteCmd = &cobra.Command{
	Use:   "complete <service-id|name>",
	Short: "Complete an active auth migration and switch exclusively to the target mode",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		yes, _ := cmd.Flags().GetBool("yes")
		cleanup, _ := cmd.Flags().GetBool(flagCleanupTrustPolicies)
		ackMissingKey, _ := cmd.Flags().GetBool(flagAcknowledgeMissingAPIKey)
		noticeIfDefaultEnvironmentForArg(env, args[0])
		return RunServiceAuthMigrationComplete(cmd.Context(), env, env.Client, args[0], env.Environment, AuthMigrationFinalizeOpts{
			Yes:                         yes,
			CleanupServiceTrustPolicies: cleanup,
			AcknowledgeMissingAPIKey:    ackMissingKey,
		})
	},
}

var serviceAuthMigrationCancelCmd = &cobra.Command{
	Use:   "cancel <service-id|name>",
	Short: "Cancel an active auth migration and revert to the source mode",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		yes, _ := cmd.Flags().GetBool("yes")
		cleanup, _ := cmd.Flags().GetBool(flagCleanupTrustPolicies)
		ackMissingKey, _ := cmd.Flags().GetBool(flagAcknowledgeMissingAPIKey)
		noticeIfDefaultEnvironmentForArg(env, args[0])
		return RunServiceAuthMigrationCancel(cmd.Context(), env, env.Client, args[0], env.Environment, AuthMigrationFinalizeOpts{
			Yes:                         yes,
			CleanupServiceTrustPolicies: cleanup,
			AcknowledgeMissingAPIKey:    ackMissingKey,
		})
	},
}

var serviceAuthMigrationExtendCmd = &cobra.Command{
	Use:   "extend <service-id|name>",
	Short: "Extend an active auth migration deadline",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		days, _ := cmd.Flags().GetInt("days")
		noticeIfDefaultEnvironmentForArg(env, args[0])
		return RunServiceAuthMigrationExtend(cmd.Context(), env, env.Client, args[0], env.Environment, days)
	},
}

func resolveMigrationService(ctx context.Context, env *Env, mapi AuthMigrationAPI, idOrName, envFilter string) (api.Service, error) {
	if env.ProjectID == "" {
		return api.Service{}, clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return api.Service{}, err
	}
	return mapi.GetService(ctx, idOrName, env.ProjectID, envFilter)
}

// RunServiceAuthMigrationGet fetches and prints a service's auth migration state.
func RunServiceAuthMigrationGet(ctx context.Context, env *Env, mapi AuthMigrationAPI, idOrName, envFilter string) error {
	svc, err := resolveMigrationService(ctx, env, mapi, idOrName, envFilter)
	if err != nil {
		return err
	}
	status, err := mapi.GetAuthMigration(ctx, svc.ID)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if env.Format == "json" {
		return json.NewEncoder(env.Out).Encode(status)
	}
	fmt.Fprintf(env.Out, "Service:   %s (%s)\n", output.SanitizeText(svc.Name), output.SanitizeText(svc.ID))
	fmt.Fprintf(env.Out, "Auth mode: %s\n", output.SanitizeText(status.AuthMode))
	if status.AuthMode == "both" {
		fmt.Fprintf(env.Out, "Migration: %s -> %s\n", output.SanitizeText(status.Source), output.SanitizeText(status.Target))
		fmt.Fprintf(env.Out, "Started:   %s\n", output.SanitizeText(status.StartedAt))
		fmt.Fprintf(env.Out, "Deadline:  %s (%d days remaining)\n", output.SanitizeText(status.DeadlineAt), status.DaysRemaining)
		fmt.Fprintf(env.Out, "Extended:  %s\n", yesNo(status.ExtensionUsed))
	}
	return nil
}

// RunServiceAuthMigrationStart starts a dual-mode auth migration toward target.
func RunServiceAuthMigrationStart(ctx context.Context, env *Env, mapi AuthMigrationAPI, idOrName, envFilter, target string) error {
	target = strings.TrimSpace(target)
	if target != "wif" && target != "api_key" {
		return clierror.ErrUsage("--target must be 'wif' or 'api_key'")
	}
	svc, err := resolveMigrationService(ctx, env, mapi, idOrName, envFilter)
	if err != nil {
		return err
	}
	if err := mapi.StartAuthMigration(ctx, svc.ID, target); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(map[string]any{
				"service_id": svc.ID,
				"action":     "start",
				"target":     target,
				"auth_mode":  "both",
			})
		}
		fmt.Fprintf(env.Out, "✓ Auth migration started for %s (dual mode -> %s).\n", svc.Name, target)
	}
	return nil
}

func formatAuthMigrationFinalizeError(action, serviceName string, err error) error {
	if errors.Is(err, api.ErrMissingActiveAPIKey) {
		return fmt.Errorf(
			"✗ cannot %s auth migration for %s: %w (create a backend API key first or re-run with --acknowledge-missing-api-key)",
			action, serviceName, err,
		)
	}
	return fmt.Errorf("✗ %w", err)
}

// RunServiceAuthMigrationComplete finalizes an active migration after confirmation.
func RunServiceAuthMigrationComplete(ctx context.Context, env *Env, mapi AuthMigrationAPI, idOrName, envFilter string, opts AuthMigrationFinalizeOpts) error {
	svc, err := resolveMigrationService(ctx, env, mapi, idOrName, envFilter)
	if err != nil {
		return err
	}
	promptOut := env.Out
	if env.Format == "json" && env.Err != nil {
		promptOut = env.Err
	}
	proceed, gerr := Gate(env.In, promptOut, GateOpts{
		Yes:         opts.Yes,
		Default:     false,
		Prompt:      fmt.Sprintf("Complete auth migration for %s and disable the previous auth mode?", svc.Name),
		NoTTYReason: fmt.Sprintf("Refusing to complete auth migration for %s without --yes.", svc.Name),
	})
	if gerr != nil {
		return gerr
	}
	if !proceed {
		return nil
	}
	req := api.AuthMigrationFinalizeRequest{
		CleanupServiceTrustPolicies: opts.CleanupServiceTrustPolicies,
		AcknowledgeMissingAPIKey:    opts.AcknowledgeMissingAPIKey,
	}
	if err := mapi.CompleteAuthMigration(ctx, svc.ID, req); err != nil {
		return formatAuthMigrationFinalizeError("complete", svc.Name, err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(map[string]any{
				"service_id": svc.ID,
				"action":     "complete",
			})
		}
		fmt.Fprintf(env.Out, "✓ Auth migration completed for %s.\n", svc.Name)
	}
	return nil
}

// RunServiceAuthMigrationCancel cancels an active migration and reverts to source mode.
func RunServiceAuthMigrationCancel(ctx context.Context, env *Env, mapi AuthMigrationAPI, idOrName, envFilter string, opts AuthMigrationFinalizeOpts) error {
	svc, err := resolveMigrationService(ctx, env, mapi, idOrName, envFilter)
	if err != nil {
		return err
	}
	if opts.CleanupServiceTrustPolicies {
		promptOut := env.Out
		if env.Format == "json" && env.Err != nil {
			promptOut = env.Err
		}
		proceed, gerr := Gate(env.In, promptOut, GateOpts{
			Yes:         opts.Yes,
			Default:     false,
			Prompt:      fmt.Sprintf("Cancel auth migration for %s and irreversibly delete its service trust policies?", svc.Name),
			NoTTYReason: fmt.Sprintf("Refusing to delete service trust policies for %s without --yes.", svc.Name),
		})
		if gerr != nil {
			return gerr
		}
		if !proceed {
			return nil
		}
	}
	req := api.AuthMigrationFinalizeRequest{
		CleanupServiceTrustPolicies: opts.CleanupServiceTrustPolicies,
		AcknowledgeMissingAPIKey:    opts.AcknowledgeMissingAPIKey,
	}
	if err := mapi.CancelAuthMigration(ctx, svc.ID, req); err != nil {
		return formatAuthMigrationFinalizeError("cancel", svc.Name, err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(map[string]any{
				"service_id": svc.ID,
				"action":     "cancel",
			})
		}
		fmt.Fprintf(env.Out, "✓ Auth migration cancelled for %s.\n", svc.Name)
	}
	return nil
}

// RunServiceAuthMigrationExtend extends an active migration deadline by additionalDays.
func RunServiceAuthMigrationExtend(ctx context.Context, env *Env, mapi AuthMigrationAPI, idOrName, envFilter string, additionalDays int) error {
	if additionalDays < 1 {
		return clierror.ErrUsage("--days must be at least 1")
	}
	svc, err := resolveMigrationService(ctx, env, mapi, idOrName, envFilter)
	if err != nil {
		return err
	}
	if err := mapi.ExtendAuthMigration(ctx, svc.ID, additionalDays); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(map[string]any{
				"service_id":      svc.ID,
				"action":          "extend",
				"additional_days": additionalDays,
			})
		}
		fmt.Fprintf(env.Out, "✓ Auth migration extended by %d day(s) for %s.\n", additionalDays, svc.Name)
	}
	return nil
}

func init() {
	for _, c := range []*cobra.Command{
		serviceAuthMigrationGetCmd,
		serviceAuthMigrationStartCmd,
		serviceAuthMigrationCompleteCmd,
		serviceAuthMigrationCancelCmd,
		serviceAuthMigrationExtendCmd,
	} {
		c.Flags().String("env", "", "Disambiguate a service name that exists in multiple environments")
	}
	serviceAuthMigrationStartCmd.Flags().String("target", "", "Target auth mode: wif or api_key (required)")
	for _, c := range []*cobra.Command{serviceAuthMigrationCompleteCmd, serviceAuthMigrationCancelCmd} {
		c.Flags().Bool("yes", false, "Skip the confirmation prompt")
		c.Flags().Bool(flagCleanupTrustPolicies, false, "Atomically delete service-scoped trust policies when finalizing to api_key")
		c.Flags().Bool(flagAcknowledgeMissingAPIKey, false, "Proceed finalizing to api_key even when the service has no active backend API key")
	}
	serviceAuthMigrationExtendCmd.Flags().Int("days", 0, "Additional days to add to the migration deadline (required, >= 1)")

	serviceAuthMigrationCmd.AddCommand(
		serviceAuthMigrationGetCmd,
		serviceAuthMigrationStartCmd,
		serviceAuthMigrationCompleteCmd,
		serviceAuthMigrationCancelCmd,
		serviceAuthMigrationExtendCmd,
	)
	serviceCmd.AddCommand(serviceAuthMigrationCmd)
}
