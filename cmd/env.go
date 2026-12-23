package cmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/auth"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
	"github.com/westyxdev/nexus-cli/internal/httpclient"
	"github.com/westyxdev/nexus-cli/internal/httpdebug"
)

// Env holds everything a command needs at runtime: authenticated client,
// config store, resolved tenant/project, output preferences, and working
// directory. Constructed once per invocation by newEnv; injected directly
// in tests without touching cobra or the filesystem.
type Env struct {
	Client    *api.Client
	Store     *config.Store
	TenantID  string
	ProjectID string
	Format    string
	Quiet     bool
	Verbose   bool   // set by commands that take --verbose
	Service   string // set by commands that take --service
	CWD       string
	In        io.Reader // nil in non-interactive mode (pipes, scripts)
	Out       io.Writer
	Err       io.Writer

	// Environment is the fully resolved default environment for this
	// invocation (see resolveEnvironment): a command's own --env flag if it
	// has one, else WESTYX_ENV, else .westyx/config, else the global config's
	// persisted default, else "". EnvironmentSource names which tier matched,
	// so a command can decide whether a persisted default deserves a notice
	// (see noticeIfDefaultEnvironment) - it never fires for "flag"/"envvar",
	// both of which the user already sees in the command they typed.
	Environment       string
	EnvironmentSource environmentSource

	// CredsDir holds dev-credentials.json; "" when the config dir is unknown.
	CredsDir string
	// Profile is the resolved profile name for this invocation.
	Profile string

	// Tunnel & CA settings resolved for this invocation.
	HubURL      string
	ConnectorID string
	HubCACert   string
	CACertFile  string

	// BaseTransport owns the shared custom CA / wxnet tunnel transport for this invocation.
	BaseTransport *httpclient.BaseTransport
	// TicketMinter optionally overrides POST /v1/admin/tunnel/token (used in tests).
	TicketMinter httpclient.TicketMinter
}

// Close releases any underlying HTTP transport and wxnet tunnel resources.
func (e *Env) Close() error {
	if e == nil || e.BaseTransport == nil {
		return nil
	}
	return e.BaseTransport.Close()
}

var activeBaseTransport *httpclient.BaseTransport

func setActiveBaseTransport(bt *httpclient.BaseTransport) {
	if activeBaseTransport != nil && activeBaseTransport != bt {
		_ = activeBaseTransport.Close()
	}
	activeBaseTransport = bt
}

func closeActiveBaseTransport() {
	if activeBaseTransport != nil {
		_ = activeBaseTransport.Close()
		activeBaseTransport = nil
	}
}

func newBaseTransportForStore(ctx context.Context, cmd *cobra.Command, store *config.Store) (*httpclient.BaseTransport, string, string, string, string, string, error) {
	endpointOverride := resolveEndpointOverride(cmd, store)
	apiBase := endpoint.ResolveAPIBase(endpointOverride)
	hubURL := resolveHubURL(cmd, store)
	connectorID := resolveConnectorID(store)
	hubCACert := resolveHubCACert(store)
	caCertFile := resolveCACertFile(store)

	var certFile, keyFile string
	if store != nil {
		if c, k, _, err := store.TunnelCertPaths(); err == nil {
			certFile, keyFile = c, k
		}
	}

	bt, err := httpclient.NewBaseTransport(ctx, httpclient.Config{
		HubURL:         hubURL,
		ConnectorID:    connectorID,
		HubCACert:      hubCACert,
		CACertFile:     caCertFile,
		ClientCertFile: certFile,
		ClientKeyFile:  keyFile,
		AdminHost:      httpclient.HostFromURL(apiBase),
		Logger:         httpclient.NewWarnLogger(os.Stderr),
	})
	if err != nil {
		return nil, "", "", "", "", "", err
	}
	return bt, endpointOverride, hubURL, connectorID, hubCACert, caCertFile, nil
}

// resolveProfile resolves the explicit profile override in precedence order:
// --profile flag > WESTYX_PROFILE env var > "" (meaning use active_profile).
func resolveProfile(cmd *cobra.Command) (string, error) {
	name, _, err := resolveProfileWithSource(cmd)
	return name, err
}

// resolveProfileWithSource resolves the explicit profile override and returns
// which tier provided it.
func resolveProfileWithSource(cmd *cobra.Command) (string, environmentSource, error) {
	var raw string
	var source environmentSource
	if cmd != nil {
		if flagVal, _ := cmd.Flags().GetString("profile"); strings.TrimSpace(flagVal) != "" {
			raw = strings.TrimSpace(flagVal)
			source = envSourceFlag
		}
	}
	if raw == "" {
		if envVal := strings.TrimSpace(os.Getenv("WESTYX_PROFILE")); envVal != "" {
			raw = envVal
			source = envSourceEnvVar
		}
	}
	if raw != "" {
		if err := config.ValidateProfileName(raw); err != nil {
			return "", envSourceNone, clierror.ErrUsage(err.Error())
		}
	}
	return raw, source, nil
}

