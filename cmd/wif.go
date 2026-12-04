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

const trustPolicyHeader = "ID\tPROVIDER\tSUBJECT\tISSUER\tAUDIENCE\tDESCRIPTION"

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
	Target      TrustPolicyTarget
	Provider    string
	IssuerURL   string
	Audience    string
	Subject     string
	Claims      []string
	Description string
}

// TrustPolicyUpdateOpts holds the inputs for patching a trust policy.
type TrustPolicyUpdateOpts struct {
	Target         TrustPolicyTarget
	PolicyID       string
	Provider       string
	IssuerURL      string
	Audience       string
	Subject        string
	Claims         []string
	HasClaims      bool
	ClearClaims    bool
	Description    string
	HasDescription bool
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
		issuer, _ := cmd.Flags().GetString("issuer")
		audience, _ := cmd.Flags().GetString("audience")
		subject, _ := cmd.Flags().GetString("subject")
		claims, _ := cmd.Flags().GetStringArray("claims")
		description, _ := cmd.Flags().GetString("description")
		return RunTrustPolicyCreate(cmd.Context(), env, env.Client, TrustPolicyCreateOpts{
			Target:      readTrustPolicyTarget(cmd, env),
			Provider:    provider,
			IssuerURL:   issuer,
			Audience:    audience,
			Subject:     subject,
			Claims:      claims,
			Description: description,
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
		description, _ := cmd.Flags().GetString("description")
		return RunTrustPolicyUpdate(cmd.Context(), env, env.Client, TrustPolicyUpdateOpts{
			Target:         readTrustPolicyTarget(cmd, env),
			PolicyID:       args[0],
			Provider:       provider,
			IssuerURL:      issuer,
			Audience:       audience,
			Subject:        subject,
			Claims:         claims,
			HasClaims:      cmd.Flags().Changed("claims"),
			ClearClaims:    clearClaims,
			Description:    description,
			HasDescription: cmd.Flags().Changed("description"),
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
	opts.IssuerURL = strings.TrimSpace(opts.IssuerURL)
	opts.Audience = strings.TrimSpace(opts.Audience)
	opts.Subject = strings.TrimSpace(opts.Subject)
	if err := validateTrustPolicyCreateOpts(opts); err != nil {
		return err
	}
	claims, err := parseClaimConstraints(opts.Claims)
	if err != nil {
		return err
	}
	scope, parentID, err := resolveTrustPolicyParent(ctx, env, tapi, opts.Target)
	if err != nil {
		return err
	}
	req := api.TrustPolicyRequest{
		Provider:  opts.Provider,
		IssuerURL: opts.IssuerURL,
		Audience:  opts.Audience,
		Subject:   opts.Subject,
	}
	if claims != nil {
		req.ClaimsConstraint = &claims
	}
	if opts.Description != "" {
		desc := opts.Description
		req.Description = &desc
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

func validateTrustPolicyCreateOpts(opts TrustPolicyCreateOpts) error {
	if opts.Provider == "" {
		return clierror.ErrUsage("--provider is required")
	}
	if err := validateTrustPolicyProvider(opts.Provider); err != nil {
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
	return nil
}

// RunTrustPolicyUpdate patches an existing trust policy.
func RunTrustPolicyUpdate(ctx context.Context, env *Env, tapi TrustPolicyAPI, opts TrustPolicyUpdateOpts) error {
	if err := validateServiceFormat(env.Format); err != nil {
		return err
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
		Provider:  strings.TrimSpace(opts.Provider),
		IssuerURL: strings.TrimSpace(opts.IssuerURL),
		Audience:  strings.TrimSpace(opts.Audience),
		Subject:   strings.TrimSpace(opts.Subject),
	}
	if req.Provider != "" {
		if err := validateTrustPolicyProvider(req.Provider); err != nil {
			return api.TrustPolicyRequest{}, err
		}
	}
	if opts.ClearClaims {
		empty := map[string]any{}
		req.ClaimsConstraint = &empty
	} else if opts.HasClaims {
		claims, err := parseClaimConstraints(opts.Claims)
		if err != nil {
			return api.TrustPolicyRequest{}, err
		}
		req.ClaimsConstraint = &claims
	}
	if opts.HasDescription {
		desc := opts.Description
		req.Description = &desc
	}
	if req.Provider == "" && req.IssuerURL == "" && req.Audience == "" && req.Subject == "" &&
		req.ClaimsConstraint == nil && req.Description == nil {
		return api.TrustPolicyRequest{}, clierror.ErrUsage("specify at least one field to update")
	}
	return req, nil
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
	if p.Description != "" {
		fmt.Fprintf(env.Out, "  Desc:      %s\n", output.SanitizeText(p.Description))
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
	cmd.Flags().String("description", "", "Human-readable description")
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
	bindTrustPolicyWriteFlags(wifTrustPolicyUpdateCmd)
	wifTrustPolicyUpdateCmd.Flags().Bool("clear-claims", false, "Clear all claim constraints on the trust policy")
	wifTrustPolicyDeleteCmd.Flags().Bool("yes", false, "Skip the confirmation prompt")

	wifTrustPolicyCmd.AddCommand(
		wifTrustPolicyListCmd,
		wifTrustPolicyGetCmd,
		wifTrustPolicyCreateCmd,
		wifTrustPolicyUpdateCmd,
		wifTrustPolicyDeleteCmd,
	)
	wifCmd.AddCommand(wifTrustPolicyCmd)
	rootCmd.AddCommand(wifCmd)
}
