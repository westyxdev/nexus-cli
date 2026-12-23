package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
	"github.com/westyxdev/nexus-cli/internal/envbuild"
	"github.com/westyxdev/nexus-cli/internal/nexusread"
	"github.com/westyxdev/nexus-cli/internal/projectconfig"
	"github.com/westyxdev/nexus-cli/internal/projectdetect"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

// DevSetupAPI is the subset of api.Client that dev setup needs.
// *api.Client satisfies it directly - no adapter required.
type DevSetupAPI interface {
	DevPullAPI
	TokenExchange(ctx context.Context, serviceEndpoint, serviceID string, ttl *int, oidcToken string) (api.TokenExchangeResult, error)
}

var devSetupCmd = &cobra.Command{
	Use:   "setup",
	Short: "Set up local development: workspace and Developer WIF credentials",
	RunE: func(cmd *cobra.Command, args []string) error {
		serviceName, _ := cmd.Flags().GetString("service")
		envFile, _ := cmd.Flags().GetBool("env-file")
		ttlStr, _ := cmd.Flags().GetString("ttl")

		env, err := newEnv(cmd)
		if err != nil {
			return err
		}

		ttlSeconds, err := parseTTLSeconds(ttlStr)
		if err != nil {
			return err
		}

		if env.CredsDir == "" {
			return fmt.Errorf("cannot locate the user config directory for dev-credentials.json")
		}
		// Read at each exchange, not here: the transport refreshes the login on
		// the first API call, and a token read before it may already be expired.
		oidcToken := func() string {
			return resolveDevSetupOIDCToken(env.Store)
		}

		return RunDevSetup(cmd.Context(), env, env.Client, DevSetupOptions{
			CredsDir: env.CredsDir, OIDCToken: oidcToken, Service: serviceName, TTLSeconds: ttlSeconds, EnvFile: envFile,
		})
	},
}

func init() {
	devSetupCmd.Flags().String("service", "", "Only this service (default: every service a script in .westyx/config names)")
	devSetupCmd.Flags().String("ttl", "", "Requested session lifetime (default: server default of 8h)")
	devSetupCmd.Flags().Bool("env-file", false, "Also write the values to "+envFileName+", for tools that only read a file (added to .gitignore)")
	devCmd.AddCommand(devSetupCmd)
}

// parseTTLSeconds converts a --ttl duration string to seconds. Empty yields 0
// ("use server default"); an unparseable value is a usage error.
func parseTTLSeconds(ttlStr string) (int, error) {
	if ttlStr == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(ttlStr)
	if err != nil {
		return 0, clierror.ErrUsage(fmt.Sprintf("invalid --ttl %q: %v", ttlStr, err))
	}
	return int(d.Seconds()), nil
}

// DevSetupOptions are dev setup's inputs beyond the environment and the API.
type DevSetupOptions struct {
	CredsDir string
	// OIDCToken is read at each exchange: the first API call refreshes an
	// expired login, so a token read up front may already be stale.
	OIDCToken  func() string
	Service    string // one service only; "" means every service a script names
	TTLSeconds int    // 0 means the server default
	EnvFile    bool
}

