package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/auth"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
)

// AuthFn is the signature for an OAuth flow implementation.
// Tests inject fakes; production code uses PKCEFlow or DeviceFlow.
type AuthFn func(ctx context.Context, ep endpoint.Config) (*auth.Tokens, error)

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate and store credentials",
	RunE: func(cmd *cobra.Command, args []string) error {
		force, _ := cmd.Flags().GetBool("force")
		noBrowser, _ := cmd.Flags().GetBool("no-browser")

		explicitProfile, err := resolveProfile(cmd)
		if err != nil {
			return err
		}
		store, err := config.OpenProfile(explicitProfile)
		if err != nil {
			return err
		}
		targetProfile, err := store.ProfileName()
		if err != nil {
			return err
		}

		bt, endpointOverride, _, _, _, _, err := newBaseTransportForStore(cmd.Context(), cmd, store)
		if err != nil {
			return err
		}
		defer bt.Close() //nolint:errcheck

		ep, err := endpoint.ResolveWithClient(endpointOverride, &http.Client{Transport: bt.RoundTripper()})
		if err != nil {
			return err
		}
		bt.RegisterAuthHost(ep.KeycloakIssuer)
		baseHC := &http.Client{Transport: bt.RoundTripper(), Timeout: 10 * time.Second}
		authHC := &http.Client{Transport: bt.RoundTripper(), Timeout: 30 * time.Second}

		var persistEndpoint string
		if cmd.Flags().Changed("endpoint") {
			flagVal, _ := cmd.Flags().GetString("endpoint")
			persistEndpoint = strings.TrimRight(strings.TrimSpace(flagVal), "/")
		}

		var doAuth AuthFn
		if auth.DetectFlow(noBrowser) == auth.Device {
			doAuth = func(ctx context.Context, ep endpoint.Config) (*auth.Tokens, error) {
				return auth.DeviceFlowWithClient(ctx, ep, os.Stdout, authHC)
			}
		} else {
			doAuth = func(ctx context.Context, ep endpoint.Config) (*auth.Tokens, error) {
				return auth.PKCEFlowWithClient(ctx, ep, nil, authHC)
			}
		}

		configDir := store.Dir()
		return RunLoginWithOptions(cmd.Context(), LoginOptions{
			Endpoint:        ep,
			DoAuth:          doAuth,
			HTTPClient:      baseHC,
			ConfigDir:       configDir,
			Out:             os.Stdout,
			ErrOut:          os.Stderr,
			Force:           force,
			PersistEndpoint: persistEndpoint,
			Profile:         targetProfile,
			ExplicitProfile: explicitProfile != "",
		})
	},
}

func init() {
	loginCmd.Flags().Bool("force", false, "Overwrite existing credentials without confirmation")
	rootCmd.AddCommand(loginCmd)
}

// LoginOptions configures RunLoginWithOptions.
type LoginOptions struct {
	Endpoint        endpoint.Config
	DoAuth          AuthFn
	HTTPClient      *http.Client
	ConfigDir       string
	Out             io.Writer
	ErrOut          io.Writer
	Force           bool
	PersistEndpoint string
	Profile         string
	ExplicitProfile bool
}

// RunLogin is the testable entry point for the login command.
// doAuth performs the OAuth flow; configDir is the dir containing config.json.
func RunLogin(
	ctx context.Context,
	ep endpoint.Config,
	doAuth AuthFn,
	configDir string,
	out, errOut io.Writer,
	force bool,
) error {
	return RunLoginWithOptions(ctx, LoginOptions{
		Endpoint:  ep,
		DoAuth:    doAuth,
		ConfigDir: configDir,
		Out:       out,
		ErrOut:    errOut,
		Force:     force,
	})
}

// RunLoginWithOptions executes the login flow and optionally persists an
// explicit --endpoint override into config.json.
func RunLoginWithOptions(ctx context.Context, opts LoginOptions) error {
	store, err := config.OpenAtProfile(opts.ConfigDir, opts.Profile)
	if err != nil {
		return err
	}

	activeBefore, err := store.ActiveProfile()
	if err != nil {
		return err
	}
	targetProfile, err := store.ProfileName()
	if err != nil {
		return err
	}
	store, err = config.OpenAtProfile(opts.ConfigDir, targetProfile)
	if err != nil {
		return err
	}

	cfg, err := store.Load()
	if err != nil {
		return err
	}

	// Check for existing credentials.
	proceed, err := loginConfirmOverwrite(opts.Out, cfg, opts.Force)
	if err != nil {
		return err
	}
	if !proceed {
		return nil
	}

	// Run the OAuth flow (PKCE or device, determined by caller).
	tokens, err := opts.DoAuth(ctx, opts.Endpoint)
	if err != nil {
		return err
	}

	// Fetch tenants with a bare client (no refresh transport - tokens are fresh).
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	tenants, err := fetchJSON[api.Tenant](ctx, client, opts.Endpoint.APIBase+"/v1/admin/tenants", tokens.AccessToken, "")
	if err != nil {
		return err
	}

	// Resolve active tenant: preserve prior or auto-pick alphabetically.
	activeTenant := pickPreferred(tenants, cfg.Context.Tenant.ID)

	activeProject, err := loginResolveProject(ctx, client, opts.Endpoint, tokens.AccessToken, activeTenant.ID, cfg.Context.Project.ID)
	if err != nil {
		return err
	}

	// Persist.
	cfg.Auth = config.AuthConfig{
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
		ExpiresAt:    tokens.ExpiresAt,
		UserEmail:    tokens.UserEmail,
	}
	cfg.Context = config.ContextConfig{
		Tenant:  config.NamedRef{ID: activeTenant.ID, Name: activeTenant.Name},
		Project: activeProject,
	}
	if normalized := strings.TrimRight(strings.TrimSpace(opts.PersistEndpoint), "/"); normalized != "" {
		cfg.Endpoint = normalized
	}
	if err := store.Save(cfg); err != nil {
		return err
	}

	loginPrintResult(opts.Out, opts.ErrOut, tokens.UserEmail, activeTenant, activeProject)
	if opts.ExplicitProfile && activeBefore != "" && activeBefore != targetProfile {
		fmt.Fprintf(opts.Out, "  Profile: %s (active profile remains %q - Run 'westyx profile use %s' to make it default)\n", targetProfile, activeBefore, targetProfile)
	}
	return nil
}

