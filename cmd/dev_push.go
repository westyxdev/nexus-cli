package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/conflict"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

var devPushCmd = &cobra.Command{
	Use:   "push [file]",
	Short: "Push a .wx file to your personal Nexus dev environment",
	Args:  maxArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		overwrite, _ := cmd.Flags().GetBool("overwrite")
		ask, _ := cmd.Flags().GetBool("ask")

		wxPath := ".westyx/.wx"
		if len(args) == 1 {
			wxPath = args[0]
		}

		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunDevPush(cmd.Context(), env, wxPath, overwrite, ask)
	},
}

func init() {
	devPushCmd.Flags().Bool("overwrite", false, "Force-overwrite all existing keys")
	devPushCmd.Flags().Bool("ask", false, "Prompt on conflict")
	devCmd.AddCommand(devPushCmd)
}

type pushStatus int

const (
	statusCreated pushStatus = iota
	statusUpdated
	statusSkipped
	statusFailed
)

type pushResult struct {
	status pushStatus
	note   string
}

// RunDevPush is the testable entry point for westyx dev push.
func RunDevPush(ctx context.Context, env *Env, wxPath string, overwrite, ask bool) error {
	if overwrite && ask {
		return clierror.ErrUsage("--overwrite and --ask are mutually exclusive")
	}

	f, err := os.Open(wxPath)
	if err != nil {
		return fmt.Errorf("cannot open .wx file %q: %w", wxPath, err)
	}
	defer f.Close() //nolint:errcheck

	wx, err := wxfile.Parse(f)
	f.Close() //nolint:errcheck
	if err != nil {
		return fmt.Errorf("parse %q: %w", wxPath, err)
	}

	if violations := validateServices(wx.Services); len(violations) > 0 {
		return clierror.ErrUsage(strings.Join(violations, "\n"))
	}

	projectID, err := devPushResolveProject(env, wx)
	if err != nil {
		return err
	}

	// --ask falls back to keep in non-interactive mode.
	effectiveAsk := ask
	if ask && !isStdinTerminal() {
		fmt.Fprintln(env.Out, "warning: --ask has no effect in non-interactive mode - falling back to keep")
		effectiveAsk = false
	}

	if err := devPushCreateServices(ctx, env, wx, projectID, wxPath); err != nil {
		return err
	}

	// Resource push.
	flags := conflict.Flags{Overwrite: overwrite, Ask: effectiveAsk}
	created, updated, skipped, failed := devPushApplyResources(ctx, env, wx, flags)

	fmt.Fprintf(env.Out, "Push complete: %d created · %d updated · %d skipped · %d failed\n",
		created, updated, skipped, failed)

	if failed > 0 {
		return clierror.ErrPartial("some resources failed - fix failed entries and re-run")
	}
	return nil
}

// devPushResolveProject validates that a tenant is resolvable (fail-fast) and
// resolves the project ID from the environment or the .wx workspace block.
func devPushResolveProject(env *Env, wx wxfile.File) (string, error) {
	tenantID := env.TenantID
	if tenantID == "" {
		tenantID = wx.Workspace.Tenant
	}
	if tenantID == "" {
		return "", fmt.Errorf("cannot resolve tenant - set --tenant, WESTYX_TENANT, or add a workspace block to the .wx file")
	}
	projectID := env.ProjectID
	if projectID == "" {
		projectID = wx.Workspace.Project
	}
	return projectID, nil
}

// devPushCreateServices creates every service that has an empty ID, writing the
// new UUID back to the .wx file immediately after each creation.
func devPushCreateServices(ctx context.Context, env *Env, wx wxfile.File, projectID, wxPath string) error {
	for i, svc := range wx.Services {
		if svc.ID != "" {
			continue
		}
		req := api.NewServiceRequest{
			ProjectID:  projectID,
			Name:       svc.Name,
			Kind:       serviceKind(svc.Type),
			IsUmbrella: svc.Type == "umbrella",
		}
		result, err := env.Client.CreateService(ctx, req)
		if err != nil {
			return fmt.Errorf("create service %q: %w", svc.Name, err)
		}
		wx.Services[i].ID = result.ID

		// Write UUID back immediately before processing resources.
		if wbErr := writeBackWx(wxPath, wx); wbErr != nil {
			return fmt.Errorf("write-back UUID for service %q: %w", svc.Name, wbErr)
		}
	}
	return nil
}

// devPushApplyResources pushes every resource and returns the outcome tallies.
func devPushApplyResources(ctx context.Context, env *Env, wx wxfile.File, flags conflict.Flags) (created, updated, skipped, failed int) {
	for _, res := range wx.Resources {
		svcID := serviceIDByName(wx.Services, res.Service)
		r := pushResource(ctx, env.Client, env.Out, svcID, res, wx.Defaults, flags)
		printResourceLine(env.Out, r.status, res.Kind, res.Key, r.note)
		switch r.status {
		case statusCreated:
			created++
		case statusUpdated:
			updated++
		case statusSkipped:
			skipped++
		case statusFailed:
			failed++
		}
	}
	return created, updated, skipped, failed
}