// RunDevSetup is the testable entry point for westyx dev setup. It does only
// what is missing: it creates .westyx/config in a project directory that has
// none, then issues a Developer WIF session for opts.Service, or - when that is
// empty - for every service a script names. One login covers them all: the
// session is per service only because each service has its own endpoint.
func RunDevSetup(ctx context.Context, env *Env, setupAPI DevSetupAPI, opts DevSetupOptions) error {
	if opts.TTLSeconds < 0 {
		return clierror.ErrUsage("invalid --ttl: must be a positive duration")
	}
	if opts.OIDCToken() == "" {
		return clierror.ErrAuth("not logged in - run 'westyx login', then 'westyx dev setup' again")
	}
	cfg, inProject, err := devSetupProject(ctx, env, setupAPI, opts)
	if err != nil {
		return err
	}
	cfg, actions, err := devSetupDefaultScript(ctx, env, setupAPI, opts, cfg)
	if err != nil {
		return err
	}
	defer func() { reportSetupActions(env, actions) }()
	targets, inferredService, err := devSetupTargets(ctx, env, setupAPI, cfg, opts.Service)
	if err != nil {
		return err
	}
	if inProject && inferredService != "" && cfg.Service == "" && len(cfg.Scripts) == 0 && cfg.Tenant != "" && cfg.Project != "" {
		cfg.Service = inferredService
		if err := projectconfig.Ensure(workspaceConfigPath(env.CWD), cfg); err != nil {
			return err
		}
	}
	issued, credErr := devSetupCredentials(ctx, env, setupAPI, opts, targets)
	frontend, err := devSetupFrontend(env, issued)
	actions = append(actions, frontend...)
	if credErr != nil && err != nil {
		fmt.Fprintf(env.Err, "✗ %v\n", err)
	}
	if credErr != nil {
		return credErr
	}
	return err
}

// devSetupProject covers the project half - workspace, values, .env.westyx -
// and returns the workspace configuration and whether a workspace is present.
func devSetupProject(ctx context.Context, env *Env, setupAPI DevSetupAPI, opts DevSetupOptions) (projectconfig.Config, bool, error) {
	cfg, inProject, err := devSetupWorkspace(env, opts.Service)
	if err != nil {
		return cfg, false, err
	}
	if !inProject {
		if opts.EnvFile {
			return cfg, false, clierror.ErrUsage("--env-file cannot be used in the home or root directory without an existing .westyx/config")
		}
		return cfg, false, nil
	}
	single := singleService(cfg, opts.Service)
	if err := devSetupValues(ctx, env, setupAPI, opts.Service, single, setupPullTargets(cfg, opts.Service)); err != nil {
		return cfg, true, err
	}
	if opts.EnvFile {
		return cfg, true, devSetupEnvFile(ctx, env, setupAPI, single)
	}
	return cfg, true, nil
}

// defaultScriptName is the script dev setup writes for a project that has none.
const defaultScriptName = "dev"

// devSetupDefaultScript writes a "dev" script from the detected project when the workspace has no
// script at all, and returns the re-read configuration with what it could not decide itself.
func devSetupDefaultScript(ctx context.Context, env *Env, setupAPI DevSetupAPI, opts DevSetupOptions, cfg projectconfig.Config) (projectconfig.Config, []setupAction, error) {
	path := workspaceConfigPath(env.CWD)
	if env.CWD == "" || len(cfg.Scripts) > 0 {
		return cfg, nil, nil
	}
	if _, err := os.Stat(path); err != nil {
		return cfg, nil, nil
	}
	project, err := projectdetect.Detect(env.CWD)
	if err != nil || project.Stack == "" {
		return cfg, nil, err
	}
	service, others, err := defaultScriptService(ctx, env, setupAPI, opts.Service)
	if err != nil {
		return cfg, nil, err
	}
	if project.Command == "" {
		return cfg, []setupAction{scriptByHandAction(project, service)}, nil
	}
	sc := projectconfig.Script{Command: project.Command, Service: service}
	if _, err := projectconfig.AddScript(path, defaultScriptName, sc, true); err != nil {
		return cfg, nil, err
	}
	if service != "" {
		fmt.Fprintf(env.Out, "✓ Added script %q: %s (service %s)\n", defaultScriptName, sc.Command, service)
	} else {
		fmt.Fprintf(env.Out, "✓ Added script %q: %s\n", defaultScriptName, sc.Command)
	}
	var actions []setupAction
	if len(others) > 1 {
		actions = append(actions, setupAction{
			Title: fmt.Sprintf("Name the service script %q runs", defaultScriptName),
			File:  filepath.Join(westyxDir, "config"),
			Lines: []string{`  service = "<name>"`},
			Why:   fmt.Sprintf("The project has several services (%s); add the line to script %q, or pass --service.", strings.Join(others, ", "), defaultScriptName),
		})
	}
	cfg, err = projectconfig.Parse(path)
	return cfg, actions, err
}

