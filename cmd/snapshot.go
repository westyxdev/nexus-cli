package cmd

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/output"
)

const snapshotHeader = "ID\tNAME\tENV\tCREATED\tAUTO-DELETE\tSERVICES"

// SnapshotAPI is the read+write seam the snapshot commands depend on.
// *api.Client satisfies it; tests substitute a fake.
type SnapshotAPI interface {
	ListSnapshots(ctx context.Context, projectID string) ([]api.Snapshot, error)
	CreateSnapshot(ctx context.Context, projectID string, req api.CreateSnapshotRequest) (api.Snapshot, error)
	DeleteSnapshot(ctx context.Context, projectID, snapshotID string) error
	DiffSnapshot(ctx context.Context, projectID, snapshotID string) (api.SnapshotDiff, error)
	RestoreSnapshot(ctx context.Context, projectID, snapshotID string, req api.RestoreSnapshotRequest) error
}

var snapshotCmd = &cobra.Command{
	Use:   "snapshot",
	Short: "Manage project-level point-in-time snapshots",
}

var snapshotListCmd = &cobra.Command{
	Use:   "list",
	Short: "List snapshots",
	Args:  noArgs("use --env <name> to filter by environment"),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		noticeIfDefaultEnvironment(env)
		return RunSnapshotList(cmd.Context(), env, env.Client, env.Environment)
	},
}

// RunSnapshotList lists a project's snapshots, optionally narrowed to one
// environment (filtered client-side - the server has no env query param on
// this endpoint).
func RunSnapshotList(ctx context.Context, env *Env, sapi SnapshotAPI, envFilter string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	snaps, err := sapi.ListSnapshots(ctx, env.ProjectID)
	if err != nil {
		return err
	}
	if envFilter != "" {
		snaps = filterSnapshotsByEnv(snaps, envFilter)
	}
	return output.Print(env.Out, snapshotHeader, output.WrapSnapshots(snaps), env.Format, "")
}

func filterSnapshotsByEnv(snaps []api.Snapshot, env string) []api.Snapshot {
	out := make([]api.Snapshot, 0, len(snaps))
	for _, s := range snaps {
		if s.Env == env {
			out = append(out, s)
		}
	}
	return out
}

var snapshotCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a snapshot of a project environment's current state",
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		name, _ := cmd.Flags().GetString("name")
		autoDeleteDaysStr, _ := cmd.Flags().GetString("auto-delete-days")
		noticeIfDefaultEnvironment(env)
		return RunSnapshotCreate(cmd.Context(), env, env.Client, env.Environment, name, autoDeleteDaysStr)
	},
}

// RunSnapshotCreate creates a snapshot. autoDeleteDaysStr is the raw flag
// value: "" (server default), "never" (pin), or a positive integer.
func RunSnapshotCreate(ctx context.Context, env *Env, sapi SnapshotAPI, targetEnv, name, autoDeleteDaysStr string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if targetEnv == "" {
		return clierror.ErrUsage("--env is required (or set a default with 'westyx environment set <name>')")
	}
	req := api.CreateSnapshotRequest{Env: targetEnv, Name: name}
	if autoDeleteDaysStr != "" {
		if strings.EqualFold(autoDeleteDaysStr, "never") {
			req.Pin = true
		} else {
			n, convErr := strconv.Atoi(autoDeleteDaysStr)
			if convErr != nil || n < 1 {
				return clierror.ErrUsage(`--auto-delete-days must be a positive integer or "never"`)
			}
			req.AutoDeleteDays = &n
		}
	}

	snap, err := sapi.CreateSnapshot(ctx, env.ProjectID, req)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		printSnapshotCreated(env, snap)
	}
	return nil
}

