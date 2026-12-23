package cmd

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
	"github.com/westyxdev/nexus-cli/internal/envbuild"
	"github.com/westyxdev/nexus-cli/internal/nexusread"
	"github.com/westyxdev/nexus-cli/internal/projectconfig"
	"github.com/westyxdev/nexus-cli/internal/runner"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

var devRunCmd = &cobra.Command{
	Use:   "run [script-name] [-- command]",
	Short: "Start a process with Nexus values injected as environment variables",
	RunE: func(cmd *cobra.Command, args []string) error {
		dashIdx := cmd.ArgsLenAtDash()
		var scriptArg string
		var commandArgs []string
		if dashIdx >= 0 {
			if dashIdx > 1 {
				return clierror.ErrInvocation(fmt.Sprintf("unexpected argument %q before '--' - pass at most one script name", args[1]))
			}
			if dashIdx == 1 {
				scriptArg = args[0]
			}
			commandArgs = args[dashIdx:]
			if len(commandArgs) == 0 {
				return clierror.ErrInvocation("missing command after '--'")
			}
		} else if len(args) > 1 {
			return clierror.ErrInvocation(fmt.Sprintf("unexpected argument %q - use '-- <command>' for ad-hoc commands", args[1]))
		} else if len(args) == 1 {
			scriptArg = args[0]
		}

		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		env.Verbose, _ = cmd.Flags().GetBool("verbose")
		env.Service, _ = cmd.Flags().GetString("service")
		return RunDevRunArgs(cmd.Context(), env, env.Client, scriptArg, commandArgs, "", DevRunExec{
			ExecScript: runner.ExecScript,
			RunScript:  runner.RunScript,
			RunArgs:    runner.RunArgs,
		})
	},
}

func init() {
	devRunCmd.Flags().BoolP("verbose", "v", false, "Also list the names of the variables passed to the process")
	devRunCmd.Flags().String("service", "", "Service to run as (exports its endpoint and scopes values; overrides a script's service)")
	devCmd.AddCommand(devRunCmd)
}

// DevRunExec holds the process execution hooks used by dev run.
type DevRunExec struct {
	ExecScript func(base, extra []string, command string) error
	RunScript  func(base, extra []string, command string) error
	RunArgs    func(ctx context.Context, base, extra, argv []string) error
}

// RunDevRun executes westyx dev run; execFn replaces the process for backend scripts and runFn supervises frontend ones.
func RunDevRun(
	ctx context.Context,
	env *Env,
	runAPI DevRunAPI,
	scriptArg, commandOverride string,
	execFn, runFn func(base, extra []string, command string) error,
) error {
	return RunDevRunArgs(ctx, env, runAPI, scriptArg, nil, commandOverride, DevRunExec{
		ExecScript: execFn,
		RunScript:  runFn,
		RunArgs:    runner.RunArgs,
	})
}

