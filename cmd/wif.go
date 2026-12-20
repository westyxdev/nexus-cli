package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	neturl "net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/ciwif"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/output"
)

const trustPolicyHeader = "ID\tPROVIDER\tSUBJECT\tISSUER\tAUDIENCE\tJWKS MODE\tDESCRIPTION"

const (
	maxStaticJWKSReadBytes    = 128 << 10
	maxStaticJWKSCompactBytes = 64 << 10
	maxStaticJWKSKeys         = 10
)

var privateJWKFields = []string{"d", "p", "q", "dp", "dq", "qi", "oth"}

const projectScopeIsolationHint = "Hint: Project-scope trust policies apply to all services in the project. Consider using --service <id|name> for stricter per-service isolation."

// TrustPolicyAPI is the seam the WIF trust-policy commands depend on.
type TrustPolicyAPI interface {
	GetService(ctx context.Context, idOrName, projectID, environment string) (api.Service, error)
	ListTrustPolicies(ctx context.Context, scope api.TrustPolicyScope, parentID string) ([]api.TrustPolicy, error)
	GetTrustPolicy(ctx context.Context, scope api.TrustPolicyScope, parentID, policyID string) (api.TrustPolicy, error)
	CreateTrustPolicy(ctx context.Context, scope api.TrustPolicyScope, parentID string, req api.TrustPolicyRequest) (api.TrustPolicy, error)
	UpdateTrustPolicy(ctx context.Context, scope api.TrustPolicyScope, parentID, policyID string, req api.TrustPolicyRequest) (api.TrustPolicy, error)
	DeleteTrustPolicy(ctx context.Context, scope api.TrustPolicyScope, parentID, policyID string) error
}

// TrustPolicyTarget selects service-scope or project-scope for trust-policy commands.
type TrustPolicyTarget struct {
	Service      string
	Env          string
	ProjectScope bool
}

// TrustPolicyCreateOpts holds the inputs for creating a trust policy.
type TrustPolicyCreateOpts struct {
	Target           TrustPolicyTarget
	Provider         string
	Preset           string
	IssuerURL        string
	Audience         string
	Subject          string
	Claims           []string
	PermissionScope  string
	EnvironmentScope string
	Description      string
	JWKSURL          string
	StaticJWKSFile   string
	Stdin            io.Reader
}

// TrustPolicyUpdateOpts holds the inputs for patching a trust policy.
type TrustPolicyUpdateOpts struct {
	Target           TrustPolicyTarget
	PolicyID         string
	Provider         string
	IssuerURL        string
	Audience         string
	Subject          string
	Claims           []string
	HasClaims        bool
	ClearClaims      bool
	PermissionScope  string
	EnvironmentScope string
	Description      string
	HasDescription   bool
	JWKSURL          string
	StaticJWKSFile   string
	ClearJWKS        bool
	Stdin            io.Reader
}

var wifCmd = &cobra.Command{
	Use:   "wif",
	Short: "Manage Workload Identity Federation (WIF)",
}

var wifTrustPolicyCmd = &cobra.Command{
	Use:     "trust-policy",
	Aliases: []string{"trust-policies", "tp"},
	Short:   "Manage WIF trust policies",
}

var wifTrustPolicyListCmd = &cobra.Command{
	Use:   "list",
	Short: "List WIF trust policies for a service or project",
	Args:  noArgs(""),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		target := readTrustPolicyTarget(cmd, env)
		return RunTrustPolicyList(cmd.Context(), env, env.Client, target)
	},
}

var wifTrustPolicyGetCmd = &cobra.Command{
	Use:   "get <policy-id>",
	Short: "Show one WIF trust policy",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		target := readTrustPolicyTarget(cmd, env)
		return RunTrustPolicyGet(cmd.Context(), env, env.Client, target, args[0])
	},
}

const (
	flagPermissionScope = "permission-scope"
	flagEnvScope        = "env-scope"
	flagJWKSURL         = "jwks-url"
	flagStaticJWKSFile  = "static-jwks-file"
)

var wifTrustPolicyCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a WIF trust policy",
	Args:  noArgs(""),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		provider, _ := cmd.Flags().GetString("provider")
		preset, _ := cmd.Flags().GetString("preset")
		issuer, _ := cmd.Flags().GetString("issuer")
		audience, _ := cmd.Flags().GetString("audience")
		subject, _ := cmd.Flags().GetString("subject")
		claims, _ := cmd.Flags().GetStringArray("claims")
		permScope, _ := cmd.Flags().GetString(flagPermissionScope)
		envScope, _ := cmd.Flags().GetString(flagEnvScope)
		description, _ := cmd.Flags().GetString("description")
		jwksURL, _ := cmd.Flags().GetString(flagJWKSURL)
		staticJWKSFile, _ := cmd.Flags().GetString(flagStaticJWKSFile)
		return RunTrustPolicyCreate(cmd.Context(), env, env.Client, TrustPolicyCreateOpts{
			Target:           readTrustPolicyTarget(cmd, env),
			Provider:         provider,
			Preset:           preset,
			IssuerURL:        issuer,
			Audience:         audience,
			Subject:          subject,
			Claims:           claims,
			PermissionScope:  permScope,
			EnvironmentScope: envScope,
			Description:      description,
			JWKSURL:          jwksURL,
			StaticJWKSFile:   staticJWKSFile,
			Stdin:            cmd.InOrStdin(),
		})
	},
}

var wifTrustPolicyUpdateCmd = &cobra.Command{
	Use:   "update <policy-id>",
	Short: "Update a WIF trust policy",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		provider, _ := cmd.Flags().GetString("provider")
		issuer, _ := cmd.Flags().GetString("issuer")
		audience, _ := cmd.Flags().GetString("audience")
		subject, _ := cmd.Flags().GetString("subject")
		claims, _ := cmd.Flags().GetStringArray("claims")
		clearClaims, _ := cmd.Flags().GetBool("clear-claims")
		permScope, _ := cmd.Flags().GetString(flagPermissionScope)
		envScope, _ := cmd.Flags().GetString(flagEnvScope)
		description, _ := cmd.Flags().GetString("description")
		jwksURL, _ := cmd.Flags().GetString(flagJWKSURL)
		staticJWKSFile, _ := cmd.Flags().GetString(flagStaticJWKSFile)
		clearJWKS, _ := cmd.Flags().GetBool("clear-jwks")
		return RunTrustPolicyUpdate(cmd.Context(), env, env.Client, TrustPolicyUpdateOpts{
			Target:           readTrustPolicyTarget(cmd, env),
			PolicyID:         args[0],
			Provider:         provider,
			IssuerURL:        issuer,
			Audience:         audience,
			Subject:          subject,
			Claims:           claims,
			HasClaims:        cmd.Flags().Changed("claims"),
			ClearClaims:      clearClaims,
			PermissionScope:  permScope,
			EnvironmentScope: envScope,
			Description:      description,
			HasDescription:   cmd.Flags().Changed("description"),
			JWKSURL:          jwksURL,
			StaticJWKSFile:   staticJWKSFile,
			ClearJWKS:        clearJWKS,
			Stdin:            cmd.InOrStdin(),
		})
	},
}

var wifTrustPolicyDeleteCmd = &cobra.Command{
	Use:   "delete <policy-id>",
	Short: "Delete a WIF trust policy",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		yes, _ := cmd.Flags().GetBool("yes")
		return RunTrustPolicyDelete(cmd.Context(), env, env.Client, readTrustPolicyTarget(cmd, env), args[0], yes)
	},
}

func readTrustPolicyTarget(cmd *cobra.Command, env *Env) TrustPolicyTarget {
	svc, _ := cmd.Flags().GetString("service")
	projectScope, _ := cmd.Flags().GetBool("project-scope")
	if svc != "" {
		noticeIfDefaultEnvironmentForArg(env, svc)
	}
	return TrustPolicyTarget{
		Service:      strings.TrimSpace(svc),
		Env:          env.Environment,
		ProjectScope: projectScope,
	}
}

