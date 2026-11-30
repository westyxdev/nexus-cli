package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
	"github.com/westyxdev/nexus-cli/internal/wxmap"
)

// DevPullAPI is the subset of api.Client that dev pull needs.
type DevPullAPI interface {
	ListServices(ctx context.Context, projectID, environment string) ([]api.Service, error)
	ListAllResources(ctx context.Context, serviceID string) ([]api.Resource, error)
	GetService(ctx context.Context, idOrName, projectID, environment string) (api.Service, error)
}

var devPullCmd = &cobra.Command{
	Use:   "pull",
	Short: "Download the project's current resource state to a .wx file",
	RunE: func(cmd *cobra.Command, args []string) error {
		outPath, _ := cmd.Flags().GetString("output")
		service, _ := cmd.Flags().GetString("service")
		yes, _ := cmd.Flags().GetBool("yes")
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunDevPull(cmd.Context(), env, env.Client, outPath, yes, service)
	},
}

func init() {
	devPullCmd.Flags().String("output", ".westyx/.wx", "Output file path")
	devPullCmd.Flags().String("service", "", "Pull one service only (surgical merge)")
	devPullCmd.Flags().BoolP("yes", "y", false, "Skip overwrite confirmation")
	devPullCmd.Flags().String("env", "", "Environment to pull from (falls back to the active default)")
	devCmd.AddCommand(devPullCmd)
}

// RunDevPull is the testable entry point for westyx dev pull.
// yes skips the overwrite prompt. service limits to a single service (surgical merge).
func RunDevPull(ctx context.Context, env *Env, pullAPI DevPullAPI, outPath string, yes bool, service string) error {
	// Reject if outPath is an existing directory.
	if info, err := os.Stat(outPath); err == nil && info.IsDir() {
		return clierror.ErrUsage(fmt.Sprintf("%q is a directory - specify a file path", outPath))
	}

	// If --service is set, delegate to surgical merge path (issue #23).
	if service != "" {
		return runDevPullService(ctx, env, pullAPI, outPath, yes, service)
	}

	// Check if the file already exists and prompt/abort as needed.
	if _, err := os.Stat(outPath); err == nil {
		proceed, gerr := Gate(env.In, env.Out, GateOpts{
			Yes:         yes,
			Default:     true,
			Prompt:      fmt.Sprintf("⚠ %s exists and will be overwritten. Continue?", outPath),
			NoTTYReason: fmt.Sprintf("%s exists. Refusing to overwrite without --yes.", outPath),
		})
		if gerr != nil {
			return gerr
		}
		if !proceed {
			return nil
		}
	}

	return fullPull(ctx, env, pullAPI, outPath)
}

func fullPull(ctx context.Context, env *Env, pullAPI DevPullAPI, outPath string) error {
	services, err := pullAPI.ListServices(ctx, env.ProjectID, env.Environment)
	if err != nil {
		return err
	}
	if err := refuseSameNamedServices(services); err != nil {
		return err
	}

	loaded := make([]svcWithRes, 0, len(services))
	totalResources := 0
	for _, svc := range services {
		var res []api.Resource
		if !svc.IsUmbrella {
			res, err = pullAPI.ListAllResources(ctx, svc.ID)
			if err != nil {
				return err
			}
		}
		loaded = append(loaded, svcWithRes{svc, res})
		totalResources += len(res)
	}

	f := buildPullWxFile(env, loaded)
	if err := writeWxToPath(outPath, f); err != nil {
		return err
	}

	from := ""
	if env.Environment != "" {
		from = " from " + env.Environment
	}
	fmt.Fprintf(env.Out, "✓ Pulled %d services · %d resources%s → %s\n",
		len(services), totalResources, from, outPath)
	for _, sr := range loaded {
		counts := resourceCounts(sr.resources)
		fmt.Fprintf(env.Out, "  %-12s %d configs  %d secrets%s  %d flags\n",
			sr.svc.Name, counts[0], counts[1], notSetNote(sr.resources), counts[2])
	}
	return nil
}

// refuseSameNamedServices stops a pull that would write two environments' services into one block.
func refuseSameNamedServices(services []api.Service) error {
	envs := map[string][]string{}
	var order []string
	for _, svc := range services {
		if _, seen := envs[svc.Name]; !seen {
			order = append(order, svc.Name)
		}
		envs[svc.Name] = append(envs[svc.Name], svc.Env)
	}
	for _, name := range order {
		if len(envs[name]) > 1 {
			return clierror.ErrUsage(fmt.Sprintf(
				"✗ Service %q exists in more than one environment (%s). Pull one environment: westyx dev pull --env <environment>",
				name, strings.Join(envs[name], ", ")))
		}
	}
	return nil
}

type svcWithRes struct {
	svc       api.Service
	resources []api.Resource
}

func buildPullWxFile(env *Env, loaded []svcWithRes) wxfile.File {
	f := wxfile.File{
		Workspace: wxfile.Workspace{
			Tenant:  env.TenantID,
			Project: env.ProjectID,
		},
		Defaults: wxfile.Defaults{OnConflict: "keep"},
	}
	for _, sr := range loaded {
		f.Services = append(f.Services, wxmap.Service(sr.svc))
		f.Resources = append(f.Resources, wxmap.Resources(sr.svc.Name, sr.resources)...)
	}
	return f
}