// defaultScriptService is the flag, else the project's only concrete service. Without one it
// returns the names to choose from.
func defaultScriptService(ctx context.Context, env *Env, setupAPI DevSetupAPI, flag string) (string, []string, error) {
	if flag != "" {
		return flag, nil, nil
	}
	services, err := setupAPI.ListServices(ctx, env.ProjectID, env.Environment)
	if err != nil {
		return "", nil, err
	}
	var names []string
	for _, s := range services {
		if !s.IsUmbrella {
			names = append(names, s.Name)
		}
	}
	if len(names) == 1 {
		return names[0], nil, nil
	}
	sort.Strings(names)
	return "", names, nil
}

func scriptByHandAction(project projectdetect.Project, service string) setupAction {
	if service == "" {
		service = "<name>"
	}
	return setupAction{
		Title: fmt.Sprintf("Add a %q script that starts your app", defaultScriptName),
		File:  filepath.Join(westyxDir, "config"),
		Lines: []string{
			fmt.Sprintf("script %q {", defaultScriptName),
			`  command = "<the command that starts your app>"`,
			fmt.Sprintf("  service = %q", service),
			"}",
		},
		Why: "The run command could not be decided: " + project.Ambiguity + ".",
	}
}

// singleService is the one service in play - the flag, the only service the
// scripts name, or (when no script names a service) the workspace default - or "".
func singleService(cfg projectconfig.Config, flag string) string {
	if flag != "" {
		return flag
	}
	named := scriptServices(cfg)
	if len(named) == 1 {
		return named[0]
	}
	if len(named) == 0 {
		return cfg.Service
	}
	return ""
}

func devSetupTargets(ctx context.Context, env *Env, setupAPI DevSetupAPI, cfg projectconfig.Config, flag string) ([]string, string, error) {
	if flag != "" {
		return []string{flag}, "", nil
	}
	if targets := scriptServices(cfg); len(targets) > 0 {
		return targets, "", nil
	}
	if cfg.Service != "" {
		return []string{cfg.Service}, "", nil
	}
	svc, others, err := defaultScriptService(ctx, env, setupAPI, "")
	if err != nil {
		return nil, "", err
	}
	if svc != "" {
		return []string{svc}, svc, nil
	}
	msg := `no script in .westyx/config names a service - add service = "<name>" to a script block, or pass --service`
	if len(others) > 0 {
		msg += fmt.Sprintf(" (available: %s)", strings.Join(others, ", "))
	}
	return nil, "", clierror.ErrUsage(msg)
}

// devSetupCredentials issues a session per target and saves them in one write.
// One service failing must not discard the sessions already issued.
func devSetupCredentials(ctx context.Context, env *Env, setupAPI DevSetupAPI, opts DevSetupOptions, targets []string) ([]devcreds.Entry, error) {
	entries, err := devcreds.Load(opts.CredsDir)
	if err != nil {
		return nil, err
	}
	var issued []devcreds.Entry
	var failed []string
	var lastErr error
	for _, target := range targets {
		entry, err := issueDevCredential(ctx, env, setupAPI, opts.OIDCToken, target, opts.TTLSeconds)
		if err != nil {
			if len(targets) > 1 {
				fmt.Fprintf(env.Err, "✗ %s: %v\n", target, err)
			}
			failed, lastErr = append(failed, target), err
			continue
		}
		for _, existing := range entries {
			if existing.ServiceID == entry.ServiceID && existing.Endpoint == entry.Endpoint &&
				devcreds.EffectiveProfile(existing.Profile) != devcreds.EffectiveProfile(entry.Profile) {
				fmt.Fprintf(env.Err, "⚠ Replaced Developer WIF credential for %s (previously owned by profile %q).\n",
					entry.ServiceName, devcreds.EffectiveProfile(existing.Profile))
				break
			}
		}
		entries = devcreds.Upsert(entries, entry)
		issued = append(issued, entry)
		devSetupReport(env, entry)
	}
	if len(failed) < len(targets) {
		if err := devcreds.Save(opts.CredsDir, entries); err != nil {
			return nil, err
		}
		fmt.Fprintf(env.Out, "  Credentials written:  %s\n", devcreds.Path(opts.CredsDir))
		fmt.Fprintf(env.Out, "\nStart your app with 'westyx dev run': it passes the script's service endpoint as\n%s, which the Nexus SDK reads - and finds these credentials by it.\n", serviceEndpointEnv)
	}
	switch {
	case len(failed) == 0:
		return issued, nil
	case len(targets) == 1:
		return issued, lastErr
	default:
		return issued, fmt.Errorf("developer WIF setup failed for: %s", strings.Join(failed, ", "))
	}
}