// RunDevRunArgs executes westyx dev run. When commandArgs is non-empty (ad-hoc
// `-- <cmd> [args...]`), it executes directly via execHooks.RunArgs without sh -c.
func RunDevRunArgs(
	ctx context.Context,
	env *Env,
	runAPI DevRunAPI,
	scriptArg string,
	commandArgs []string,
	commandOverride string,
	execHooks DevRunExec,
) error {
	configPath := workspaceConfigPath(env.CWD)
	displayOverride := commandOverride
	if len(commandArgs) > 0 {
		displayOverride = formatDisplayArgs(commandArgs)
	}
	allowMissingConfig := scriptArg == "" && displayOverride != "" && env.Service != ""

	cfg, err := devRunLoadConfig(configPath, allowMissingConfig)
	if err != nil {
		return err
	}

	scriptName, script, isOverride, err := devRunResolveTargetScript(cfg, scriptArg, displayOverride, env.Service)
	if err != nil {
		return err
	}

	wxFile, wxPath, profileUnreachable, err := devRunLoadProfile(ctx, env, runAPI, scriptName, script)
	if err != nil {
		return err
	}

	command := script.Command

	// Live read: prefer live Nexus, fall back atomically to the cached snapshot.
	resources, src, err := devRunResolveResources(ctx, env, runAPI, wxFile, wxPath, profileUnreachable)
	if err != nil {
		return err
	}

	resources = devRunScriptResources(wxFile, script, resources)

	devRunWarnNotSet(env, resources)

	// Build env.
	nexusEnv, err := envbuild.Build(resources)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}

	target, err := devRunServiceEndpoint(ctx, env, runAPI, scriptName, script)
	if err != nil {
		return err
	}
	if target.Endpoint != "" {
		nexusEnv = append(nexusEnv, serviceEndpointEnv+"="+target.Endpoint)
	}
	tunnelEnv, closeTunnelProxy, err := devRunEphemeralProxy(ctx, env, target)
	if err != nil {
		return err
	}
	if closeTunnelProxy != nil {
		defer closeTunnelProxy()
		nexusEnv = append(nexusEnv, tunnelEnv...)
	}
	broker, closeBroker, err := devRunBroker(ctx, env, target)
	if err != nil {
		return err
	}
	if broker != nil {
		defer closeBroker()
		nexusEnv = append(nexusEnv, devBrokerEnv+"="+broker.URL())
	}

	if !env.Quiet {
		devRunBanner(env.Err, devRunBannerInfo{
			Script: scriptName, Command: command, Override: isOverride,
			Tenant:      cmp.Or(cfg.TenantName, cfg.Tenant, env.TenantID),
			Project:     cmp.Or(cfg.ProjectName, cfg.Project, env.ProjectID),
			Environment: env.Environment,
			Target:      target,
			Vars:        devRunVars(resources), Verbose: env.Verbose,
			Cached:  src == nexusread.SourceCached,
			Browser: broker != nil,
		}, time.Now())
	}

	return devRunDispatch(ctx, execHooks, broker != nil || closeTunnelProxy != nil, withoutKeys(os.Environ(), nexusEnv), nexusEnv, commandArgs, command)
}

func devRunResolveResources(ctx context.Context, env *Env, runAPI DevRunAPI, wxFile wxfile.File, wxPath string, profileUnreachable bool) ([]wxfile.Resource, nexusread.Source, error) {
	if profileUnreachable {
		return nil, nexusread.SourceCached, nil
	}
	resources, src, err := nexusread.Resolve(ctx, wxFile, runAPI, 2*time.Second)
	if err != nil {
		return nil, src, err
	}
	if runAPI != nil && src == nexusread.SourceCached {
		if wxPath != "" {
			fmt.Fprintf(env.Err, "⚠ Nexus unreachable - using cached values from %s\n", wxPath)
		} else {
			fmt.Fprintf(env.Err, "⚠ Nexus unreachable and no local .wx cache found - running without injected Nexus values\n")
		}
	}
	return resources, src, nil
}

func devRunDispatch(ctx context.Context, execHooks DevRunExec, hasBroker bool, baseEnv, nexusEnv, commandArgs []string, command string) error {
	if len(commandArgs) > 0 {
		// RunArgs always supervises the child process directly (no sh -c), so
		// defer broker.Close() stays active for frontend services too.
		runArgs := execHooks.RunArgs
		if runArgs == nil {
			runArgs = runner.RunArgs
		}
		return runArgs(ctx, baseEnv, nexusEnv, commandArgs)
	}
	start := execHooks.ExecScript
	if hasBroker {
		start = devRunSupervisor(execHooks.RunScript)
	}
	return start(baseEnv, nexusEnv, command)
}

// formatDisplayArgs renders argv for the stderr banner without affecting execution.
func formatDisplayArgs(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		if a == "" || strings.ContainsAny(a, " \t\n\"'") {
			parts[i] = fmt.Sprintf("%q", a)
		} else {
			parts[i] = a
		}
	}
	return strings.Join(parts, " ")
}