func resolveTrustPolicyParent(ctx context.Context, env *Env, tapi TrustPolicyAPI, target TrustPolicyTarget) (api.TrustPolicyScope, string, error) {
	if env.ProjectID == "" {
		return "", "", clierror.ErrUsage(errNoActiveProject)
	}
	if target.Service != "" && target.ProjectScope {
		return "", "", clierror.ErrUsage("--service and --project-scope are mutually exclusive")
	}
	if target.Service == "" && !target.ProjectScope {
		return "", "", clierror.ErrUsage("specify --service <id|name> (recommended) or --project-scope")
	}
	if target.ProjectScope {
		return api.TrustPolicyScopeProject, env.ProjectID, nil
	}
	svc, err := tapi.GetService(ctx, target.Service, env.ProjectID, target.Env)
	if err != nil {
		return "", "", err
	}
	return api.TrustPolicyScopeService, svc.ID, nil
}

func parseClaimConstraints(raw []string) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(raw))
	for _, entry := range raw {
		k, v, ok := strings.Cut(entry, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, clierror.ErrUsage(fmt.Sprintf("invalid --claims entry %q: expected key=value", entry))
		}
		out[k] = v
	}
	return out, nil
}

func validateTrustPolicyProvider(provider string) error {
	switch provider {
	case "gcp", "aws", "aws_iam", "azure", "kubernetes", "oidc":
		return nil
	default:
		return clierror.ErrUsage(fmt.Sprintf("invalid --provider %q: must be one of gcp, aws, aws_iam, azure, kubernetes, oidc", provider))
	}
}

// RunTrustPolicyList lists trust policies for a service or project.
func RunTrustPolicyList(ctx context.Context, env *Env, tapi TrustPolicyAPI, target TrustPolicyTarget) error {
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	scope, parentID, err := resolveTrustPolicyParent(ctx, env, tapi, target)
	if err != nil {
		return err
	}
	policies, err := tapi.ListTrustPolicies(ctx, scope, parentID)
	if err != nil {
		return err
	}
	return output.Print(env.Out, trustPolicyHeader, output.WrapTrustPolicies(policies), env.Format, "")
}

// RunTrustPolicyGet fetches and displays a single trust policy.
func RunTrustPolicyGet(ctx context.Context, env *Env, tapi TrustPolicyAPI, target TrustPolicyTarget, policyID string) error {
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	scope, parentID, err := resolveTrustPolicyParent(ctx, env, tapi, target)
	if err != nil {
		return err
	}
	policy, err := tapi.GetTrustPolicy(ctx, scope, parentID, policyID)
	if err != nil {
		return err
	}
	if env.Format == "json" {
		return json.NewEncoder(env.Out).Encode(policy)
	}
	return output.Print(env.Out, trustPolicyHeader, output.WrapTrustPolicies([]api.TrustPolicy{policy}), env.Format, "")
}

// RunTrustPolicyCreate creates a service- or project-scope trust policy.
func RunTrustPolicyCreate(ctx context.Context, env *Env, tapi TrustPolicyAPI, opts TrustPolicyCreateOpts) error {
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	opts.Provider = strings.TrimSpace(opts.Provider)
	opts.Preset = strings.ToLower(strings.TrimSpace(opts.Preset))
	opts.IssuerURL = strings.TrimSpace(opts.IssuerURL)
	opts.Audience = strings.TrimSpace(opts.Audience)
	opts.Subject = strings.TrimSpace(opts.Subject)
	opts.PermissionScope = strings.TrimSpace(opts.PermissionScope)
	opts.EnvironmentScope = strings.TrimSpace(opts.EnvironmentScope)
	opts.JWKSURL = strings.TrimSpace(opts.JWKSURL)
	opts.StaticJWKSFile = strings.TrimSpace(opts.StaticJWKSFile)
	if opts.Stdin == nil {
		opts.Stdin = env.In
	}
	if err := applyTrustPolicyPreset(&opts); err != nil {
		return err
	}
	if err := validateTrustPolicyCreateOpts(opts); err != nil {
		return err
	}
	claims, err := parseClaimConstraints(opts.Claims)
	if err != nil {
		return err
	}
	var staticJWKS *json.RawMessage
	if opts.StaticJWKSFile != "" {
		raw, err := loadAndValidateStaticJWKS(opts.StaticJWKSFile, opts.Stdin)
		if err != nil {
			return err
		}
		staticJWKS = &raw
	}
	scope, parentID, err := resolveTrustPolicyParent(ctx, env, tapi, opts.Target)
	if err != nil {
		return err
	}
	req := api.TrustPolicyRequest{
		Provider:         opts.Provider,
		IssuerURL:        opts.IssuerURL,
		Audience:         opts.Audience,
		Subject:          opts.Subject,
		PermissionScope:  opts.PermissionScope,
		EnvironmentScope: opts.EnvironmentScope,
	}
	if claims != nil {
		req.ClaimsConstraint = &claims
	}
	if opts.Description != "" {
		desc := opts.Description
		req.Description = &desc
	}
	if opts.JWKSURL != "" {
		jwksURL := opts.JWKSURL
		req.JWKSURL = &jwksURL
	}
	if staticJWKS != nil {
		req.StaticJWKS = staticJWKS
	}
	created, err := tapi.CreateTrustPolicy(ctx, scope, parentID, req)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if scope == api.TrustPolicyScopeProject {
			hintOut := env.Err
			if hintOut == nil {
				hintOut = env.Out
			}
			fmt.Fprintln(hintOut, projectScopeIsolationHint)
		}
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(created)
		}
		printTrustPolicy(env, "Trust policy created", created)
	}
	return nil
}

