package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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
	statusUnchanged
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

	if err := validatePushServicesAndSecrets(wx); err != nil {
		return err
	}

	projectID, err := devPushResolveProject(env, wx)
	if err != nil {
		return err
	}

	// Fail closed: never silently fall back to a shared environment (e.g. develop).
	personalEnv, err := env.Client.GetMyPersonalEnv(ctx, projectID)
	if err != nil {
		if errors.Is(err, api.ErrNoPersonalEnv) {
			return clierror.ErrAuth(
				"no personal environment found for your account in this project " +
					"(personal environments require owner, admin, or member role; viewer has no personal environment). " +
					"'westyx dev push' only writes to your personal environment; " +
					"to push to a shared environment, use 'westyx push --env <env>'",
			)
		}
		return fmt.Errorf("resolve personal environment: %w", err)
	}

	// --ask falls back to keep in non-interactive mode.
	effectiveAsk := ask
	if ask && !isStdinTerminal() {
		fmt.Fprintln(env.Out, "warning: --ask has no effect in non-interactive mode - falling back to keep")
		effectiveAsk = false
	}

	if err := devPushVerifyAndCreateServices(ctx, env, wx, projectID, personalEnv.EnvName, wxPath); err != nil {
		return err
	}

	// Resource push.
	flags := conflict.Flags{Overwrite: overwrite, Ask: effectiveAsk}
	created, updated, unchanged, skipped, failed := devPushApplyResources(ctx, env, wx, flags)

	if unchanged > 0 {
		fmt.Fprintf(env.Out, "Push complete: %d created · %d updated · %d unchanged · %d skipped · %d failed\n",
			created, updated, unchanged, skipped, failed)
	} else {
		fmt.Fprintf(env.Out, "Push complete: %d created · %d updated · %d skipped · %d failed\n",
			created, updated, skipped, failed)
	}

	if failed > 0 {
		return clierror.ErrPartial("some resources failed - fix failed entries and re-run")
	}
	return nil
}

// devPushResolveProject validates that a tenant and project are resolvable (fail-fast).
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
	if projectID == "" {
		return "", clierror.ErrUsage("cannot resolve project - set --project, WESTYX_PROJECT, or add a workspace block to the .wx file")
	}
	return projectID, nil
}

// devPushVerifyAndCreateServices ensures every existing service ID belongs to personalEnvName
// and creates missing services directly inside personalEnvName (never a shared env).
func devPushVerifyAndCreateServices(ctx context.Context, env *Env, wx wxfile.File, projectID, personalEnvName, wxPath string) error {
	if err := devPushVerifyExistingServices(ctx, env.Client, wx.Services, projectID, personalEnvName); err != nil {
		return err
	}
	return devPushCreateMissingServices(ctx, env.Client, wx, projectID, personalEnvName, wxPath)
}

func devPushVerifyExistingServices(ctx context.Context, client *api.Client, services []wxfile.Service, projectID, personalEnvName string) error {
	var existing []wxfile.Service
	for _, svc := range services {
		if svc.ID != "" {
			existing = append(existing, svc)
		}
	}
	if len(existing) == 0 {
		return nil
	}
	personalServices, err := client.ListServices(ctx, projectID, personalEnvName)
	if err != nil {
		return fmt.Errorf("list personal environment services: %w", err)
	}
	allowedIDs := make(map[string]bool, len(personalServices))
	for _, ps := range personalServices {
		allowedIDs[ps.ID] = true
	}
	for _, svc := range existing {
		if !allowedIDs[svc.ID] {
			return clierror.ErrAuth(fmt.Sprintf(
				"service %q (id %s) does not belong to your personal environment %q - "+
					"'westyx dev push' refuses to mutate shared environments; use 'westyx push --env <env>' instead",
				svc.Name, svc.ID, personalEnvName,
			))
		}
	}
	return nil
}