// devRunResolveTargetScript resolves a named/default script, or synthesizes an ad-hoc script when -- <command> has no run block.
func devRunResolveTargetScript(cfg projectconfig.Config, scriptArg, commandOverride, serviceOverride string) (string, projectconfig.Script, bool, error) {
	if scriptArg == "" && commandOverride != "" && (!cfg.HasRunBlock || cfg.DefaultScript == "") {
		return "", projectconfig.Script{Command: commandOverride, Service: cmp.Or(serviceOverride, cfg.Service)}, false, nil
	}
	scriptName, err := devRunResolveScriptName(cfg, scriptArg)
	if err != nil {
		return "", projectconfig.Script{}, false, err
	}
	script, ok := cfg.Scripts[scriptName]
	if !ok {
		names := sortedScriptNames(cfg.Scripts)
		return "", projectconfig.Script{}, false, clierror.ErrUsage(fmt.Sprintf("✗ Script %q not found. Available scripts: %s", scriptName, strings.Join(names, ", ")))
	}
	isOverride := commandOverride != ""
	if isOverride {
		script.Command = commandOverride
	}
	if serviceOverride != "" {
		script.Service = serviceOverride
	}
	return scriptName, script, isOverride, nil
}

// devRunScriptResources keeps the resources of the script's service; a script that names none, or one the .wx does not know, gets them all.
func devRunScriptResources(f wxfile.File, script projectconfig.Script, resources []wxfile.Resource) []wxfile.Resource {
	if script.Service == "" {
		return resources
	}
	name := ""
	for _, svc := range f.Services {
		if svc.Name == script.Service || svc.ID == script.Service {
			name = svc.Name
			break
		}
	}
	if name == "" {
		return resources
	}
	own := make([]wxfile.Resource, 0, len(resources))
	for _, r := range resources {
		if r.Service == name {
			own = append(own, r)
		}
	}
	return own
}

// devRunWarnNotSet names every secret that is declared without a value. It survives --quiet: the
// application will not receive these, and nothing else on the developer's machine says so.
func devRunWarnNotSet(env *Env, resources []wxfile.Resource) {
	for _, r := range resources {
		if r.Kind == wxfile.Secret && r.NotSet {
			fmt.Fprintf(env.Err, "⚠ secret %s (%s) has no value yet - the application will not receive it; set it with 'westyx secret set %s <value> --service=%s'\n",
				r.Key, r.Service, r.Key, r.Service)
		}
	}
}

// devRunTarget is the service a script's process is pointed at; the zero value
// means the script names none.
type devRunTarget struct {
	Name, Endpoint string
	Kind           string    // "frontend", "mobile", "backend", or "" when an older credential did not record it
	Env            string    // the service's environment, "" when unknown
	Unreached      []string  // set when the session does not reach Env: what it does reach
	FromCredential bool      // Nexus did not answer; dev-credentials.json did
	ExpiresAt      time.Time // the Developer WIF session the process will use
}

// DevRunAPI is what dev run needs from the API. nil runs offline from the
// cached .wx.
type DevRunAPI interface {
	nexusread.ResourceAPI
	GetService(ctx context.Context, idOrName, projectID, environment string) (api.Service, error)
}

// serviceEndpointEnv is the variable the SDKs read when their config names no
// endpoint; through the endpoint they also find the developer's credential.
const serviceEndpointEnv = "WESTYX_SERVICE_ENDPOINT"