func applyTrustPolicyPreset(opts *TrustPolicyCreateOpts) error {
	if opts.Preset == "" {
		return nil
	}
	if opts.Provider == "" {
		opts.Provider = "oidc"
	} else if opts.Provider != "oidc" {
		return clierror.ErrUsage("--preset can only be used with --provider oidc")
	}
	switch opts.Preset {
	case "github":
		if opts.IssuerURL == "" {
			opts.IssuerURL = "https://token.actions.githubusercontent.com"
		}
		if opts.Audience == "" {
			opts.Audience = ciwif.DefaultAudience
		}
	case "gitlab":
		if opts.IssuerURL == "" {
			opts.IssuerURL = "https://gitlab.com"
		}
		if opts.Audience == "" {
			opts.Audience = ciwif.DefaultAudience
		}
	case "azure":
		if opts.Audience == "" {
			opts.Audience = ciwif.DefaultAudience
		}
	case "circleci":
		// CircleCI issuer and audience depend on org ID; caller supplies --issuer and --audience.
	default:
		return clierror.ErrUsage(fmt.Sprintf("invalid --preset %q: must be one of github, gitlab, azure, circleci", opts.Preset))
	}
	return nil
}

func validatePermissionScope(scope string) error {
	if scope == "" || scope == "read" || scope == "write" {
		return nil
	}
	return clierror.ErrUsage(fmt.Sprintf("invalid --permission-scope %q: must be read or write", scope))
}

func validateEnvironmentScope(scope string) error {
	if scope == "" || scope == "non_prod" || scope == "prod" || scope == "all" {
		return nil
	}
	return clierror.ErrUsage(fmt.Sprintf("invalid --env-scope %q: must be non_prod, prod, or all", scope))
}

func validateTrustPolicyCreateOpts(opts TrustPolicyCreateOpts) error {
	if opts.Provider == "" {
		return clierror.ErrUsage("--provider is required")
	}
	if err := validateTrustPolicyProvider(opts.Provider); err != nil {
		return err
	}
	if err := validatePermissionScope(opts.PermissionScope); err != nil {
		return err
	}
	if err := validateEnvironmentScope(opts.EnvironmentScope); err != nil {
		return err
	}
	if opts.Subject == "" {
		return clierror.ErrUsage("--subject is required")
	}
	if opts.Provider != "aws_iam" {
		if opts.IssuerURL == "" {
			return clierror.ErrUsage("--issuer is required for OIDC providers")
		}
		if opts.Audience == "" {
			return clierror.ErrUsage("--audience is required for OIDC providers")
		}
	}
	if opts.JWKSURL != "" && opts.StaticJWKSFile != "" {
		return clierror.ErrUsage("--jwks-url and --static-jwks-file are mutually exclusive")
	}
	if (opts.JWKSURL != "" || opts.StaticJWKSFile != "") && opts.Provider != "kubernetes" {
		return clierror.ErrUsage("--jwks-url and --static-jwks-file are only supported for --provider kubernetes")
	}
	if opts.JWKSURL != "" {
		if err := validateHTTPSURL(opts.JWKSURL, "--jwks-url"); err != nil {
			return err
		}
	}
	return nil
}

