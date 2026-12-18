package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/output"
)

const keyListHeader = "ID\tNAME\tPREFIX\tCAPABILITY\tSCOPE\tKEY_SCOPE\tENV/SERVICE\tEXPIRES_AT"

// KeyAPI is the seam the `westyx key` commands depend on.
type KeyAPI interface {
	ListAPIKeys(ctx context.Context, projectID string) ([]api.APIKey, error)
	CreateAPIKey(ctx context.Context, projectID string, req api.CreateAPIKeyRequest) (api.APIKeyCreated, error)
	RevokeAPIKey(ctx context.Context, projectID, keyID string) error
	GetService(ctx context.Context, idOrName, projectID, environment string) (api.Service, error)
	ListServices(ctx context.Context, projectID, environment string) ([]api.Service, error)
}

// KeyCreateOpts configures `westyx key create`.
type KeyCreateOpts struct {
	Scope       string
	Service     string
	Env         string
	EnvExplicit bool
	Capability  string
	KeyScope    string
	Name        string
}

var keyCmd = &cobra.Command{
	Use:   "key",
	Short: "Manage project API keys",
}

var keyListCmd = &cobra.Command{
	Use:   "list",
	Short: "List active project API keys",
	Args:  noArgs(""),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		return RunKeyList(cmd.Context(), env, env.Client)
	},
}

// RunKeyList lists active API keys for the active project (never showing hashes).
func RunKeyList(ctx context.Context, env *Env, kapi KeyAPI) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	keys, err := kapi.ListAPIKeys(ctx, env.ProjectID)
	if err != nil {
		return err
	}

	serviceNames := make(map[string]string)
	for _, k := range keys {
		if k.ServiceID != "" {
			if svcs, listErr := kapi.ListServices(ctx, env.ProjectID, ""); listErr == nil {
				for _, s := range svcs {
					serviceNames[s.ID] = s.Name
				}
			}
			break
		}
	}

	return output.Print(env.Out, keyListHeader, output.WrapAPIKeys(keys, serviceNames), env.Format, "")
}

var keyCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new API key (raw key is shown only once)",
	Args:  noArgs(""),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		scope, _ := cmd.Flags().GetString("scope")
		service, _ := cmd.Flags().GetString("service")
		capability, _ := cmd.Flags().GetString("capability")
		keyScope, _ := cmd.Flags().GetString("key-scope")
		name, _ := cmd.Flags().GetString("name")
		if scope == "env" || (scope == "service" && service != "") {
			noticeIfDefaultEnvironmentForArg(env, service)
		}
		return RunKeyCreate(cmd.Context(), env, env.Client, KeyCreateOpts{
			Scope:       scope,
			Service:     service,
			Env:         env.Environment,
			EnvExplicit: cmd.Flags().Changed("env"),
			Capability:  capability,
			KeyScope:    keyScope,
			Name:        name,
		})
	},
}

// RunKeyCreate validates scope flags, infers capability when omitted for
// service-scoped keys, creates the key, and prints the one-time raw_key.
func RunKeyCreate(ctx context.Context, env *Env, kapi KeyAPI, opts KeyCreateOpts) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	req, err := buildCreateKeyRequest(ctx, env, kapi, opts)
	if err != nil {
		return err
	}

	created, err := kapi.CreateAPIKey(ctx, env.ProjectID, req)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	switch env.Format {
	case "json":
		return json.NewEncoder(env.Out).Encode(created)
	case "plain":
		fmt.Fprintln(env.Out, created.RawKey)
		return nil
	default:
		if env.Quiet {
			fmt.Fprintln(env.Out, created.RawKey)
			return nil
		}
		printAPIKeyCreated(env, created)
		return nil
	}
}

func buildCreateKeyRequest(ctx context.Context, env *Env, kapi KeyAPI, opts KeyCreateOpts) (api.CreateAPIKeyRequest, error) {
	keyScope, capability, err := validateCreateKeyOptions(opts)
	if err != nil {
		return api.CreateAPIKeyRequest{}, err
	}
	req := api.CreateAPIKeyRequest{
		Scope:      opts.Scope,
		Capability: capability,
		KeyScope:   keyScope,
		Name:       opts.Name,
	}
	switch opts.Scope {
	case "service":
		err = applyServiceKeyTarget(ctx, env, kapi, opts, &req)
	case "env":
		err = applyEnvKeyTarget(opts, &req)
	case "project":
		err = applyProjectKeyTarget(opts, &req)
	}
	if err != nil {
		return api.CreateAPIKeyRequest{}, err
	}
	return req, nil
}

