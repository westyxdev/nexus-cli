package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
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

	minEnvironmentLevel = 1
	maxEnvironmentLevel = 5
	flagImportSource    = "import-source"
)

var envSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func validateEnvironmentSlug(slug string, forbidDevPrefix bool) error {
	if slug == "" {
		return clierror.ErrUsage("environment slug is required")
	}
	if !envSlugRe.MatchString(slug) {
		return clierror.ErrUsage(fmt.Sprintf("invalid environment slug %q: must match ^[a-z0-9][a-z0-9-]{0,31}$", slug))
	}
	if forbidDevPrefix && strings.HasPrefix(slug, "dev-") {
		return clierror.ErrUsage(fmt.Sprintf("invalid environment slug %q: \"dev-\" prefix is reserved for personal environments", slug))
	}
	return nil
}

// EnvironmentAPI is the read/write seam environment commands depend on.
type EnvironmentAPI interface {
	ListEnvironments(ctx context.Context, projectID string) (api.ProjectEnvironments, error)
	CreateEnvironment(ctx context.Context, projectID string, req api.CreateEnvironmentRequest) (api.ProjectEnvironment, error)
	UpdateEnvironment(ctx context.Context, projectID, slug string, req api.UpdateEnvironmentRequest) (api.ProjectEnvironment, error)
	DeleteEnvironment(ctx context.Context, projectID, slug string) error
	RestoreEnvironment(ctx context.Context, projectID, slug string) error
	PurgeEnvironment(ctx context.Context, projectID, slug, confirm string) error
}

var environmentCmd = &cobra.Command{
	Use:     "environment",
	Aliases: []string{"env"},
	Short:   "Manage project environments",
}

var environmentListCmd = &cobra.Command{
	Use:   "list",
	Short: "List environments configured for the active project",
	Args:  noArgs(""),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunEnvironmentList(cmd.Context(), env, env.Client)
	},
}

func validateEnvironmentClass(class string) error {
	switch class {
	case "non_prod", "prod_grade":
		return nil
	default:
		return clierror.ErrUsage(fmt.Sprintf("invalid --class %q: must be \"non_prod\" or \"prod_grade\"", class))
	}
}

func validateEnvironmentLevel(level int) error {
	if level < minEnvironmentLevel || level > maxEnvironmentLevel {
		return clierror.ErrUsage(fmt.Sprintf(
			"invalid --level %d: must be between %d and %d (Level 1 = production / highest priority; promotions flow 5 -> 1)",
			level, minEnvironmentLevel, maxEnvironmentLevel))
	}
	return nil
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

var environmentCreateCmd = &cobra.Command{
	Use:   "create <slug>",
	Short: "Create a custom environment in the active project",
	Long: `Create a custom project-scoped environment.

Classes:
  non_prod    Non-production environment (reachable by Developer WIF)
  prod_grade  Production-grade environment (stricter RBAC and key rotation)

Levels (1..5):
  Level 1 is highest priority (production). Promotions flow upward from higher
  numbers toward Level 1 (5 -> 4 -> 3 -> 2 -> 1).`,
	Args: exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		name, _ := cmd.Flags().GetString("name")
		class, _ := cmd.Flags().GetString("class")
		level, _ := cmd.Flags().GetInt("level")
		importSource, _ := cmd.Flags().GetBool(flagImportSource)
		return RunEnvironmentCreate(cmd.Context(), env, env.Client, api.CreateEnvironmentRequest{
			Slug:           args[0],
			DisplayName:    name,
			EnvClass:       class,
			Level:          level,
			IsImportSource: importSource,
		})
	},
}

// RunEnvironmentCreate validates class/level inputs and creates a project environment.
func RunEnvironmentCreate(ctx context.Context, env *Env, eapi EnvironmentAPI, req api.CreateEnvironmentRequest) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	req.Slug = strings.TrimSpace(req.Slug)
	if err := validateEnvironmentSlug(req.Slug, true); err != nil {
		return err
	}
	if strings.TrimSpace(req.DisplayName) == "" {
		req.DisplayName = req.Slug
	}
	if err := validateEnvironmentClass(req.EnvClass); err != nil {
		return err
	}
	if err := validateEnvironmentLevel(req.Level); err != nil {
		return err
	}

	created, err := eapi.CreateEnvironment(ctx, env.ProjectID, req)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(created)
		}
		printEnvironmentSaved(env.Out, "created", created)
	}
	return nil
}

