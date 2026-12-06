package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

// PushOptions configures RunPush for pushing a reviewed .wx manifest to a shared non_prod environment.
type PushOptions struct {
	WxPath    string
	EnvSlug   string
	DryRun    bool
	Overwrite bool
}

var pushCmd = &cobra.Command{
	Use:   "push [file]",
	Short: "Push a reviewed .wx file to a shared non-production environment",
	Long: `Push classified secrets, configs, and feature flags from a reviewed .wx file
(produced by "westyx analyze") into a project's shared non-production environment.

If --env is omitted (and WESTYX_ENV is unset), Nexus selects the project's
import-source environment (is_import_source=true), falling back to the
lowest-priority enabled non_prod environment. Saved default environments in
.westyx/config do not override this selection. Production-grade (prod_grade)
environments are refused; use environment promotion for staging/production.

Existing service-owned keys are preserved by default (skipped, ignoring
per-item on_conflict settings). Pass --overwrite (or --force) to update
existing keys, or --dry-run to preview without writing.`,
	Args: maxArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		envSlug, _ := cmd.Flags().GetString("env")
		dryRun, _ := cmd.Flags().GetBool("dry-run")
		overwrite, _ := cmd.Flags().GetBool("overwrite")
		force, _ := cmd.Flags().GetBool("force")

		// Only explicit --env or WESTYX_ENV overrides import-source auto-resolution.
		if envSlug == "" {
			envSlug = strings.TrimSpace(os.Getenv("WESTYX_ENV"))
		}

		cwd, _ := os.Getwd()
		wxPath := resolveDefaultWxInput(args, cwd)

		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunPush(cmd.Context(), env, PushOptions{
			WxPath:    wxPath,
			EnvSlug:   envSlug,
			DryRun:    dryRun,
			Overwrite: overwrite || force,
		})
	},
}

func init() {
	pushCmd.Flags().String("env", "", "Target shared non_prod environment slug (defaults to project's import source)")
	pushCmd.Flags().Bool("dry-run", false, "Preview creates, updates, and skips without writing")
	pushCmd.Flags().Bool("overwrite", false, "Update existing keys in the target environment")
	pushCmd.Flags().Bool("force", false, "Alias for --overwrite")
	rootCmd.AddCommand(pushCmd)
}

func resolveDefaultWxInput(args []string, cwd string) string {
	if len(args) == 1 {
		return args[0]
	}
	candidate := defaultWxPath(cwd)
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return filepath.Join(cwd, ".wx")
}

// RunPush is the testable entry point for westyx push.
func RunPush(ctx context.Context, env *Env, opts PushOptions) error {
	f, err := os.Open(opts.WxPath)
	if err != nil {
		return fmt.Errorf("cannot open .wx file %q: %w", opts.WxPath, err)
	}
	wx, err := wxfile.Parse(f)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("parse %q: %w", opts.WxPath, err)
	}

	if violations := validateServices(wx.Services); len(violations) > 0 {
		return clierror.ErrUsage(strings.Join(violations, "\n"))
	}
	if err := validateSharedPushResources(wx.Services, wx.Resources); err != nil {
		return err
	}

	tenantID, projectID, err := resolveSharedPushWorkspace(ctx, env, wx)
	if err != nil {
		return err
	}
	env.Client.SetTenantID(tenantID)

	targetEnv, err := resolveSharedNonProdEnv(ctx, env.Client, projectID, opts.EnvSlug)
	if err != nil {
		return err
	}

	if opts.DryRun {
		fmt.Fprintf(env.Out, "Dry run against shared environment %q (no changes will be written)\n", targetEnv.Slug)
	} else {
		fmt.Fprintf(env.Out, "Pushing to shared environment %q\n", targetEnv.Slug)
	}

	svcIDByName, err := resolveSharedServices(ctx, env, projectID, targetEnv.Slug, wx.Services, opts.DryRun)
	if err != nil {
		return formatSharedPermissionError(err, targetEnv.Slug)
	}

	existingBySvc, err := loadExistingKeysByService(ctx, env.Client, svcIDByName, targetEnv.Slug)
	if err != nil {
		return formatSharedPermissionError(err, targetEnv.Slug)
	}

	created, updated, skipped, failed := applySharedResources(ctx, env, wx.Resources, svcIDByName, existingBySvc, targetEnv.Slug, opts)

	if opts.DryRun {
		fmt.Fprintf(env.Out, "Dry run complete (%s): %d would create · %d would update · %d would skip · %d failed\n",
			targetEnv.Slug, created, updated, skipped, failed)
	} else {
		fmt.Fprintf(env.Out, "Push complete (%s): %d created · %d updated · %d skipped · %d failed\n",
			targetEnv.Slug, created, updated, skipped, failed)
	}

	if failed > 0 {
		return clierror.ErrPartial("some resources failed - fix failed entries and re-run")
	}
	return nil
}