// newEnv builds an Env from a cobra command, opening config exactly once.
func newEnv(cmd *cobra.Command) (*Env, error) {
	explicitProfile, err := resolveProfile(cmd)
	if err != nil {
		return nil, err
	}
	store, err := config.OpenProfile(explicitProfile)
	if err != nil {
		return nil, err
	}
	profileName, err := store.ProfileName()
	if err != nil {
		return nil, err
	}
	// Pin the Store to the resolved profile so concurrent `westyx profile use`
	// cannot redirect token refreshes or saves to another profile mid-command.
	store, err = config.OpenProfile(profileName)
	if err != nil {
		return nil, err
	}

	bt, endpointOverride, hubURL, connectorID, hubCACert, caCertFile, err := newBaseTransportForStore(cmd.Context(), cmd, store)
	if err != nil {
		return nil, err
	}
	ep, err := endpoint.ResolveWithClient(endpointOverride, &http.Client{Transport: bt.RoundTripper()})
	if err != nil {
		_ = bt.Close()
		return nil, err
	}
	bt.RegisterAuthHost(ep.KeycloakIssuer)

	debug, _ := cmd.Flags().GetBool("debug")
	transport := auth.NewTransportWithBase(store, ep, bt.RoundTripper())
	if httpdebug.Enabled(debug) {
		transport = &httpdebug.Transport{Inner: transport, Out: os.Stderr}
	}
	hc := &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
	}
	client := api.NewClient(ep.APIBase, hc)
	client.SetVersion(rootCmd.Version)

	cwd, _ := os.Getwd()
	tenantID, projectID := resolveContext(cmd, store, cwd)
	tenantID, projectID = resolveContextNames(cmd.Context(), client, os.Stderr, tenantID, projectID)
	client.SetTenantID(tenantID)
	bt.SetTicketMinter(func(ctx context.Context) (string, error) {
		tok, _, err := client.MintTunnelToken(ctx)
		return tok, err
	})
	setActiveBaseTransport(bt)
	environment, envSource := resolveEnvironment(cmd, store, cwd)
	format, _ := cmd.Flags().GetString("format")
	quiet, _ := cmd.Flags().GetBool("quiet")

	var stdin io.Reader
	if isStdinTerminal() {
		stdin = os.Stdin
	}

	credsDir := ""
	if base, err := os.UserConfigDir(); err == nil {
		credsDir = filepath.Join(base, "westyx")
	}

	return &Env{
		CredsDir:          credsDir,
		Profile:           profileName,
		Client:            client,
		Store:             store,
		TenantID:          tenantID,
		ProjectID:         projectID,
		Format:            format,
		Quiet:             quiet,
		CWD:               cwd,
		In:                stdin,
		Out:               os.Stdout,
		Err:               os.Stderr,
		Environment:       environment,
		EnvironmentSource: envSource,
		HubURL:            hubURL,
		ConnectorID:       connectorID,
		HubCACert:         hubCACert,
		CACertFile:        caCertFile,
		BaseTransport:     bt,
	}, nil
}

// contextLookup is what resolveContextNames needs from the API.
type contextLookup interface {
	GetTenants(ctx context.Context) ([]api.Tenant, error)
	GetProjects(ctx context.Context, tenantID string) ([]api.Project, error)
}

// resolveContextNames turns a tenant or project given by name - a hand-written
// .westyx/config, or a flag - into the id every API call expects. dev setup
// writes ids, so this runs only for files written by hand. When the name
// cannot be resolved (offline, not found) the value is kept and the command's
// own call reports the failure; the notice says why.
func resolveContextNames(ctx context.Context, lookup contextLookup, errOut io.Writer, tenantID, projectID string) (string, string) {
	tenantID, ok := resolveTenantName(ctx, lookup, errOut, tenantID)
	if !ok {
		return tenantID, projectID
	}
	if scoped, ok := lookup.(interface{ SetTenantID(string) }); ok {
		scoped.SetTenantID(tenantID)
	}
	return tenantID, resolveProjectName(ctx, lookup, errOut, tenantID, projectID)
}