func writeWxToPath(outPath string, f wxfile.File) (err error) {
	dir := outPath[:len(outPath)-len(lastPathSegment(outPath))]
	if dir != "" && dir != "./" {
		if err := os.MkdirAll(dir, 0750); err != nil {
			return err
		}
	}
	fh, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := fh.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	return wxfile.Write(fh, f)
}

func lastPathSegment(path string) string {
	i := strings.LastIndexByte(path, '/')
	if i < 0 {
		return path
	}
	return path[i+1:]
}

// notSetNote says how many of the secrets have no value, or nothing when all do.
func notSetNote(resources []api.Resource) string {
	n := 0
	for _, r := range resources {
		if r.Kind == "secret" && r.NotSet {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" (%d not set)", n)
}

func resourceCounts(resources []api.Resource) [3]int {
	var counts [3]int // 0=config, 1=secret, 2=flag
	for _, r := range resources {
		switch r.Kind {
		case "config":
			counts[0]++
		case "secret":
			counts[1]++
		case "flag":
			counts[2]++
		}
	}
	return counts
}

func runDevPullService(ctx context.Context, env *Env, pullAPI DevPullAPI, outPath string, yes bool, serviceArg string) error {
	svc, err := pullAPI.GetService(ctx, serviceArg, env.ProjectID, env.Environment)
	if err != nil {
		return err
	}

	wantedWS := wxfile.Workspace{Tenant: env.TenantID, Project: env.ProjectID}

	// When file exists: check workspace, prompt if needed.
	if _, statErr := os.Stat(outPath); statErr == nil {
		return devPullServiceExisting(ctx, env, pullAPI, outPath, yes, svc, wantedWS)
	}

	// File absent: write a single-service .wx, no prompt.
	return devPullServiceNew(ctx, env, pullAPI, outPath, svc, wantedWS)
}

func devPullServiceExisting(ctx context.Context, env *Env, pullAPI DevPullAPI, outPath string, yes bool, svc api.Service, wantedWS wxfile.Workspace) error {
	// Parse and check workspace mismatch.
	fh, err := os.Open(outPath)
	if err != nil {
		return err
	}
	existing, err := wxfile.Parse(fh)
	fh.Close() //nolint:errcheck
	if err != nil {
		return err
	}

	// Workspace check.
	if err := devPullCheckWorkspace(existing, wantedWS, outPath); err != nil {
		return err
	}

	proceed, gerr := Gate(env.In, env.Out, GateOpts{
		Yes:         yes,
		Default:     true,
		Prompt:      fmt.Sprintf("⚠ %s exists. Replace blocks for %q?", outPath, svc.Name),
		NoTTYReason: fmt.Sprintf("%s exists. Refusing to replace blocks for %q without --yes.", outPath, svc.Name),
	})
	if gerr != nil {
		return gerr
	}
	if !proceed {
		return nil
	}

	res, err := devPullServiceResources(ctx, pullAPI, svc)
	if err != nil {
		return err
	}

	wxSvc := wxmap.Service(svc)
	wxRes := wxmap.Resources(svc.Name, res)

	merged, err := wxfile.Merge(existing, wantedWS, wxSvc, wxRes)
	if err != nil {
		return clierror.ErrUsage(err.Error())
	}
	if err := writeWxToPath(outPath, merged); err != nil {
		return err
	}
	fmt.Fprintf(env.Out, "✓ Replaced blocks for %s · %d resources → %s\n", svc.Name, len(res), outPath)
	return nil
}

func devPullCheckWorkspace(existing wxfile.File, wantedWS wxfile.Workspace, outPath string) error {
	if (existing.Workspace.Tenant != "" || existing.Workspace.Project != "") &&
		(existing.Workspace.Tenant != wantedWS.Tenant || existing.Workspace.Project != wantedWS.Project) {
		return clierror.ErrUsage(fmt.Sprintf(
			"workspace mismatch: file bound to (%s/%s), requested (%s/%s).\n"+
				"  Remediation options:\n"+
				"  1. Delete %s and re-run dev pull.\n"+
				"  2. Use --tenant and --project to match the file's workspace.",
			existing.Workspace.Tenant, existing.Workspace.Project,
			wantedWS.Tenant, wantedWS.Project, outPath,
		))
	}
	return nil
}

func devPullServiceNew(ctx context.Context, env *Env, pullAPI DevPullAPI, outPath string, svc api.Service, wantedWS wxfile.Workspace) error {
	res, err := devPullServiceResources(ctx, pullAPI, svc)
	if err != nil {
		return err
	}
	f := wxfile.File{
		Workspace: wantedWS,
		Defaults:  wxfile.Defaults{OnConflict: "keep"},
		Services:  []wxfile.Service{wxmap.Service(svc)},
		Resources: wxmap.Resources(svc.Name, res),
	}
	if err := writeWxToPath(outPath, f); err != nil {
		return err
	}
	fmt.Fprintf(env.Out, "✓ Pulled %s · %d resources → %s\n", svc.Name, len(res), outPath)
	return nil
}

func devPullServiceResources(ctx context.Context, pullAPI DevPullAPI, svc api.Service) ([]api.Resource, error) {
	var res []api.Resource
	if !svc.IsUmbrella {
		var err error
		res, err = pullAPI.ListAllResources(ctx, svc.ID)
		if err != nil {
			return nil, err
		}
	}
	return res, nil
}