func resolveSharedPushWorkspace(ctx context.Context, env *Env, wx wxfile.File) (tenantID, projectID string, err error) {
	tenantID = env.TenantID
	if tenantID == "" {
		tenantID = wx.Workspace.Tenant
	}
	if tenantID == "" {
		return "", "", clierror.ErrUsage("cannot resolve tenant - set --tenant, WESTYX_TENANT, or add a workspace block to the .wx file")
	}
	projectID = env.ProjectID
	if projectID == "" {
		projectID = wx.Workspace.Project
	}
	if projectID == "" {
		return "", "", clierror.ErrUsage("cannot resolve project - set --project, WESTYX_PROJECT, or add a workspace block to the .wx file")
	}
	errOut := env.Err
	if errOut == nil {
		errOut = env.Out
	}
	tenantID, projectID = resolveContextNames(ctx, env.Client, errOut, tenantID, projectID)
	if !isUUID(tenantID) {
		return "", "", clierror.ErrUsage(fmt.Sprintf("could not resolve tenant %q to a valid tenant ID", tenantID))
	}
	if !isUUID(projectID) {
		return "", "", clierror.ErrUsage(fmt.Sprintf("could not resolve project %q to a valid project ID", projectID))
	}
	return tenantID, projectID, nil
}

type scopedResourceKey struct {
	service string
	resourceKey
}

func validateSharedPushResources(services []wxfile.Service, resources []wxfile.Resource) error {
	known := make(map[string]bool, len(services))
	for _, s := range services {
		if known[s.Name] {
			return clierror.ErrUsage(fmt.Sprintf("duplicate service %q in .wx file", s.Name))
		}
		known[s.Name] = true
	}
	seen := make(map[scopedResourceKey]struct{}, len(resources))
	for _, r := range resources {
		if !known[r.Service] {
			return clierror.ErrUsage(fmt.Sprintf("resource %s %q references unknown service %q", r.Kind, r.Key, r.Service))
		}
		k := scopedResourceKey{service: r.Service, resourceKey: resourceKey{kind: r.Kind, key: r.Key}}
		if _, dup := seen[k]; dup {
			return clierror.ErrUsage(fmt.Sprintf("duplicate %s %q for service %q in .wx file", r.Kind, r.Key, r.Service))
		}
		seen[k] = struct{}{}
	}
	return nil
}

// isNonProdEnv fails closed: only environments explicitly classed as non_prod without conflicting sensitivity pass.
func isNonProdEnv(e api.ProjectEnvironment) bool {
	if e.EnvClass != "non_prod" {
		return false
	}
	return e.Sensitivity == "" || e.Sensitivity == "non_prod"
}

// resolveSharedNonProdEnv selects an explicit --env slug or falls back to the project's
// enabled non_prod import source (or lowest-priority enabled non_prod environment).
func resolveSharedNonProdEnv(ctx context.Context, client *api.Client, projectID, requestedSlug string) (api.ProjectEnvironment, error) {
	if strings.HasPrefix(requestedSlug, "dev-") {
		return api.ProjectEnvironment{}, clierror.ErrUsage(
			fmt.Sprintf("environment %q is a personal dev environment - use 'westyx dev push' instead", requestedSlug))
	}

	pe, err := client.ListEnvironments(ctx, projectID)
	if err != nil {
		return api.ProjectEnvironment{}, fmt.Errorf("list project environments: %w", err)
	}

	if requestedSlug != "" {
		return findExplicitNonProdEnv(pe.Environments, requestedSlug)
	}
	return selectDefaultNonProdEnv(pe.Environments)
}

func findExplicitNonProdEnv(envs []api.ProjectEnvironment, slug string) (api.ProjectEnvironment, error) {
	for _, e := range envs {
		if e.Slug != slug {
			continue
		}
		if !e.Enabled {
			return api.ProjectEnvironment{}, clierror.ErrUsage(
				fmt.Sprintf("environment %q is disabled and cannot be pushed to", slug))
		}
		if !isNonProdEnv(e) {
			return api.ProjectEnvironment{}, clierror.ErrUsage(
				fmt.Sprintf("environment %q is not a non_prod environment (env_class=%q); 'westyx push' only targets shared non_prod environments - use environment promotion instead", slug, e.EnvClass))
		}
		return e, nil
	}
	return api.ProjectEnvironment{}, clierror.ErrUsage(
		fmt.Sprintf("environment %q not found in project (run 'westyx env list' to see available environments)", slug))
}