func pushResource(ctx context.Context, client *api.Client, out interface{ Write([]byte) (int, error) },
	svcID string, res wxfile.Resource, defaults wxfile.Defaults, flags conflict.Flags) pushResult {

	switch res.Kind {
	case wxfile.Secret:
		return pushSecret(ctx, client, svcID, res)
	case wxfile.Config:
		policy := conflict.EffectivePolicy(res.OnConflict, defaults.OnConflict)
		return pushConfig(ctx, client, svcID, res, policy, flags)
	case wxfile.Flag:
		return pushFlag(ctx, client, svcID, res)
	default:
		return pushResult{statusFailed, "unknown resource kind"}
	}
}

func pushSecret(ctx context.Context, client *api.Client, svcID string, res wxfile.Resource) pushResult {
	if res.Value == "" {
		// Pushing it would save an empty version over a key that may be declared without one.
		return pushResult{statusSkipped, "no value"}
	}
	if err := client.CreateSecret(ctx, svcID, res.Key, res.Value); err != nil {
		return pushResult{statusFailed, err.Error()}
	}
	return pushResult{statusCreated, ""}
}

func pushConfig(ctx context.Context, client *api.Client, svcID string, res wxfile.Resource,
	policy conflict.Policy, flags conflict.Flags) pushResult {

	err := client.CreateConfig(ctx, svcID, res.Key, res.Value)
	if err == nil {
		return pushResult{statusCreated, ""}
	}

	var ce *api.ErrConflict
	if !errors.As(err, &ce) {
		return pushResult{statusFailed, err.Error()}
	}

	action := conflict.Resolve(policy, flags)
	if action == conflict.Prompt {
		if promptUpdate(res.Key) {
			action = conflict.Update
		} else {
			action = conflict.SkipDeclined
		}
	}

	switch action {
	case conflict.Update:
		if patchErr := client.UpdateConfig(ctx, svcID, res.Key, res.Value); patchErr != nil {
			return pushResult{statusFailed, patchErr.Error()}
		}
		return pushResult{statusUpdated, "(on_conflict: " + string(policy) + ")"}
	case conflict.SkipAskHint:
		return pushResult{statusSkipped, "(exists - re-run with --ask to update)"}
	case conflict.SkipDeclined:
		return pushResult{statusSkipped, "(exists - declined)"}
	default: // SkipKept
		return pushResult{statusSkipped, "(exists - on_conflict: keep)"}
	}
}

func pushFlag(ctx context.Context, client *api.Client, svcID string, res wxfile.Resource) pushResult {
	enabled := res.Value == "true"
	wasCreated, err := client.UpsertFlag(ctx, svcID, res.Key, enabled)
	if err != nil {
		return pushResult{statusFailed, err.Error()}
	}
	if wasCreated {
		return pushResult{statusCreated, ""}
	}
	return pushResult{statusUpdated, ""}
}

func printResourceLine(out interface{ Write([]byte) (int, error) }, status pushStatus, kind wxfile.ResourceType, key, note string) {
	var label string
	switch status {
	case statusCreated:
		label = "  CREATED"
	case statusUpdated:
		label = "  UPDATED"
	case statusSkipped:
		label = "  SKIPPED"
	case statusFailed:
		label = "  FAILED "
	}
	line := fmt.Sprintf("%-10s %-8s %s", label, kind, key)
	if note != "" {
		line += "  " + note
	}
	fmt.Fprintln(out, line)
}

func promptUpdate(key string) bool {
	fmt.Printf("  %s exists - update? [y/N] ", key)
	reader := bufio.NewReader(os.Stdin)
	answer, _ := reader.ReadString('\n')
	answer = strings.TrimSpace(strings.ToLower(answer))
	return answer == "y"
}

func writeBackWx(wxPath string, wx wxfile.File) (err error) {
	f, err := os.Create(wxPath)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	return wxfile.Write(f, wx)
}

func serviceIDByName(services []wxfile.Service, name string) string {
	for _, s := range services {
		if s.Name == name {
			return s.ID
		}
	}
	return ""
}

func serviceKind(typ string) string {
	switch typ {
	case "frontend":
		return "frontend"
	default:
		return "backend"
	}
}

var validServiceTypes = map[string]bool{
	"backend":  true,
	"frontend": true,
	"umbrella": true,
}

func validateServices(services []wxfile.Service) []string {
	var violations []string
	for i, svc := range services {
		ref := fmt.Sprintf("service[%d]", i)
		if svc.Name != "" {
			ref = fmt.Sprintf("service %q", svc.Name)
		}
		if svc.Name == "" {
			violations = append(violations, fmt.Sprintf("%s: label must not be empty", ref))
		}
		if !validServiceTypes[svc.Type] {
			violations = append(violations, fmt.Sprintf("%s: invalid type %q (must be backend, frontend, or umbrella)", ref, svc.Type))
		}
	}
	return violations
}