// issueDevCredential resolves one service and exchanges the login for its
// session, returning the entry to store.
func issueDevCredential(ctx context.Context, env *Env, setupAPI DevSetupAPI, oidcToken func() string, serviceArg string, ttlSeconds int) (devcreds.Entry, error) {
	noticeIfDefaultEnvironmentForArg(env, serviceArg)

	svc, err := setupAPI.GetService(ctx, serviceArg, env.ProjectID, env.Environment)
	if err != nil {
		return devcreds.Entry{}, err
	}
	if svc.IsUmbrella {
		return devcreds.Entry{}, umbrellaSetupError(svc.Name)
	}
	if svc.Endpoint == "" {
		return devcreds.Entry{}, fmt.Errorf(
			"service %q has no endpoint - Developer WIF exchanges against the service's own host, so there is nothing to authenticate to",
			svc.Name)
	}

	var ttlPtr *int
	if ttlSeconds > 0 {
		ttlPtr = &ttlSeconds
	}
	result, err := setupAPI.TokenExchange(ctx, svc.Endpoint, svc.ID, ttlPtr, oidcToken())
	if err != nil {
		return devcreds.Entry{}, err
	}
	return devcreds.Entry{
		ServiceID:    svc.ID,
		ServiceName:  svc.Name,
		TenantID:     env.TenantID,
		ProjectID:    env.ProjectID,
		Endpoint:     svc.Endpoint,
		Token:        result.Token,
		ExpiresAt:    result.ExpiresAt,
		Environments: result.AllowedEnvironments,
		ServiceKind:  svc.Kind,
		ServiceEnv:   svc.Env,
		Profile:      env.Profile,
	}, nil
}

func devSetupReport(env *Env, e devcreds.Entry) {
	if e.Reaches(e.ServiceEnv) {
		fmt.Fprintf(env.Out, "✓ Developer WIF configured for: %s\n\n", e.ServiceName)
	} else {
		fmt.Fprintf(env.Out, "⚠ The Developer WIF session for %s does not reach its environment %q: it reaches %s.\n  A Nexus SDK using it against this service is refused - switch with 'westyx environment set <name>'.\n\n",
			e.ServiceName, e.ServiceEnv, joinStrings(e.Environments, ", "))
	}
	fmt.Fprintf(env.Out, "  Session expires:      %s (%s)\n", e.ExpiresAt.Format("2006-01-02 15:04"), formatExpiry(e.ExpiresAt, time.Now()))
	if len(e.Environments) > 0 {
		fmt.Fprintf(env.Out, "  Environments:         %s\n", joinStrings(e.Environments, ", "))
	}
	fmt.Fprintf(env.Out, "  Endpoint:             %s\n\n", e.Endpoint)
}