// loginConfirmOverwrite checks for existing credentials and, unless --force,
// prompts the user to overwrite. Returns proceed=false when the user declines
// (the caller stops with no error).
func loginConfirmOverwrite(out io.Writer, cfg *config.Config, force bool) (bool, error) {
	if cfg.Auth.AccessToken == "" && cfg.Auth.RefreshToken == "" {
		return true, nil
	}
	if force {
		return true, nil
	}
	if !isStdinTerminal() {
		return false, clierror.ErrUsage("login requires confirmation in interactive mode, or pass --force")
	}
	fmt.Fprintf(out, "You're currently logged in as %s.\nContinue and overwrite? [y/N] ", cfg.Auth.UserEmail)
	reader := bufio.NewReader(os.Stdin)
	line, _ := reader.ReadString('\n')
	if !strings.EqualFold(strings.TrimSpace(line), "y") {
		return false, nil // user declined
	}
	return true, nil
}

// loginResolveProject picks the active project for the tenant, or an empty ref
// when there is no active tenant.
func loginResolveProject(ctx context.Context, client *http.Client, ep endpoint.Config, accessToken, tenantID, preferredProjectID string) (config.NamedRef, error) {
	if tenantID == "" {
		return config.NamedRef{}, nil
	}
	projectsURL := fmt.Sprintf("%s/v1/admin/projects?tenant_id=%s", ep.APIBase, tenantID)
	projects, err := fetchJSON[api.Project](ctx, client, projectsURL, accessToken, tenantID)
	if err != nil {
		return config.NamedRef{}, err
	}
	proj := pickPreferred(projects, preferredProjectID)
	return config.NamedRef{ID: proj.ID, Name: proj.Name}, nil
}

// loginPrintResult prints the post-login summary (identity, active tenant, and
// active project).
func loginPrintResult(out, errOut io.Writer, userEmail string, activeTenant api.Tenant, activeProject config.NamedRef) {
	if activeTenant.ID == "" {
		fmt.Fprintf(out, "✓ Logged in as %s\n", userEmail)
		fmt.Fprintf(errOut, "  ⚠ You don't belong to any tenant yet.\n")
		return
	}
	fmt.Fprintf(out, "✓ Logged in as %s\n", userEmail)
	fmt.Fprintf(out, "  Active tenant: %s (%s)\n", activeTenant.Name, activeTenant.ID)
	if activeProject.ID != "" {
		fmt.Fprintf(out, "  Active project: %s (%s)\n", activeProject.Name, activeProject.ID)
	}
}

// fetchJSON performs a GET with a bearer token and decodes the JSON response
// into a slice of T. Returns ErrAuth on 401/403.
func fetchJSON[T any](ctx context.Context, client *http.Client, url, accessToken, tenantID string) ([]T, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	if isUUID(tenantID) {
		req.Header.Set(api.HeaderTenantID, tenantID)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", url, err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, clierror.ErrAuth("not authorised - run 'westyx login' to authenticate")
	}
	body, _ := io.ReadAll(resp.Body)
	var items []T
	if json.Unmarshal(body, &items) == nil {
		return items, nil
	}
	// API may wrap the array in an object - find the first array value.
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil, fmt.Errorf("decode response from %s: %w", url, err)
	}
	for _, raw := range obj {
		if json.Unmarshal(raw, &items) == nil {
			return items, nil
		}
	}
	return nil, fmt.Errorf("decode response from %s: no array found in response body", url)
}

// pickPreferred returns the item whose ID matches priorID, or the
// alphabetically-first item by name if no match. Returns the zero value
// when items is empty.
func pickPreferred[T api.Nameable](items []T, priorID string) T {
	if priorID != "" {
		for _, item := range items {
			if item.GetID() == priorID {
				return item
			}
		}
	}
	if len(items) == 0 {
		var zero T
		return zero
	}
	sorted := make([]T, len(items))
	copy(sorted, items)
	sort.Slice(sorted, func(i, j int) bool {
		return strings.ToLower(sorted[i].GetName()) < strings.ToLower(sorted[j].GetName())
	})
	return sorted[0]
}

func isStdinTerminal() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