func validateCreateKeyOptions(opts KeyCreateOpts) (string, string, error) {
	switch opts.Scope {
	case "service", "env", "project":
	case "":
		return "", "", clierror.ErrUsage("--scope is required (service, env, or project)")
	default:
		return "", "", clierror.ErrUsage(fmt.Sprintf("invalid --scope %q: must be service, env, or project", opts.Scope))
	}

	keyScope := opts.KeyScope
	if keyScope == "" {
		keyScope = "read"
	}
	if keyScope != "read" && keyScope != "write" {
		return "", "", clierror.ErrUsage(fmt.Sprintf("invalid --key-scope %q: must be read or write", keyScope))
	}

	capability := opts.Capability
	if capability != "" && capability != serviceKindBackend && capability != serviceKindFrontend {
		return "", "", clierror.ErrUsage(fmt.Sprintf("invalid --capability %q: must be backend or frontend", capability))
	}
	return keyScope, capability, nil
}

func applyServiceKeyTarget(ctx context.Context, env *Env, kapi KeyAPI, opts KeyCreateOpts, req *api.CreateAPIKeyRequest) error {
	if opts.Service == "" {
		return clierror.ErrUsage("--service is required when --scope is service")
	}
	svc, err := kapi.GetService(ctx, opts.Service, env.ProjectID, opts.Env)
	if err != nil {
		return err
	}
	req.ServiceID = svc.ID
	if svc.Kind == serviceKindMobile && req.Capability == serviceKindBackend {
		return clierror.ErrUsage("mobile services cannot use backend (wxs_) API keys - use --capability frontend (wxp_)")
	}
	if req.Capability == "" {
		capVal, err := inferServiceKeyCapability(svc.Kind)
		if err != nil {
			return err
		}
		req.Capability = capVal
	}
	return nil
}

func inferServiceKeyCapability(kind string) (string, error) {
	switch kind {
	case serviceKindBackend:
		return serviceKindBackend, nil
	case serviceKindFrontend, serviceKindMobile:
		return serviceKindFrontend, nil
	default:
		return "", clierror.ErrUsage(fmt.Sprintf("cannot infer --capability from service kind %q - pass --capability backend|frontend", kind))
	}
}

func applyEnvKeyTarget(opts KeyCreateOpts, req *api.CreateAPIKeyRequest) error {
	if opts.Service != "" {
		return clierror.ErrUsage("--service cannot be used with --scope env")
	}
	if opts.Env == "" {
		return clierror.ErrUsage("--env is required when --scope is env (or set a default with 'westyx environment set <name>')")
	}
	req.Env = opts.Env
	if req.Capability == "" {
		req.Capability = serviceKindBackend
	}
	return nil
}

func applyProjectKeyTarget(opts KeyCreateOpts, req *api.CreateAPIKeyRequest) error {
	if opts.Service != "" {
		return clierror.ErrUsage("--service cannot be used with --scope project")
	}
	if opts.EnvExplicit {
		return clierror.ErrUsage("--env cannot be used with --scope project")
	}
	if req.Capability == "" {
		req.Capability = serviceKindBackend
	}
	return nil
}

func printAPIKeyCreated(env *Env, k api.APIKeyCreated) {
	expires := "never"
	if k.ExpiresAt != nil {
		expires = output.FormatSnapshotCreated(*k.ExpiresAt)
	}
	fmt.Fprintf(env.Out, "✓ API key created: %s %q\n", k.ID, k.Name)
	fmt.Fprintf(env.Out, "  Key:         %s\n", k.RawKey)
	fmt.Fprintf(env.Out, "  Capability:  %s\n", k.Capability)
	fmt.Fprintf(env.Out, "  Scope:       %s\n", k.Scope)
	fmt.Fprintf(env.Out, "  Key scope:   %s\n", k.KeyScope)
	fmt.Fprintf(env.Out, "  Expires:     %s\n", expires)
	fmt.Fprintln(env.Out, "  Save this key now - it will not be shown again.")
}

var keyRevokeCmd = &cobra.Command{
	Use:   "revoke <key-id-or-name-prefix>",
	Short: "Revoke an active project API key",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		yes, _ := cmd.Flags().GetBool("yes")
		return RunKeyRevoke(cmd.Context(), env, env.Client, args[0], yes)
	},
}