var environmentUpdateCmd = &cobra.Command{
	Use:   "update <slug>",
	Short: "Update a project environment's name, class, or priority level",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		var req api.UpdateEnvironmentRequest
		if cmd.Flags().Changed("name") {
			v, _ := cmd.Flags().GetString("name")
			req.DisplayName = &v
		}
		if cmd.Flags().Changed("class") {
			v, _ := cmd.Flags().GetString("class")
			req.EnvClass = &v
		}
		if cmd.Flags().Changed("level") {
			v, _ := cmd.Flags().GetInt("level")
			req.Level = &v
		}
		if cmd.Flags().Changed(flagImportSource) {
			v, _ := cmd.Flags().GetBool(flagImportSource)
			req.IsImportSource = &v
		}
		req.Confirm, _ = cmd.Flags().GetString("confirm")
		return RunEnvironmentUpdate(cmd.Context(), env, env.Client, args[0], req)
	},
}

// RunEnvironmentUpdate validates provided fields and patches a project environment.
func RunEnvironmentUpdate(ctx context.Context, env *Env, eapi EnvironmentAPI, slug string, req api.UpdateEnvironmentRequest) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	slug = strings.TrimSpace(slug)
	if err := validateEnvironmentSlug(slug, false); err != nil {
		return err
	}
	if req.DisplayName == nil && req.EnvClass == nil && req.Level == nil && req.IsImportSource == nil {
		return clierror.ErrUsage("specify at least one field to update (--name, --class, --level, or --import-source)")
	}
	if req.DisplayName != nil {
		trimmed := strings.TrimSpace(*req.DisplayName)
		if trimmed == "" {
			return clierror.ErrUsage("--name cannot be blank")
		}
		req.DisplayName = &trimmed
	}
	if req.EnvClass != nil {
		if err := validateEnvironmentClass(*req.EnvClass); err != nil {
			return err
		}
	}
	if req.Level != nil {
		if err := validateEnvironmentLevel(*req.Level); err != nil {
			return err
		}
	}

	updated, err := eapi.UpdateEnvironment(ctx, env.ProjectID, slug, req)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(updated)
		}
		printEnvironmentSaved(env.Out, "updated", updated)
	}
	return nil
}

func printEnvironmentSaved(w io.Writer, verb string, e api.ProjectEnvironment) {
	fmt.Fprintf(w, "✓ Environment %s: %s (%s)\n", verb, e.Slug, e.DisplayName)
	fmt.Fprintf(w, "  Class:  %s\n", e.EnvClass)
	fmt.Fprintf(w, "  Level:  %d\n", e.Level)
}

var environmentDeleteCmd = &cobra.Command{
	Use:   "delete <slug>",
	Short: "Soft-delete a project environment (restorable within retention window)",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		yes, _ := cmd.Flags().GetBool("yes")
		return RunEnvironmentDelete(cmd.Context(), env, env.Client, args[0], yes)
	},
}

// RunEnvironmentDelete soft-deletes an environment after a confirmation gate.
func RunEnvironmentDelete(ctx context.Context, env *Env, eapi EnvironmentAPI, slug string, yes bool) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	slug = strings.TrimSpace(slug)
	if err := validateEnvironmentSlug(slug, false); err != nil {
		return err
	}
	promptOut := env.Out
	if env.Format == "json" && env.Err != nil {
		promptOut = env.Err
	}
	proceed, gerr := Gate(env.In, promptOut, GateOpts{
		Yes:         yes,
		Default:     false,
		Prompt:      fmt.Sprintf("Delete environment %s?", slug),
		NoTTYReason: fmt.Sprintf("Refusing to delete environment %s without --yes.", slug),
	})
	if gerr != nil {
		return gerr
	}
	if !proceed {
		return nil
	}
	if err := eapi.DeleteEnvironment(ctx, env.ProjectID, slug); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Environment == slug && env.Err != nil {
			fmt.Fprintf(env.Err, "warning: %q is still your active default environment - run 'westyx environment set all' to clear it\n", slug)
		}
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(struct {
				Slug    string `json:"slug"`
				Deleted bool   `json:"deleted"`
			}{Slug: slug, Deleted: true})
		}
		fmt.Fprintf(env.Out, "✓ Environment %s deleted.\n", slug)
	}
	return nil
}