// scriptServices returns the distinct services the scripts name, in order.
func scriptServices(cfg projectconfig.Config) []string {
	seen := map[string]bool{}
	var out []string
	for _, sc := range cfg.Scripts {
		if sc.Service != "" && !seen[sc.Service] {
			seen[sc.Service] = true
			out = append(out, sc.Service)
		}
	}
	sort.Strings(out)
	return out
}

// devSetupWorkspace returns the parsed .westyx/config, creating it from the
// active context when absent, or filling missing workspace fields while keeping
// committed values and existing run/script blocks untouched. It refuses to create
// a new .westyx/ in the home directory, filesystem root, or inside a parent repo.
func devSetupWorkspace(env *Env, serviceFlag string) (projectconfig.Config, bool, error) {
	if env.CWD == "" {
		return projectconfig.Config{}, false, nil
	}
	path := workspaceConfigPath(env.CWD)
	cfg, err := projectconfig.Parse(path)
	switch {
	case err == nil:
		updated, err := refreshExistingWorkspace(env, path, cfg, serviceFlag)
		return updated, err == nil, err
	case !errors.Is(err, fs.ErrNotExist):
		return projectconfig.Config{}, false, err
	case !canCreateWorkspace(env.CWD):
		return projectconfig.Config{}, false, nil
	}
	cfg, err = createWorkspace(env, path, serviceFlag)
	return cfg, err == nil, err
}

func refreshExistingWorkspace(env *Env, path string, cfg projectconfig.Config, serviceFlag string) (projectconfig.Config, error) {
	updated := cfg
	if updated.Tenant == "" && updated.Project == "" && env.TenantID != "" && env.ProjectID != "" {
		updated.Tenant = env.TenantID
		updated.Project = env.ProjectID
	}
	if updated.Environment == "" && env.Environment != "" && env.EnvironmentSource != envSourceGlobal {
		updated.Environment = env.Environment
	}
	if len(cfg.Scripts) == 0 && serviceFlag != "" {
		updated.Service = serviceFlag
	}
	changed := updated.Tenant != cfg.Tenant || updated.Project != cfg.Project ||
		updated.Environment != cfg.Environment || updated.Service != cfg.Service
	if !changed || updated.Tenant == "" || updated.Project == "" {
		return cfg, nil
	}
	updated.TenantName, updated.ProjectName = storedContextNames(env)
	if err := projectconfig.Ensure(path, updated); err != nil {
		return projectconfig.Config{}, err
	}
	return updated, nil
}

// createWorkspace writes .westyx/config from the active context: ids, with
// the names above them when the stored context knows these ids.
func createWorkspace(env *Env, path, serviceFlag string) (projectconfig.Config, error) {
	if env.TenantID == "" || env.ProjectID == "" {
		return projectconfig.Config{}, clierror.ErrUsage("no active tenant or project to write into .westyx/config - pass --tenant and --project, or run 'westyx project set <name>'")
	}
	cfg := projectconfig.Config{
		Tenant:      env.TenantID,
		Project:     env.ProjectID,
		Environment: env.Environment,
		Service:     serviceFlag,
	}
	cfg.TenantName, cfg.ProjectName = storedContextNames(env)
	if err := projectconfig.Ensure(path, cfg); err != nil {
		return projectconfig.Config{}, err
	}
	fmt.Fprintf(env.Out, "✓ Created %s\n", path)
	return cfg, nil
}

// storedContextNames returns the names the global config holds for the active
// ids, or "" for an id it does not describe.
func storedContextNames(env *Env) (tenantName, projectName string) {
	if env.Store == nil {
		return "", ""
	}
	stored, err := env.Store.Load()
	if err != nil {
		return "", ""
	}
	if stored.Context.Tenant.ID == env.TenantID {
		tenantName = stored.Context.Tenant.Name
	}
	if stored.Context.Project.ID == env.ProjectID {
		projectName = stored.Context.Project.Name
	}
	return tenantName, projectName
}