// devRunServiceEndpoint exports the endpoint of the service the script names,
// after checking that a usable Developer WIF credential exists for it - the
// process cannot explain a missing one, it can only fail at first use. A script
// that names no service is legitimate - not every process uses an SDK - so it
// gets a notice, not an error.
func devRunServiceEndpoint(ctx context.Context, env *Env, runAPI DevRunAPI, scriptName string, script projectconfig.Script) (devRunTarget, error) {
	if script.Service == "" {
		if scriptName == "" {
			fmt.Fprintf(env.Err, "no --service given, so the process gets resource values but no Nexus endpoint - pass --service=<name> to export one\n")
		} else {
			fmt.Fprintf(env.Err, "script %q names no service, so the process gets resource values but no Nexus endpoint - add service = \"<name>\" to its block\n", scriptName)
		}
		return devRunTarget{}, nil
	}
	// An unknown config dir means no credentials, not a path relative to the
	// project - a credential file must never be read from the working tree.
	var entries []devcreds.Entry
	if env.CredsDir != "" {
		loaded, err := devcreds.Load(env.CredsDir)
		if err != nil {
			return devRunTarget{}, fmt.Errorf("read Developer WIF credentials: %w", err)
		}
		entries = loaded
	}

	target, err := devRunResolveService(ctx, env, runAPI, entries, scriptName, script.Service)
	if err != nil {
		return devRunTarget{}, err
	}
	entry, err := devcreds.Usable(entries, target.Endpoint, target.Name, time.Now())
	if err != nil {
		return devRunTarget{}, err
	}
	if gotProf, wantProf := devcreds.EffectiveProfile(entry.Profile), devcreds.EffectiveProfile(env.Profile); gotProf != wantProf {
		return devRunTarget{}, fmt.Errorf("developer WIF credential for %q belongs to profile %q (active profile is %q) - run 'westyx dev setup --service=%s'",
			target.Name, gotProf, wantProf, target.Name)
	}
	target.ExpiresAt = entry.ExpiresAt
	if !entry.Reaches(target.Env) {
		target.Unreached = entry.Environments
		fmt.Fprintf(env.Err, "⚠ The Developer WIF session for %s does not reach environment %q (it reaches %s) - a Nexus SDK using it is refused; switch with 'westyx environment set <name>'\n",
			target.Name, target.Env, strings.Join(entry.Environments, ", "))
	}
	return target, nil
}

func devRunSubject(scriptName string) string {
	if scriptName == "" {
		return "ad-hoc run"
	}
	return fmt.Sprintf("script %q", scriptName)
}

func devRunResolveService(ctx context.Context, env *Env, runAPI DevRunAPI, entries []devcreds.Entry, scriptName, idOrName string) (devRunTarget, error) {
	subject := devRunSubject(scriptName)
	var err error
	if runAPI != nil {
		svc, apiErr := runAPI.GetService(ctx, idOrName, env.ProjectID, env.Environment)
		if apiErr == nil {
			if svc.Endpoint == "" {
				return devRunTarget{}, fmt.Errorf("%s: service %q has no endpoint", subject, svc.Name)
			}
			return devRunTarget{Name: svc.Name, Endpoint: svc.Endpoint, Kind: svc.Kind, Env: svc.Env}, nil
		}
		if clierror.ExitCode(apiErr) == 2 {
			return devRunTarget{}, fmt.Errorf("%s: service %q: %w", subject, idOrName, apiErr)
		}
		err = apiErr
	}

	var matches []devcreds.Entry
	for _, e := range entries {
		if e.ProjectID == env.ProjectID && (e.ServiceID == idOrName || strings.EqualFold(e.ServiceName, idOrName)) {
			matches = append(matches, e)
		}
	}
	switch len(matches) {
	case 1:
		fmt.Fprintf(env.Err, "could not resolve service %q through Nexus (%v) - using the endpoint from your Developer WIF credential\n", idOrName, err)
		return devRunTarget{Name: matches[0].ServiceName, Endpoint: matches[0].Endpoint, Kind: matches[0].ServiceKind, Env: matches[0].ServiceEnv, FromCredential: true}, nil
	case 0:
		return devRunTarget{}, fmt.Errorf("%s: service %q could not be resolved through Nexus (%v), and no Developer WIF credential names it - run 'westyx dev setup --service=%s'", subject, idOrName, err, idOrName)
	default:
		return devRunTarget{}, fmt.Errorf("%s: several Developer WIF credentials are named %q - pass the service's UUID", subject, idOrName)
	}
}