func printSnapshotCreated(env *Env, snap api.Snapshot) {
	if snap.Name != "" {
		fmt.Fprintf(env.Out, "✓ Snapshot created: %s %q\n", snap.ID, snap.Name)
	} else {
		fmt.Fprintf(env.Out, "✓ Snapshot created: %s\n", snap.ID)
	}
	fmt.Fprintf(env.Out, "  Environment:  %s\n", snap.Env)
	fmt.Fprintf(env.Out, "  Services:     %d\n", snap.ServiceCount)
	fmt.Fprintf(env.Out, "  Auto-delete:  %s\n", output.AutoDeleteLabel(snap.AutoDeleteAt))
}

var snapshotDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a snapshot",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		yes, _ := cmd.Flags().GetBool("yes")
		return RunSnapshotDelete(cmd.Context(), env, env.Client, args[0], yes)
	},
}

// RunSnapshotDelete deletes a snapshot after a confirmation gate (skipped
// with yes=true). Requires manager+ role - enforced server-side.
func RunSnapshotDelete(ctx context.Context, env *Env, sapi SnapshotAPI, id string, yes bool) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	proceed, gerr := Gate(env.In, env.Out, GateOpts{
		Yes:         yes,
		Default:     false,
		Prompt:      fmt.Sprintf("Delete snapshot %s?", id),
		NoTTYReason: fmt.Sprintf("Refusing to delete snapshot %s without --yes.", id),
	})
	if gerr != nil {
		return gerr
	}
	if !proceed {
		return nil
	}
	if err := sapi.DeleteSnapshot(ctx, env.ProjectID, id); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		fmt.Fprintf(env.Out, "✓ Snapshot %s deleted.\n", id)
	}
	return nil
}

const snapshotDiffHeader = "SERVICE\tKIND\tKEY\tSNAPSHOT\tCURRENT"

var snapshotDiffCmd = &cobra.Command{
	Use:   "diff <id>",
	Short: "Show what changed since a snapshot was taken",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunSnapshotDiff(cmd.Context(), env, env.Client, args[0])
	},
}

// RunSnapshotDiff shows what changed between a snapshot and the current live
// state. Secrets show changed/unchanged only - values are never shown.
func RunSnapshotDiff(ctx context.Context, env *Env, sapi SnapshotAPI, id string) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	diff, err := sapi.DiffSnapshot(ctx, env.ProjectID, id)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	return output.Print(env.Out, snapshotDiffHeader, output.BuildSnapshotDiffRows(diff), env.Format, "")
}

var snapshotRestoreCmd = &cobra.Command{
	Use:   "restore <id>",
	Short: "Restore a snapshot's captured state to its project environment",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		serviceIDsStr, _ := cmd.Flags().GetString("service-ids")
		saveBefore, _ := cmd.Flags().GetBool("save-before")
		yes, _ := cmd.Flags().GetBool("yes")
		return RunSnapshotRestore(cmd.Context(), env, env.Client, args[0], serviceIDsStr, saveBefore, yes)
	},
}

// RunSnapshotRestore restores a snapshot. Without yes it prints the diff
// summary and asks for confirmation first. The backend applies the restore
// atomically - all selected services or none - and, when saveBefore is set,
// creates a backup snapshot before restoring in the same server-side
// operation; a backup failure (e.g. cap exceeded) aborts the whole restore
// with no changes applied.
func RunSnapshotRestore(ctx context.Context, env *Env, sapi SnapshotAPI, id, serviceIDsStr string, saveBefore, yes bool) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	serviceIDs := parseServiceIDs(serviceIDsStr)

	diff, err := sapi.DiffSnapshot(ctx, env.ProjectID, id)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	targetNames, total := restoreTargets(diff, serviceIDs)

	if !yes {
		if perr := output.Print(env.Out, snapshotDiffHeader, output.BuildSnapshotDiffRows(diff), "table", ""); perr != nil {
			return perr
		}
		fmt.Fprintln(env.Out)
	}
	proceed, gerr := Gate(env.In, env.Out, GateOpts{
		Yes:         yes,
		Default:     false,
		Prompt:      fmt.Sprintf("Restore snapshot %s to %s?", id, diff.SnapshotEnv),
		NoTTYReason: fmt.Sprintf("Refusing to restore snapshot %s without --yes.", id),
	})
	if gerr != nil {
		return gerr
	}
	if !proceed {
		return nil
	}

	if !env.Quiet {
		printRestoreHeader(env.Out, id, snapshotName(ctx, sapi, env.ProjectID, id), diff.SnapshotEnv, targetNames, total)
	}

	req := api.RestoreSnapshotRequest{ServiceIDs: serviceIDs, SaveBeforeRestore: saveBefore}
	if err := sapi.RestoreSnapshot(ctx, env.ProjectID, id, req); err != nil {
		return fmt.Errorf("✗ Restore failed: %w - no changes were applied", err)
	}
	if !env.Quiet {
		fmt.Fprintln(env.Out, "\n✓ Restored successfully.")
	}
	return nil
}