func umbrellaSetupError(name string) error {
	return clierror.ErrUsage(fmt.Sprintf(
		"Cannot configure Developer WIF for umbrella service %q. Umbrella services have no runtime endpoint. Pick a concrete service.",
		name))
}

func setupPullTargets(cfg projectconfig.Config, serviceFlag string) []string {
	if serviceFlag != "" {
		return []string{serviceFlag}
	}
	if named := scriptServices(cfg); len(named) > 0 {
		return named
	}
	if cfg.Service != "" {
		return []string{cfg.Service}
	}
	return nil
}

// devSetupValues gives a project without a .wx one: pulled when Nexus already
// holds the project's values, otherwise analyzed from .env. An analyzed file is
// not pushed here - its classification decides what becomes a secret, so a
// person reviews it first.
// serviceFlag, when set, scopes the initial pull to that explicit service;
// targets are the services ensured present in an existing workspace .wx;
// single is the one service an analyzed .env file belongs to.
func devSetupValues(ctx context.Context, env *Env, setupAPI DevSetupAPI, serviceFlag, single string, targets []string) error {
	wxPath := defaultWxPath(env.CWD)
	if _, err := os.Stat(wxPath); err == nil {
		if len(targets) > 0 {
			return ensureServicesInExistingWx(ctx, env, setupAPI, wxPath, targets)
		}
		fmt.Fprintf(env.Out, "✓ Values: %s is present\n", wxPath)
		return nil
	}
	services, err := setupAPI.ListServices(ctx, env.ProjectID, env.Environment)
	if err != nil {
		return err
	}
	if len(services) > 0 {
		if serviceFlag != "" {
			svc, err := setupAPI.GetService(ctx, serviceFlag, env.ProjectID, env.Environment)
			if err != nil {
				return err
			}
			if svc.IsUmbrella {
				return umbrellaSetupError(svc.Name)
			}
		}
		return RunDevPull(ctx, env, setupAPI, wxPath, true, serviceFlag)
	}
	envPath := filepath.Join(env.CWD, ".env")
	if _, err := os.Stat(envPath); err == nil {
		opts := AnalyzeOptions{InputPath: envPath, OutputPath: wxPath, Tenant: env.TenantID, Project: env.ProjectID}
		if single != "" {
			svc, err := setupAPI.GetService(ctx, single, env.ProjectID, env.Environment)
			if err != nil {
				return err
			}
			opts.Target = &svc
		}
		if err := RunAnalyze(ctx, env.Out, opts); err != nil {
			return err
		}
		if err := offerConnectionSettingRemoval(env, envPath); err != nil {
			return err
		}
		fmt.Fprintf(env.Out, "Review %s, then upload it with 'westyx dev push'.\n", wxPath)
		return nil
	}
	fmt.Fprintln(env.Out, "Values: nothing to import - no .env here and no services in Nexus yet")
	return nil
}

// ensureServicesInExistingWx merges any missing target services into an existing workspace .wx.
func ensureServicesInExistingWx(ctx context.Context, env *Env, setupAPI DevSetupAPI, wxPath string, targets []string) error {
	fh, err := os.Open(wxPath)
	if err != nil {
		return err
	}
	existing, parseErr := wxfile.Parse(fh)
	fh.Close() //nolint:errcheck
	if parseErr != nil {
		fmt.Fprintf(env.Out, "✓ Values: %s is present\n", wxPath)
		return nil
	}
	// Only auto-merge into .wx files bound to this exact workspace; hand-written or foreign files are left untouched.
	wsMatch := existing.Workspace.Tenant != "" && existing.Workspace.Project != "" &&
		existing.Workspace.Tenant == env.TenantID && existing.Workspace.Project == env.ProjectID
	if !wsMatch {
		fmt.Fprintf(env.Out, "✓ Values: %s is present\n", wxPath)
		return nil
	}
	pulled := false
	for _, target := range targets {
		svc, err := setupAPI.GetService(ctx, target, env.ProjectID, env.Environment)
		if err != nil {
			return err
		}
		if svc.IsUmbrella {
			return umbrellaSetupError(svc.Name)
		}
		if wxHasService(existing, svc) {
			continue
		}
		if err := RunDevPull(ctx, env, setupAPI, wxPath, true, target); err != nil {
			return err
		}
		pulled = true
	}
	if !pulled {
		fmt.Fprintf(env.Out, "✓ Values: %s is present\n", wxPath)
	}
	return nil
}