// withoutKeys drops every entry of base whose key is set in extra. A child
// process that inherits both sees the first occurrence on Linux - glibc's
// getenv and Go's os.Getenv both stop there - so without this a variable in
// the developer's shell silently shadows the value dev run meant to inject.
func withoutKeys(base, extra []string) []string {
	set := make(map[string]struct{}, len(extra))
	for _, kv := range extra {
		if k, _, ok := strings.Cut(kv, "="); ok {
			set[k] = struct{}{}
		}
	}
	out := make([]string, 0, len(base))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, drop := set[k]; !drop {
			out = append(out, kv)
		}
	}
	return out
}

// devRunLoadConfig parses .westyx/config, mapping a missing file to an
// actionable "run setup first" error unless allowMissing is true (ad-hoc run with --service).
func devRunLoadConfig(configPath string, allowMissing bool) (projectconfig.Config, error) {
	cfg, err := projectconfig.Parse(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			if allowMissing {
				return projectconfig.Config{}, nil
			}
			return projectconfig.Config{}, fmt.Errorf("✗ No .westyx/config found. Run 'westyx dev setup' first")
		}
		return projectconfig.Config{}, err
	}
	return cfg, nil
}

// devRunResolveScriptName returns the explicit script argument, or falls back to
// the run block's default_script when no argument is given.
func devRunResolveScriptName(cfg projectconfig.Config, scriptArg string) (string, error) {
	if scriptArg != "" {
		return scriptArg, nil
	}
	if !cfg.HasRunBlock {
		return "", clierror.ErrUsage("✗ No run block in .westyx/config. Add a run { default_script = \"...\" } block.")
	}
	if cfg.DefaultScript == "" {
		return "", clierror.ErrUsage("✗ No default_script set. Run 'westyx dev run <script-name>' or add default_script to run {}.")
	}
	return cfg.DefaultScript, nil
}

// devRunLoadProfile resolves the script's .wx profile path and parses it,
// returning the parsed file, its path, and whether a live lookup without a local
// .wx cache failed due to an unreachable Nexus API.
func devRunLoadProfile(ctx context.Context, env *Env, runAPI DevRunAPI, scriptName string, script projectconfig.Script) (wxfile.File, string, bool, error) {
	wxName := ".wx"
	if script.Profile != "" {
		wxName = script.Profile + ".wx"
	}
	wxPath := filepath.Join(env.CWD, westyxDir, wxName)
	if _, err := os.Stat(wxPath); os.IsNotExist(err) {
		if script.Profile == "" && scriptName == "" && script.Service != "" && runAPI != nil {
			svc, svcErr := runAPI.GetService(ctx, script.Service, env.ProjectID, env.Environment)
			if svcErr == nil {
				return wxfile.File{
					Services: []wxfile.Service{{ID: svc.ID, Name: svc.Name, Type: svc.Kind}},
				}, "", false, nil
			}
			if clierror.ExitCode(svcErr) == 2 {
				return wxfile.File{}, "", false, fmt.Errorf("%s: service %q: %w", devRunSubject(scriptName), script.Service, svcErr)
			}
			if clierror.ExitCode(svcErr) == 3 {
				return wxfile.File{}, "", false, clierror.ErrAuth("✗ Developer credentials expired or missing. Run 'westyx dev setup' to refresh.")
			}
			fmt.Fprintf(env.Err, "⚠ Nexus unreachable (%v) and no local .wx cache found - running without injected Nexus values\n", svcErr)
			return wxfile.File{}, "", true, nil
		}
		return wxfile.File{}, "", false, fmt.Errorf("✗ Profile %q not found. Run 'westyx dev pull' first", wxName)
	}
	f, err := os.Open(wxPath)
	if err != nil {
		return wxfile.File{}, "", false, err
	}
	defer f.Close() //nolint:errcheck
	wxFile, err := wxfile.Parse(f)
	if err != nil {
		return wxfile.File{}, "", false, err
	}
	return wxFile, wxPath, false, nil
}

func sortedScriptNames(scripts map[string]projectconfig.Script) []string {
	names := make([]string, 0, len(scripts))
	for name := range scripts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