func selectDefaultNonProdEnv(envs []api.ProjectEnvironment) (api.ProjectEnvironment, error) {
	var candidates []api.ProjectEnvironment
	for _, e := range envs {
		if !e.Enabled || !isNonProdEnv(e) {
			continue
		}
		if e.IsImportSource {
			return e, nil
		}
		candidates = append(candidates, e)
	}
	if len(candidates) == 0 {
		return api.ProjectEnvironment{}, clierror.ErrUsage(
			"no enabled non_prod environment found in project - create one or pass --env <slug>")
	}
	// Highest level number = lowest priority (Level 5 -> Level 1), tie-break by slug ascending.
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Level != candidates[j].Level {
			return candidates[i].Level > candidates[j].Level
		}
		return candidates[i].Slug < candidates[j].Slug
	})
	return candidates[0], nil
}

// resolveSharedServices maps each .wx service name to its UUID in targetEnv, creating missing
// services unless dryRun is true.
func resolveSharedServices(
	ctx context.Context,
	env *Env,
	projectID, targetEnv string,
	wxServices []wxfile.Service,
	dryRun bool,
) (map[string]string, error) {
	existing, err := env.Client.ListServices(ctx, projectID, targetEnv)
	if err != nil {
		return nil, fmt.Errorf("list services in %q: %w", targetEnv, err)
	}
	byName := make(map[string]string, len(existing))
	for _, s := range existing {
		byName[s.Name] = s.ID
	}

	resolved := make(map[string]string, len(wxServices))
	for _, svc := range wxServices {
		if id, ok := byName[svc.Name]; ok {
			resolved[svc.Name] = id
			continue
		}
		if dryRun {
			fmt.Fprintf(env.Out, "  WOULD CREATE service  %s (env: %s)\n", svc.Name, targetEnv)
			resolved[svc.Name] = ""
			continue
		}
		created, err := env.Client.CreateService(ctx, api.NewServiceRequest{
			ProjectID:  projectID,
			Name:       svc.Name,
			Kind:       serviceKind(svc.Type),
			IsUmbrella: svc.Type == "umbrella",
			Env:        targetEnv,
		})
		if err != nil {
			return nil, fmt.Errorf("create service %q in %q: %w", svc.Name, targetEnv, err)
		}
		fmt.Fprintf(env.Out, "  CREATED  service  %s (env: %s)\n", svc.Name, targetEnv)
		resolved[svc.Name] = created.ID
	}
	return resolved, nil
}

type resourceKey struct {
	kind wxfile.ResourceType
	key  string
}

func loadExistingKeysByService(
	ctx context.Context,
	client *api.Client,
	svcIDByName map[string]string,
	targetEnv string,
) (map[string]map[resourceKey]bool, error) {
	out := make(map[string]map[resourceKey]bool, len(svcIDByName))
	for name, svcID := range svcIDByName {
		if svcID == "" {
			out[name] = map[resourceKey]bool{}
			continue
		}
		items, err := client.ListAllResources(ctx, svcID)
		if err != nil {
			return nil, fmt.Errorf("list existing resources for service %q in %q: %w", name, targetEnv, err)
		}
		keys := make(map[resourceKey]bool, len(items))
		for _, item := range items {
			// Ignore inherited umbrella values so service-level overrides are created cleanly.
			if item.Source != "" && item.Source != "service" {
				continue
			}
			// Allow filling declared-but-unset secret placeholders without requiring --overwrite.
			if item.Kind == string(wxfile.Secret) && item.NotSet {
				continue
			}
			keys[resourceKey{kind: wxfile.ResourceType(item.Kind), key: item.Key}] = true
		}
		out[name] = keys
	}
	return out, nil
}