func devPushCreateMissingServices(ctx context.Context, client *api.Client, wx wxfile.File, projectID, personalEnvName, wxPath string) error {
	for i, svc := range wx.Services {
		if svc.ID != "" {
			continue
		}
		req := api.NewServiceRequest{
			ProjectID:  projectID,
			Name:       svc.Name,
			Kind:       serviceKind(svc.Type),
			Env:        personalEnvName,
			IsUmbrella: svc.Type == "umbrella",
		}
		result, err := client.CreateService(ctx, req)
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
func devPushApplyResources(ctx context.Context, env *Env, wx wxfile.File, flags conflict.Flags) (created, updated, unchanged, skipped, failed int) {
	existingConfigsByService, configLoadErrs := loadOwnedConfigsByService(ctx, env.Client, wx)
	for _, res := range wx.Resources {
		svcID := serviceIDByName(wx.Services, res.Service)
		var r pushResult
		if res.Kind == wxfile.Config && configLoadErrs[svcID] != nil {
			r = pushResult{statusFailed, fmt.Sprintf("list existing configs: %v", configLoadErrs[svcID])}
		} else {
			r = pushResource(ctx, env.Client, svcID, res, pushResourceOpts{
				defaults:        wx.Defaults,
				flags:           flags,
				existingConfigs: existingConfigsByService[svcID],
			})
		}
		printResourceLine(env.Out, r.status, res.Kind, res.Key, r.note)
		switch r.status {
		case statusCreated:
			created++
		case statusUpdated:
			updated++
		case statusUnchanged:
			unchanged++
		case statusSkipped:
			skipped++
		case statusFailed:
			failed++
		}
	}
	return created, updated, unchanged, skipped, failed
}

// loadOwnedConfigsByService fetches existing service-owned configs once per service so pushConfig
// can distinguish CREATED vs UPDATED vs UNCHANGED even though POST /configs upserts with 201.
// Errors are recorded per service so callers fail closed instead of silently overwriting kept keys.
func loadOwnedConfigsByService(ctx context.Context, client *api.Client, wx wxfile.File) (map[string]map[string]json.RawMessage, map[string]error) {
	out := make(map[string]map[string]json.RawMessage)
	errs := make(map[string]error)
	seen := make(map[string]bool)
	for _, res := range wx.Resources {
		if res.Kind != wxfile.Config {
			continue
		}
		svcID := serviceIDByName(wx.Services, res.Service)
		if svcID == "" || seen[svcID] {
			continue
		}
		seen[svcID] = true
		items, err := client.ListConfigs(ctx, svcID)
		if err != nil {
			errs[svcID] = err
			continue
		}
		m := make(map[string]json.RawMessage, len(items))
		for _, item := range items {
			if strings.HasPrefix(item.Source, "umbrella:") {
				continue
			}
			m[item.Key] = item.Value
		}
		out[svcID] = m
	}
	return out, errs
}

type pushResourceOpts struct {
	defaults        wxfile.Defaults
	flags           conflict.Flags
	existingConfigs map[string]json.RawMessage
}

func pushResource(ctx context.Context, client *api.Client, svcID string, res wxfile.Resource, opts pushResourceOpts) pushResult {
	switch res.Kind {
	case wxfile.Secret:
		return pushSecret(ctx, client, svcID, res)
	case wxfile.Config:
		policy := conflict.EffectivePolicy(res.OnConflict, opts.defaults.OnConflict)
		return pushConfig(ctx, client, svcID, res, policy, opts.flags, opts.existingConfigs)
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
	policy conflict.Policy, flags conflict.Flags, existingConfigs map[string]json.RawMessage) pushResult {

	if existingVal, exists := existingConfigs[res.Key]; exists {
		if configValueMatches(existingVal, res.Value) {
			return pushResult{statusUnchanged, ""}
		}
		return resolveConfigConflict(ctx, client, svcID, res, policy, flags)
	}

	err := client.CreateConfig(ctx, svcID, res.Key, res.Value)
	if err == nil {
		return pushResult{statusCreated, ""}
	}

	var ce *api.ErrConflict
	if !errors.As(err, &ce) {
		return pushResult{statusFailed, err.Error()}
	}

	return resolveConfigConflict(ctx, client, svcID, res, policy, flags)
}

func configValueMatches(existing json.RawMessage, want string) bool {
	trimmed := bytes.TrimSpace(existing)
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return s == want
	}
	return string(trimmed) == want
}

func resolveConfigConflict(ctx context.Context, client *api.Client, svcID string, res wxfile.Resource,
	policy conflict.Policy, flags conflict.Flags) pushResult {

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
	case statusUnchanged:
		label = "  UNCHANGED"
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

const serviceTypeMobile = "mobile"

func serviceKind(typ string) string {
	switch typ {
	case "frontend":
		return "frontend"
	case serviceTypeMobile:
		return serviceTypeMobile
	default:
		return "backend"
	}
}

var validServiceTypes = map[string]bool{
	"backend":         true,
	"frontend":        true,
	serviceTypeMobile: true,
	"umbrella":        true,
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
			violations = append(violations, fmt.Sprintf("%s: invalid type %q (must be backend, frontend, mobile, or umbrella)", ref, svc.Type))
		}
	}
	return violations
}

func validateMobileSecrets(services []wxfile.Service, resources []wxfile.Resource) []string {
	mobileServices := make(map[string]bool)
	for _, svc := range services {
		if svc.Type == serviceTypeMobile && svc.Name != "" {
			mobileServices[svc.Name] = true
		}
	}
	if len(mobileServices) == 0 {
		return nil
	}
	var violations []string
	for _, res := range resources {
		if res.Kind == wxfile.Secret && mobileServices[res.Service] {
			violations = append(violations, fmt.Sprintf(
				"secret %q: mobile service %q cannot store secrets - move to a backend service",
				res.Key, res.Service,
			))
		}
	}
	return violations
}

func validatePushServicesAndSecrets(wx wxfile.File) error {
	violations := validateServices(wx.Services)
	violations = append(violations, validateMobileSecrets(wx.Services, wx.Resources)...)
	if len(violations) > 0 {
		return clierror.ErrUsage(strings.Join(violations, "\n"))
	}
	return nil
}