var environmentRestoreCmd = &cobra.Command{
	Use:   "restore <slug>",
	Short: "Restore a soft-deleted project environment",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunEnvironmentRestore(cmd.Context(), env, env.Client, args[0])
	},
}

// RunEnvironmentRestore restores a soft-deleted project environment.
func RunEnvironmentRestore(ctx context.Context, env *Env, eapi EnvironmentAPI, slug string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	slug = strings.TrimSpace(slug)
	if err := validateEnvironmentSlug(slug, false); err != nil {
		return err
	}
	if err := eapi.RestoreEnvironment(ctx, env.ProjectID, slug); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(struct {
				Slug     string `json:"slug"`
				Restored bool   `json:"restored"`
			}{Slug: slug, Restored: true})
		}
		fmt.Fprintf(env.Out, "✓ Environment %s restored.\n", slug)
	}
	return nil
}

var environmentPurgeCmd = &cobra.Command{
	Use:   "purge <slug>",
	Short: "Permanently delete a soft-deleted environment and its snapshots",
	Long: `Permanently purge a soft-deleted project environment.

This irreversibly deletes the environment, all of its snapshots, and immediately
frees the slug for reuse. You must pass --confirm <slug> matching the target slug.`,
	Args: exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		confirmSlug, _ := cmd.Flags().GetString("confirm")
		return RunEnvironmentPurge(cmd.Context(), env, env.Client, args[0], confirmSlug)
	},
}

// RunEnvironmentPurge permanently deletes a soft-deleted environment.
// Requires confirmSlug to match slug exactly.
func RunEnvironmentPurge(ctx context.Context, env *Env, eapi EnvironmentAPI, slug, confirmSlug string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	slug = strings.TrimSpace(slug)
	if err := validateEnvironmentSlug(slug, false); err != nil {
		return err
	}
	if confirmSlug != slug {
		return clierror.ErrUsage(fmt.Sprintf("permanent purge requires --confirm %s", slug))
	}
	if err := eapi.PurgeEnvironment(ctx, env.ProjectID, slug, confirmSlug); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(struct {
				Slug   string `json:"slug"`
				Purged bool   `json:"purged"`
			}{Slug: slug, Purged: true})
		}
		fmt.Fprintf(env.Out, "✓ Environment %s permanently purged.\n", slug)
	}
	return nil
}

func init() {
	environmentCreateCmd.Flags().String("name", "", "Display name (defaults to slug)")
	environmentCreateCmd.Flags().String("class", "", `Environment class: "non_prod" or "prod_grade" (required)`)
	environmentCreateCmd.Flags().Int("level", 0, "Priority level 1..5 (Level 1 = production / highest priority; promotions flow 5 -> 1) (required)")
	environmentCreateCmd.Flags().Bool(flagImportSource, false, "Mark as default import source for personal developer environments (non_prod only)")

	environmentUpdateCmd.Flags().String("name", "", "New display name")
	environmentUpdateCmd.Flags().String("class", "", `New environment class: "non_prod" or "prod_grade"`)
	environmentUpdateCmd.Flags().Int("level", 0, "New priority level 1..5 (Level 1 = production / highest priority)")
	environmentUpdateCmd.Flags().Bool(flagImportSource, false, "Set or clear personal-environment import source")
	environmentUpdateCmd.Flags().String("confirm", "", "Repeat environment slug to confirm class change")

	environmentDeleteCmd.Flags().BoolP("yes", "y", false, "Skip confirmation prompt")
	environmentPurgeCmd.Flags().String("confirm", "", "Repeat environment slug to confirm permanent purge (required)")

	environmentCmd.AddCommand(
		environmentListCmd,
		environmentSetCmd,
		environmentCreateCmd,
		environmentUpdateCmd,
		environmentDeleteCmd,
		environmentRestoreCmd,
		environmentPurgeCmd,
	)
	rootCmd.AddCommand(environmentCmd)
}