// resolveTenantName returns the tenant's id; ok is false when a name could not
// be resolved, and the value is then returned unchanged.
func resolveTenantName(ctx context.Context, lookup contextLookup, errOut io.Writer, tenant string) (string, bool) {
	if tenant == "" || isUUID(tenant) {
		return tenant, true
	}
	tenants, err := lookup.GetTenants(ctx)
	if err == nil {
		var t api.Tenant
		if t, err = api.ResolveArg(tenant, tenants); err == nil {
			return t.ID, true
		}
	}
	fmt.Fprintf(errOut, "could not resolve tenant %q to an id: %v\n", tenant, err)
	return tenant, false
}

// resolveProjectName returns the project's id within tenantID, or the value
// unchanged when it cannot be resolved.
func resolveProjectName(ctx context.Context, lookup contextLookup, errOut io.Writer, tenantID, project string) string {
	if project == "" || isUUID(project) || !isUUID(tenantID) {
		return project
	}
	projects, err := lookup.GetProjects(ctx, tenantID)
	if err == nil {
		var p api.Project
		if p, err = api.ResolveArg(project, projects); err == nil {
			return p.ID
		}
	}
	fmt.Fprintf(errOut, "could not resolve project %q to an id: %v\n", project, err)
	return project
}

func isUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}

// resolveEndpointOverride resolves the API endpoint override in precedence order:
// --endpoint flag > WESTYX_ENDPOINT env var > persisted cfg.Endpoint > "" (default SaaS).
func resolveEndpointOverride(cmd *cobra.Command, store *config.Store) string {
	val, _ := resolveEndpointOverrideWithSource(cmd, store)
	return val
}

// resolveEndpointOverrideWithSource resolves the API endpoint override and
// reports which tier provided it.
func resolveEndpointOverrideWithSource(cmd *cobra.Command, store *config.Store) (string, environmentSource) {
	if cmd != nil {
		if flagVal, _ := cmd.Flags().GetString("endpoint"); strings.TrimSpace(flagVal) != "" {
			return strings.TrimSpace(flagVal), envSourceFlag
		}
	}
	if envVal := strings.TrimSpace(os.Getenv("WESTYX_ENDPOINT")); envVal != "" {
		return envVal, envSourceEnvVar
	}
	if store != nil {
		if cfg, err := store.Load(); err == nil && strings.TrimSpace(cfg.Endpoint) != "" {
			return strings.TrimSpace(cfg.Endpoint), envSourceGlobal
		}
	}
	return "", envSourceNone
}

// resolveHubURL resolves the wxnet hub URL override in precedence order:
// --hub-url flag > WESTYX_HUB_URL env var > persisted cfg.HubURL > "".
func resolveHubURL(cmd *cobra.Command, store *config.Store) string {
	return resolveStringWithPrecedence(cmd, "hub-url", "WESTYX_HUB_URL", store, func(c *config.Config) string {
		return c.HubURL
	})
}

// resolveConnectorID resolves the wxnet connector ID: WESTYX_CONNECTOR_ID > cfg.ConnectorID.
func resolveConnectorID(store *config.Store) string {
	return resolveStringWithPrecedence(nil, "", "WESTYX_CONNECTOR_ID", store, func(c *config.Config) string {
		return c.ConnectorID
	})
}

// resolveHubCACert resolves the wxnet hub CA bundle path: WESTYX_HUB_CA_CERT > cfg.HubCACert.
func resolveHubCACert(store *config.Store) string {
	return resolveStringWithPrecedence(nil, "", "WESTYX_HUB_CA_CERT", store, func(c *config.Config) string {
		return c.HubCACert
	})
}

// resolveCACertFile resolves the Nexus custom Root CA bundle path: WESTYX_CA_CERT > cfg.CACertFile.
func resolveCACertFile(store *config.Store) string {
	return resolveStringWithPrecedence(nil, "", "WESTYX_CA_CERT", store, func(c *config.Config) string {
		return c.CACertFile
	})
}

func resolveStringWithPrecedence(cmd *cobra.Command, flagName, envName string, store *config.Store, pick func(*config.Config) string) string {
	if cmd != nil && flagName != "" {
		if flagVal, _ := cmd.Flags().GetString(flagName); strings.TrimSpace(flagVal) != "" {
			return strings.TrimSpace(flagVal)
		}
	}
	if envName != "" {
		if envVal := strings.TrimSpace(os.Getenv(envName)); envVal != "" {
			return envVal
		}
	}
	if store != nil && pick != nil {
		if cfg, err := store.Load(); err == nil {
			if val := strings.TrimSpace(pick(cfg)); val != "" {
				return val
			}
		}
	}
	return ""
}