// RunTrustPolicyUpdate patches an existing trust policy.
func RunTrustPolicyUpdate(ctx context.Context, env *Env, tapi TrustPolicyAPI, opts TrustPolicyUpdateOpts) error {
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	if opts.Stdin == nil {
		opts.Stdin = env.In
	}
	req, err := buildTrustPolicyUpdateRequest(opts)
	if err != nil {
		return err
	}
	scope, parentID, err := resolveTrustPolicyParent(ctx, env, tapi, opts.Target)
	if err != nil {
		return err
	}
	updated, err := tapi.UpdateTrustPolicy(ctx, scope, parentID, opts.PolicyID, req)
	if err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(updated)
		}
		printTrustPolicy(env, "Trust policy updated", updated)
	}
	return nil
}

func buildTrustPolicyUpdateRequest(opts TrustPolicyUpdateOpts) (api.TrustPolicyRequest, error) {
	if opts.HasClaims && opts.ClearClaims {
		return api.TrustPolicyRequest{}, clierror.ErrUsage("--claims and --clear-claims are mutually exclusive")
	}
	req := api.TrustPolicyRequest{
		Provider:         strings.TrimSpace(opts.Provider),
		IssuerURL:        strings.TrimSpace(opts.IssuerURL),
		Audience:         strings.TrimSpace(opts.Audience),
		Subject:          strings.TrimSpace(opts.Subject),
		PermissionScope:  strings.TrimSpace(opts.PermissionScope),
		EnvironmentScope: strings.TrimSpace(opts.EnvironmentScope),
	}
	if req.Provider != "" {
		if err := validateTrustPolicyProvider(req.Provider); err != nil {
			return api.TrustPolicyRequest{}, err
		}
	}
	if err := validatePermissionScope(req.PermissionScope); err != nil {
		return api.TrustPolicyRequest{}, err
	}
	if err := validateEnvironmentScope(req.EnvironmentScope); err != nil {
		return api.TrustPolicyRequest{}, err
	}
	if err := applyTrustPolicyUpdateClaims(&req, opts); err != nil {
		return api.TrustPolicyRequest{}, err
	}
	if opts.HasDescription {
		desc := opts.Description
		req.Description = &desc
	}
	if err := applyTrustPolicyUpdateJWKS(&req, opts); err != nil {
		return api.TrustPolicyRequest{}, err
	}
	if isTrustPolicyUpdateEmpty(req) {
		return api.TrustPolicyRequest{}, clierror.ErrUsage("specify at least one field to update")
	}
	return req, nil
}

func applyTrustPolicyUpdateClaims(req *api.TrustPolicyRequest, opts TrustPolicyUpdateOpts) error {
	if opts.ClearClaims {
		empty := map[string]any{}
		req.ClaimsConstraint = &empty
		return nil
	}
	if !opts.HasClaims {
		return nil
	}
	claims, err := parseClaimConstraints(opts.Claims)
	if err != nil {
		return err
	}
	req.ClaimsConstraint = &claims
	return nil
}

func applyTrustPolicyUpdateJWKS(req *api.TrustPolicyRequest, opts TrustPolicyUpdateOpts) error {
	jwksURL := strings.TrimSpace(opts.JWKSURL)
	staticJWKSFile := strings.TrimSpace(opts.StaticJWKSFile)
	if opts.ClearJWKS && (jwksURL != "" || staticJWKSFile != "") {
		return clierror.ErrUsage("--clear-jwks cannot be combined with --jwks-url or --static-jwks-file")
	}
	if jwksURL != "" && staticJWKSFile != "" {
		return clierror.ErrUsage("--jwks-url and --static-jwks-file are mutually exclusive")
	}
	if req.Provider != "" && (jwksURL != "" || staticJWKSFile != "") && req.Provider != "kubernetes" {
		return clierror.ErrUsage("--jwks-url and --static-jwks-file are only supported for --provider kubernetes")
	}
	switch {
	case opts.ClearJWKS:
		empty := ""
		nullRaw := json.RawMessage("null")
		req.JWKSURL = &empty
		req.StaticJWKS = &nullRaw
	case jwksURL != "":
		if err := validateHTTPSURL(jwksURL, "--jwks-url"); err != nil {
			return err
		}
		nullRaw := json.RawMessage("null")
		req.JWKSURL = &jwksURL
		req.StaticJWKS = &nullRaw
	case staticJWKSFile != "":
		raw, err := loadAndValidateStaticJWKS(staticJWKSFile, opts.Stdin)
		if err != nil {
			return err
		}
		empty := ""
		req.JWKSURL = &empty
		req.StaticJWKS = &raw
	}
	return nil
}