func applySharedResources(
	ctx context.Context,
	env *Env,
	resources []wxfile.Resource,
	svcIDByName map[string]string,
	existingBySvc map[string]map[resourceKey]bool,
	targetEnv string,
	opts PushOptions,
) (created, updated, skipped, failed int) {
	for _, res := range resources {
		svcID := svcIDByName[res.Service]
		exists := existingBySvc[res.Service][resourceKey{kind: res.Kind, key: res.Key}]
		r := applyOneSharedResource(ctx, env.Client, svcID, res, exists, targetEnv, opts)
		printSharedResourceLine(env.Out, r.status, opts.DryRun, res.Kind, res.Key, r.note)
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

func applyOneSharedResource(
	ctx context.Context,
	client *api.Client,
	svcID string,
	res wxfile.Resource,
	exists bool,
	targetEnv string,
	opts PushOptions,
) pushResult {
	if res.Kind == wxfile.Secret && res.Value == "" {
		return pushResult{statusSkipped, "no value"}
	}
	if exists && !opts.Overwrite {
		return pushResult{statusSkipped, "(exists - pass --overwrite to update)"}
	}
	if opts.DryRun {
		if exists {
			return pushResult{statusUpdated, "(overwrite)"}
		}
		return pushResult{statusCreated, ""}
	}

	switch res.Kind {
	case wxfile.Secret:
		return applySharedSecret(ctx, client, svcID, res, exists, targetEnv)
	case wxfile.Config:
		return applySharedConfig(ctx, client, svcID, res, exists, targetEnv, opts.Overwrite)
	case wxfile.Flag:
		return applySharedFlag(ctx, client, svcID, res, targetEnv)
	default:
		return pushResult{statusFailed, "unknown resource kind"}
	}
}

func applySharedSecret(ctx context.Context, client *api.Client, svcID string, res wxfile.Resource, exists bool, targetEnv string) pushResult {
	if err := client.CreateSecret(ctx, svcID, res.Key, res.Value); err != nil {
		return pushResult{statusFailed, formatSharedPermissionError(err, targetEnv).Error()}
	}
	if exists {
		return pushResult{statusUpdated, ""}
	}
	return pushResult{statusCreated, ""}
}

func applySharedConfig(ctx context.Context, client *api.Client, svcID string, res wxfile.Resource, exists bool, targetEnv string, overwrite bool) pushResult {
	if exists {
		if err := client.UpdateConfig(ctx, svcID, res.Key, res.Value); err != nil {
			return pushResult{statusFailed, formatSharedPermissionError(err, targetEnv).Error()}
		}
		return pushResult{statusUpdated, ""}
	}
	if err := client.CreateConfig(ctx, svcID, res.Key, res.Value); err != nil {
		var ce *api.ErrConflict
		if errors.As(err, &ce) && !overwrite {
			return pushResult{statusSkipped, "(exists - pass --overwrite to update)"}
		}
		return pushResult{statusFailed, formatSharedPermissionError(err, targetEnv).Error()}
	}
	return pushResult{statusCreated, ""}
}

func applySharedFlag(ctx context.Context, client *api.Client, svcID string, res wxfile.Resource, targetEnv string) pushResult {
	wasCreated, err := client.UpsertFlag(ctx, svcID, res.Key, res.Value == "true")
	if err != nil {
		return pushResult{statusFailed, formatSharedPermissionError(err, targetEnv).Error()}
	}
	if wasCreated {
		return pushResult{statusCreated, ""}
	}
	return pushResult{statusUpdated, ""}
}

func printSharedResourceLine(out interface{ Write([]byte) (int, error) }, status pushStatus, dryRun bool, kind wxfile.ResourceType, key, note string) {
	var label string
	switch status {
	case statusCreated:
		if dryRun {
			label = "  WOULD CREATE"
		} else {
			label = "  CREATED"
		}
	case statusUpdated:
		if dryRun {
			label = "  WOULD UPDATE"
		} else {
			label = "  UPDATED"
		}
	case statusSkipped:
		if dryRun {
			label = "  WOULD SKIP"
		} else {
			label = "  SKIPPED"
		}
	case statusFailed:
		label = "  FAILED "
	}
	line := fmt.Sprintf("%-14s %-8s %s", label, kind, key)
	if note != "" {
		line += "  " + note
	}
	fmt.Fprintln(out, line)
}

func formatSharedPermissionError(err error, targetEnv string) error {
	var ce *clierror.CLIError
	if errors.As(err, &ce) && ce.Code == 3 {
		if strings.Contains(ce.Msg, "env_access_read_only") {
			return clierror.ErrAuth(fmt.Sprintf(
				"permission denied: your project role cannot write to shared environment %q (check role permissions, Access Group rules, or JIT access): %s",
				targetEnv, ce.Msg,
			))
		}
		if strings.Contains(ce.Msg, "insufficient_project_role") {
			return clierror.ErrAuth(fmt.Sprintf(
				"permission denied: your project role cannot modify services in shared environment %q: %s",
				targetEnv, ce.Msg,
			))
		}
	}
	return err
}