// parseServiceIDs splits a comma-separated --service-ids value, trimming
// whitespace and dropping empty entries. "" returns nil (restore everything).
func parseServiceIDs(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// restoreTargets returns the display names of the services that will
// actually be restored (all snapshot services when serviceIDs is empty,
// otherwise only the selected ones - mirroring the backend's own selection
// rule) plus the total number of services the snapshot holds. A service with
// Status "added_since" isn't part of the snapshot and is excluded from both.
func restoreTargets(diff api.SnapshotDiff, serviceIDs []string) (names []string, total int) {
	selected := make(map[string]bool, len(serviceIDs))
	for _, id := range serviceIDs {
		selected[id] = true
	}
	for _, svc := range diff.Services {
		if svc.Status == "added_since" {
			continue
		}
		total++
		if len(serviceIDs) == 0 || selected[svc.ServiceID] {
			names = append(names, svc.ServiceName)
		}
	}
	return names, total
}

// snapshotName looks up a snapshot's Name by ID via the list endpoint - the
// diff endpoint doesn't carry it and there is no single-snapshot GET.
// Errors and a missing match both fall back to "" (name is display-only).
func snapshotName(ctx context.Context, sapi SnapshotAPI, projectID, id string) string {
	snaps, err := sapi.ListSnapshots(ctx, projectID)
	if err != nil {
		return ""
	}
	for _, s := range snaps {
		if s.ID == id {
			return s.Name
		}
	}
	return ""
}

func printRestoreHeader(w io.Writer, id, name, env string, services []string, total int) {
	if name != "" {
		fmt.Fprintf(w, "Restoring snapshot %s (%s) to %s...\n", id, name, env)
	} else {
		fmt.Fprintf(w, "Restoring snapshot %s to %s...\n", id, env)
	}
	fmt.Fprintf(w, "  Services: %s (%d of %d)\n", strings.Join(services, ", "), len(services), total)
}

func init() {
	snapshotListCmd.Flags().String("env", "", "Filter by environment")
	snapshotCreateCmd.Flags().String("env", "", "Target environment (falls back to the active default - see 'westyx environment set')")
	snapshotCreateCmd.Flags().String("name", "", "Optional human label for the snapshot")
	snapshotCreateCmd.Flags().String("auto-delete-days", "", `Days until auto-delete, or "never" to pin (default: server default of 7 days)`)
	snapshotDeleteCmd.Flags().BoolP("yes", "y", false, "Skip confirmation prompt")
	snapshotRestoreCmd.Flags().String("service-ids", "", "Comma-separated service UUIDs to restore (default: every service in the snapshot)")
	snapshotRestoreCmd.Flags().Bool("save-before", false, "Create a backup snapshot of the current state before restoring")
	snapshotRestoreCmd.Flags().BoolP("yes", "y", false, "Skip the diff summary and confirmation prompt")

	snapshotCmd.AddCommand(snapshotListCmd, snapshotCreateCmd, snapshotDeleteCmd, snapshotDiffCmd, snapshotRestoreCmd)
	rootCmd.AddCommand(snapshotCmd)
}