// RunKeyRevoke resolves keyArg unambiguously against active project keys and
// revokes it behind a confirmation gate (refusing non-TTY without --yes).
func RunKeyRevoke(ctx context.Context, env *Env, kapi KeyAPI, keyArg string, yes bool) error {
	if env.ProjectID == "" {
		return clierror.ErrUsage(errNoActiveProject)
	}
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	keys, err := kapi.ListAPIKeys(ctx, env.ProjectID)
	if err != nil {
		return err
	}
	target, err := resolveAPIKey(keyArg, keys)
	if err != nil {
		return err
	}

	promptOut := env.Out
	if env.Format == "json" && env.Err != nil {
		promptOut = env.Err
	}
	label := formatKeyLabel(target)
	proceed, gerr := Gate(env.In, promptOut, GateOpts{
		Yes:         yes,
		Default:     false,
		Prompt:      fmt.Sprintf("Revoke API key %s?", label),
		NoTTYReason: fmt.Sprintf("Refusing to revoke API key %s without --yes.", label),
	})
	if gerr != nil {
		return gerr
	}
	if !proceed {
		return nil
	}

	if err := kapi.RevokeAPIKey(ctx, env.ProjectID, target.ID); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		switch env.Format {
		case "json":
			return json.NewEncoder(env.Out).Encode(struct {
				ID        string `json:"id"`
				Name      string `json:"name"`
				KeyPrefix string `json:"key_prefix"`
				Revoked   bool   `json:"revoked"`
			}{
				ID:        target.ID,
				Name:      target.Name,
				KeyPrefix: target.KeyPrefix,
				Revoked:   true,
			})
		case "plain":
			fmt.Fprintln(env.Out, target.ID)
		default:
			fmt.Fprintf(env.Out, "✓ API key %s revoked.\n", label)
		}
	}
	return nil
}

func formatKeyLabel(k api.APIKey) string {
	name := k.ID
	if k.Name != "" {
		name = fmt.Sprintf("%q", k.Name)
	}
	if k.KeyPrefix != "" {
		return fmt.Sprintf("%s (%s)", name, k.KeyPrefix)
	}
	return name
}

func resolveAPIKey(arg string, keys []api.APIKey) (api.APIKey, error) {
	if isUUID(arg) {
		if k, ok := findAPIKeyByID(arg, keys); ok {
			return k, nil
		}
		return api.APIKey{}, clierror.ErrUsage(fmt.Sprintf("no API key with ID %q", arg))
	}

	lower := strings.ToLower(arg)
	if exact := findAPIKeysExact(lower, keys); len(exact) > 0 {
		return singleOrAmbiguousKey(arg, exact)
	}

	prefix := findAPIKeysByPrefix(lower, keys)
	if len(prefix) == 0 {
		return api.APIKey{}, clierror.ErrUsage(fmt.Sprintf("no API key matching %q - run 'westyx key list' to see active keys", arg))
	}
	return singleOrAmbiguousKey(arg, prefix)
}

func findAPIKeyByID(id string, keys []api.APIKey) (api.APIKey, bool) {
	for _, k := range keys {
		if k.ID == id {
			return k, true
		}
	}
	return api.APIKey{}, false
}

func findAPIKeysExact(lower string, keys []api.APIKey) []api.APIKey {
	var exact []api.APIKey
	for _, k := range keys {
		if strings.ToLower(k.Name) == lower || strings.ToLower(k.KeyPrefix) == lower {
			exact = append(exact, k)
		}
	}
	return exact
}

func findAPIKeysByPrefix(lower string, keys []api.APIKey) []api.APIKey {
	var prefix []api.APIKey
	for _, k := range keys {
		if strings.HasPrefix(strings.ToLower(k.ID), lower) ||
			strings.HasPrefix(strings.ToLower(k.KeyPrefix), lower) {
			prefix = append(prefix, k)
		}
	}
	return prefix
}

func singleOrAmbiguousKey(arg string, matches []api.APIKey) (api.APIKey, error) {
	if len(matches) == 1 {
		return matches[0], nil
	}
	return api.APIKey{}, ambiguousKeyError(arg, matches)
}

func ambiguousKeyError(arg string, matches []api.APIKey) error {
	parts := make([]string, len(matches))
	for i, m := range matches {
		parts[i] = fmt.Sprintf("%s (%s)", m.ID, m.Name)
	}
	return clierror.ErrUsage(fmt.Sprintf("multiple API keys match %q (%s) - use the UUID to disambiguate",
		arg, strings.Join(parts, ", ")))
}

func init() {
	keyCreateCmd.Flags().String("scope", "", "Key scope: service, env, or project (required)")
	keyCreateCmd.Flags().String("service", "", "Target service ID or name (required for --scope service)")
	keyCreateCmd.Flags().String("env", "", "Target environment (required for --scope env; disambiguates --service)")
	keyCreateCmd.Flags().String("capability", "", "Key capability: backend or frontend (inferred from --service when --scope service, including frontend for mobile; defaults to backend otherwise)")
	keyCreateCmd.Flags().String("key-scope", "read", "Permission scope: read or write (default: read)")
	keyCreateCmd.Flags().String("name", "", "Human-readable key name (server defaults to 'default')")

	keyRevokeCmd.Flags().BoolP("yes", "y", false, "Skip the confirmation prompt")

	keyCmd.AddCommand(keyListCmd, keyCreateCmd, keyRevokeCmd)
	rootCmd.AddCommand(keyCmd)
}