func wxHasService(f wxfile.File, svc api.Service) bool {
	for _, s := range f.Services {
		if s.ID != "" && svc.ID != "" {
			if s.ID == svc.ID {
				return true
			}
			continue
		}
		if svc.Name != "" && s.Name == svc.Name {
			return true
		}
	}
	return false
}

// canCreateWorkspace reports whether dev setup may create a new .westyx/config
// in dir. Any normal directory (including an empty project folder or a monorepo
// service folder with its own .env) is allowed; the user's home directory, the
// filesystem root, and plain subdirectories inside a parent git/westyx repo are
// refused so they are never littered.
func canCreateWorkspace(dir string) bool {
	clean := filepath.Clean(dir)
	if filepath.Dir(clean) == clean {
		return false
	}
	var cleanHome string
	if home, err := os.UserHomeDir(); err == nil {
		cleanHome = filepath.Clean(home)
		if clean == cleanHome {
			return false
		}
	}
	// If dir itself has a project marker (.git, .env, .westyx), always allow it.
	for _, marker := range []string{".git", ".env", westyxDir} {
		if _, err := os.Stat(filepath.Join(clean, marker)); err == nil {
			return true
		}
	}
	// Refuse creating a nested .westyx/ inside a parent repository's subdirectory.
	// Stop at $HOME so a dotfiles git repo in ~ does not block projects beneath it.
	for parent := filepath.Dir(clean); ; parent = filepath.Dir(parent) {
		if cleanHome != "" && parent == cleanHome {
			break
		}
		for _, marker := range []string{".git", westyxDir} {
			if _, err := os.Stat(filepath.Join(parent, marker)); err == nil {
				return false
			}
		}
		if filepath.Dir(parent) == parent {
			break
		}
	}
	return true
}

func joinStrings(ss []string, sep string) string {
	if len(ss) == 0 {
		return ""
	}
	result := ss[0]
	for _, s := range ss[1:] {
		result += sep + s
	}
	return result
}

// offerConnectionSettingRemoval asks whether to drop the WESTYX_* lines analyze
// skipped from .env: with Developer WIF and dev run they are no longer needed,
// and one of them is usually a live key in plaintext. It never edits .env
// without a yes; with no terminal it only names the lines.
func offerConnectionSettingRemoval(env *Env, envPath string) error {
	content, err := os.ReadFile(envPath)
	if err != nil {
		return err
	}
	lines := strings.Split(string(content), "\n")
	var keys []string
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if key := dotenvKey(line); strings.HasPrefix(strings.ToUpper(key), "WESTYX_") {
			keys = append(keys, key)
			continue
		}
		kept = append(kept, line)
	}
	if len(keys) == 0 {
		return nil
	}
	question := fmt.Sprintf("Remove %s from %s?", strings.Join(keys, ", "), envPath)
	if env.In == nil || env.Quiet {
		fmt.Fprintf(env.Out, "%s - they are no longer needed; remove them by hand, or re-run 'westyx dev setup' in a terminal.\n", strings.TrimSuffix(question, "?"))
		return nil
	}
	if !confirm(question, env.In, env.Out) {
		return nil
	}
	info, err := os.Stat(envPath)
	if err != nil {
		return err
	}
	tmp := envPath + ".westyx-tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(kept, "\n")), info.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Rename(tmp, envPath); err != nil {
		os.Remove(tmp) //nolint:errcheck
		return err
	}
	fmt.Fprintf(env.Out, "✓ Removed %s from %s\n", strings.Join(keys, ", "), envPath)
	return nil
}