func isTrustPolicyUpdateEmpty(req api.TrustPolicyRequest) bool {
	hasIdentityChange := req.Provider != "" || req.IssuerURL != "" || req.Audience != "" || req.Subject != ""
	hasScopeChange := req.PermissionScope != "" || req.EnvironmentScope != "" || req.ClaimsConstraint != nil || req.Description != nil
	hasJWKSChange := req.JWKSURL != nil || req.StaticJWKS != nil
	return !hasIdentityChange && !hasScopeChange && !hasJWKSChange
}

func validateHTTPSURL(raw, flagName string) error {
	u, err := neturl.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return clierror.ErrUsage(fmt.Sprintf("%s must be a valid HTTPS URL", flagName))
	}
	return nil
}

func readLimitedWithCap(r io.Reader, label string, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", label, err)
	}
	if int64(len(data)) > limit {
		return nil, clierror.ErrUsage(fmt.Sprintf("%s exceeds maximum size of %d bytes", label, limit))
	}
	return data, nil
}

func loadAndValidateStaticJWKS(path string, stdin io.Reader) (json.RawMessage, error) {
	var raw []byte
	var err error
	if path == "-" {
		if stdin == nil {
			return nil, clierror.ErrUsage("stdin is not available for --static-jwks-file -")
		}
		raw, err = readLimitedWithCap(stdin, "stdin", maxStaticJWKSReadBytes)
		if err != nil {
			return nil, err
		}
	} else {
		f, openErr := os.Open(path)
		if openErr != nil {
			return nil, fmt.Errorf("read --static-jwks-file %q: %w", path, openErr)
		}
		defer func() { _ = f.Close() }()
		raw, err = readLimitedWithCap(f, path, maxStaticJWKSReadBytes)
		if err != nil {
			return nil, err
		}
	}

	var compacted bytes.Buffer
	if err := json.Compact(&compacted, raw); err != nil {
		return nil, clierror.ErrUsage(fmt.Sprintf("invalid --static-jwks-file JSON: %v", err))
	}
	if compacted.Len() > maxStaticJWKSCompactBytes {
		return nil, clierror.ErrUsage(fmt.Sprintf("compacted --static-jwks-file exceeds maximum size of %d bytes", maxStaticJWKSCompactBytes))
	}

	var doc struct {
		Keys []map[string]json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(compacted.Bytes(), &doc); err != nil {
		return nil, clierror.ErrUsage(fmt.Sprintf("invalid --static-jwks-file structure: %v", err))
	}
	if len(doc.Keys) == 0 || len(doc.Keys) > maxStaticJWKSKeys {
		return nil, clierror.ErrUsage(fmt.Sprintf("--static-jwks-file must contain between 1 and %d keys in keys[]", maxStaticJWKSKeys))
	}
	for i, key := range doc.Keys {
		if err := validateStaticJWKEntry(i, key); err != nil {
			return nil, err
		}
	}
	return json.RawMessage(compacted.Bytes()), nil
}

func validateStaticJWKEntry(index int, key map[string]json.RawMessage) error {
	if key == nil {
		return clierror.ErrUsage(fmt.Sprintf("--static-jwks-file keys[%d] must be a JSON object", index))
	}
	for _, field := range privateJWKFields {
		if _, hasPrivate := key[field]; hasPrivate {
			return clierror.ErrUsage(fmt.Sprintf("--static-jwks-file keys[%d] contains private key field %q; only public JWKs are allowed", index, field))
		}
	}
	var kty string
	if rawKty, ok := key["kty"]; !ok || json.Unmarshal(rawKty, &kty) != nil || kty != "RSA" {
		return clierror.ErrUsage(fmt.Sprintf("--static-jwks-file keys[%d] must have kty \"RSA\"", index))
	}
	var kid string
	if rawKid, ok := key["kid"]; !ok || json.Unmarshal(rawKid, &kid) != nil || strings.TrimSpace(kid) == "" {
		return clierror.ErrUsage(fmt.Sprintf("--static-jwks-file keys[%d] must have a non-empty string kid", index))
	}
	return nil
}

// RunTrustPolicyDelete deletes a trust policy after a confirmation gate.
func RunTrustPolicyDelete(ctx context.Context, env *Env, tapi TrustPolicyAPI, target TrustPolicyTarget, policyID string, yes bool) error {
	if err := validateServiceFormat(env.Format); err != nil {
		return err
	}
	scope, parentID, err := resolveTrustPolicyParent(ctx, env, tapi, target)
	if err != nil {
		return err
	}
	promptOut := env.Out
	if env.Format == "json" && env.Err != nil {
		promptOut = env.Err
	}
	proceed, gerr := Gate(env.In, promptOut, GateOpts{
		Yes:         yes,
		Default:     false,
		Prompt:      fmt.Sprintf("Delete trust policy %s?", policyID),
		NoTTYReason: fmt.Sprintf("Refusing to delete trust policy %s without --yes.", policyID),
	})
	if gerr != nil {
		return gerr
	}
	if !proceed {
		return nil
	}
	if err := tapi.DeleteTrustPolicy(ctx, scope, parentID, policyID); err != nil {
		return fmt.Errorf("✗ %w", err)
	}
	if !env.Quiet {
		if env.Format == "json" {
			return json.NewEncoder(env.Out).Encode(struct {
				ID      string `json:"id"`
				Scope   string `json:"scope"`
				Deleted bool   `json:"deleted"`
			}{
				ID:      policyID,
				Scope:   string(scope),
				Deleted: true,
			})
		}
		fmt.Fprintf(env.Out, "✓ Trust policy %s deleted.\n", policyID)
	}
	return nil
}

func printTrustPolicy(env *Env, heading string, p api.TrustPolicy) {
	fmt.Fprintf(env.Out, "✓ %s: %s\n", heading, output.SanitizeText(p.ID))
	fmt.Fprintf(env.Out, "  Scope:     %s\n", output.SanitizeText(p.Scope))
	fmt.Fprintf(env.Out, "  Provider:  %s\n", output.SanitizeText(p.Provider))
	fmt.Fprintf(env.Out, "  Subject:   %s\n", output.SanitizeText(p.Subject))
	if p.IssuerURL != "" {
		fmt.Fprintf(env.Out, "  Issuer:    %s\n", output.SanitizeText(p.IssuerURL))
	}
	if p.Audience != "" {
		fmt.Fprintf(env.Out, "  Audience:  %s\n", output.SanitizeText(p.Audience))
	}
	fmt.Fprintf(env.Out, "  JWKSMode:  %s\n", output.SanitizeText(p.JWKSMode()))
	if p.JWKSURL != "" {
		fmt.Fprintf(env.Out, "  JWKSURL:   %s\n", output.SanitizeText(p.JWKSURL))
	}
	if p.PermissionScope != "" {
		fmt.Fprintf(env.Out, "  PermScope: %s\n", output.SanitizeText(p.PermissionScope))
	}
	if p.EnvironmentScope != "" && p.Scope == "project" {
		fmt.Fprintf(env.Out, "  EnvScope:  %s\n", output.SanitizeText(p.EnvironmentScope))
	}
	if p.Description != "" {
		fmt.Fprintf(env.Out, "  Desc:      %s\n", output.SanitizeText(p.Description))
	}
}

var wifTokenCmd = &cobra.Command{
	Use:   "token",
	Short: "Exchange a CI/CD OIDC JWT for a short-lived Nexus WIF session token",
	Args:  noArgs(""),
	RunE: func(cmd *cobra.Command, _ []string) error {
		serviceURL, _ := cmd.Flags().GetString("service-url")
		oidcToken, _ := cmd.Flags().GetString("oidc-token")
		audience, _ := cmd.Flags().GetString("audience")
		return runWIFToken(cmd.Context(), cmd, serviceURL, oidcToken, audience)
	},
}

func renderWIFTokenOutput(w io.Writer, format string, res ciwif.ExchangeResult) error {
	switch format {
	case "plain":
		_, err := fmt.Fprintln(w, res.SessionToken)
		return err
	case "json":
		return json.NewEncoder(w).Encode(res)
	default:
		_, err := fmt.Fprintf(w, "Session token minted (provider=%s, scope=%s, expires_in=%ds)\n%s\n",
			res.WIFProvider, res.Scope, res.ExpiresIn, res.SessionToken)
		return err
	}
}

func bindTrustPolicyScopeFlags(cmd *cobra.Command) {
	cmd.Flags().String("service", "", "Target service ID or name (recommended for per-service isolation)")
	cmd.Flags().String("env", "", "Disambiguate a service name that exists in multiple environments")
	cmd.Flags().Bool("project-scope", false, "Target project-scope trust policies instead of a single service")
}

func bindTrustPolicyWriteFlags(cmd *cobra.Command) {
	cmd.Flags().String("provider", "", "Identity provider: gcp, aws, aws_iam, azure, kubernetes, or oidc")
	cmd.Flags().String("issuer", "", "OIDC issuer URL (not used for aws_iam)")
	cmd.Flags().String("audience", "", "Expected OIDC audience claim (not used for aws_iam)")
	cmd.Flags().String("subject", "", "Expected subject claim or AWS IAM role ARN")
	cmd.Flags().StringArray("claims", nil, "Additional flat claim constraint as key=value (repeatable)")
	cmd.Flags().String(flagPermissionScope, "", "WIF session permission scope: read or write (defaults to read for oidc)")
	cmd.Flags().String(flagEnvScope, "", "Project-scope environment sensitivity bound: non_prod, prod, or all (defaults to non_prod for project-scope oidc)")
	cmd.Flags().String("description", "", "Human-readable description")
	cmd.Flags().String(flagJWKSURL, "", "Custom HTTPS JWKS URL override (kubernetes provider only)")
	cmd.Flags().String(flagStaticJWKSFile, "", "Path to static JWKS JSON file, or '-' for stdin (kubernetes provider only)")
}

func init() {
	for _, c := range []*cobra.Command{
		wifTrustPolicyListCmd,
		wifTrustPolicyGetCmd,
		wifTrustPolicyCreateCmd,
		wifTrustPolicyUpdateCmd,
		wifTrustPolicyDeleteCmd,
	} {
		bindTrustPolicyScopeFlags(c)
	}
	bindTrustPolicyWriteFlags(wifTrustPolicyCreateCmd)
	wifTrustPolicyCreateCmd.Flags().String("preset", "", "CI/CD OIDC preset: github, gitlab, azure, or circleci")
	bindTrustPolicyWriteFlags(wifTrustPolicyUpdateCmd)
	wifTrustPolicyUpdateCmd.Flags().Bool("clear-claims", false, "Clear all claim constraints on the trust policy")
	wifTrustPolicyUpdateCmd.Flags().Bool("clear-jwks", false, "Clear custom JWKS URL / static JWKS and revert to OIDC auto-discovery")
	wifTrustPolicyDeleteCmd.Flags().Bool("yes", false, "Skip the confirmation prompt")

	wifTokenCmd.Flags().String("service-url", "", "Target service endpoint URL (or set WESTYX_SERVICE_URL)")
	wifTokenCmd.Flags().String("oidc-token", "", "Explicit upstream OIDC JWT (defaults to auto-detected CI/CD OIDC token)")
	wifTokenCmd.Flags().String("audience", "", "Audience for GitHub Actions OIDC token request (default: westyx-nexus)")

	wifTrustPolicyCmd.AddCommand(
		wifTrustPolicyListCmd,
		wifTrustPolicyGetCmd,
		wifTrustPolicyCreateCmd,
		wifTrustPolicyUpdateCmd,
		wifTrustPolicyDeleteCmd,
	)
	wifCmd.AddCommand(wifTrustPolicyCmd, wifTokenCmd)
	rootCmd.AddCommand(wifCmd)
}