// dotenvKey returns the key of a KEY=value line, allowing an "export " prefix;
// "" for comments, blanks and anything else.
func dotenvKey(line string) string {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") {
		return ""
	}
	t = strings.TrimPrefix(t, "export ")
	k, _, ok := strings.Cut(t, "=")
	if !ok {
		return ""
	}
	return strings.TrimSpace(k)
}

// envFileName is where --env-file writes: a file of its own, so a hand-written
// .env is never overwritten.
const envFileName = ".env.westyx"

// devSetupEnvFile writes the values dev run would inject - resolved the same
// way, live with the cached .wx as fallback - to .env.westyx, for tools that
// only read a file. It holds secrets, so it is created 0600 and added to
// .gitignore at once, as a .wx is.
func devSetupEnvFile(ctx context.Context, env *Env, setupAPI DevSetupAPI, single string) error {
	f, err := os.Open(defaultWxPath(env.CWD))
	if err != nil {
		return fmt.Errorf("--env-file needs .westyx/.wx: %w", err)
	}
	wx, err := wxfile.Parse(f)
	f.Close() //nolint:errcheck
	if err != nil {
		return err
	}
	resources, _, err := nexusread.Resolve(ctx, wx, setupAPI, 2*time.Second)
	if err != nil {
		return err
	}
	pairs, err := envbuild.Build(resources)
	if err != nil {
		return err
	}
	if single != "" {
		if svc, err := setupAPI.GetService(ctx, single, env.ProjectID, env.Environment); err == nil && svc.Endpoint != "" {
			pairs = append(pairs, serviceEndpointEnv+"="+svc.Endpoint)
		}
	}

	var b strings.Builder
	b.WriteString("# Written by 'westyx dev setup --env-file' - do not commit; re-run to refresh.\n")
	for _, kv := range pairs {
		k, v, _ := strings.Cut(kv, "=")
		b.WriteString(k + "=" + dotenvQuote(v) + "\n")
	}
	path := filepath.Join(env.CWD, envFileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp) //nolint:errcheck
		return err
	}
	if err := ensureIgnored(env.CWD, envFileName); err != nil {
		return err
	}
	fmt.Fprintf(env.Out, "✓ Wrote %s (%d values) - ignored by git\n", path, len(pairs))
	return nil
}

// dotenvQuote double-quotes a value with the escapes docker compose and the
// common dotenv readers understand, so any value survives - spaces, #, quotes,
// line breaks.
func dotenvQuote(v string) string {
	r := strings.NewReplacer(`\\`, `\\\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
	return `"` + r.Replace(v) + `"`
}

// ensureIgnored appends pattern to the nearest .gitignore unless a line
// already says it exactly.
func ensureIgnored(dir, pattern string) error {
	gi := findGitignore(dir)
	if gi == "" {
		gi = filepath.Join(dir, ".gitignore")
	}
	existing, err := os.ReadFile(gi)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, line := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(line) == pattern {
			return nil
		}
	}
	prefix := ""
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		prefix = "\n"
	}
	fh, err := os.OpenFile(gi, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if _, err := fh.WriteString(prefix + pattern + "\n"); err != nil {
		fh.Close() //nolint:errcheck
		return err
	}
	return fh.Close()
}

// resolveDevSetupOIDCToken returns the active bearer token for Developer WIF
// exchange, honoring WESTYX_TOKEN bypass before the persisted profile token.
func resolveDevSetupOIDCToken(store *config.Store) string {
	if tok := strings.TrimSpace(os.Getenv("WESTYX_TOKEN")); tok != "" {
		return tok
	}
	if store == nil {
		return ""
	}
	if cfg, err := store.Load(); err == nil {
		return cfg.Auth.AccessToken
	}
	return ""
}
