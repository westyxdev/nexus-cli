package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/auth"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
)

const (
	whoamiAuthModeProfile = "profile"
	whoamiAuthModeToken   = "token"

	whoamiSourceActive  = "active"
	whoamiSourceDefault = "default"
	whoamiSourceNone    = "none"

	whoamiSessionValid           = "valid"
	whoamiSessionActive          = "active"
	whoamiSessionExpired         = "expired"
	whoamiSessionUnauthenticated = "unauthenticated"

	whoamiFormatTable = "table"
	whoamiFormatJSON  = "json"
	whoamiFormatPlain = "plain"

	whoamiEmptyCell = "-"
	whoamiNoneLabel = "(none)"
)

// WhoamiInfo is the structured, secret-free output of `westyx whoami`.
type WhoamiInfo struct {
	AuthMode       string        `json:"auth_mode"`
	Profile        string        `json:"profile"`
	ProfileSource  string        `json:"profile_source"`
	Endpoint       string        `json:"endpoint"`
	EndpointSource string        `json:"endpoint_source"`
	User           WhoamiUser    `json:"user"`
	Session        WhoamiSession `json:"session"`
	Context        WhoamiContext `json:"context"`
}

// WhoamiUser holds non-sensitive identity metadata for the active session.
type WhoamiUser struct {
	Email   string `json:"email,omitempty"`
	Subject string `json:"subject,omitempty"`
}

// WhoamiSession describes local session validity without exposing credentials.
type WhoamiSession struct {
	Status      string `json:"status"`
	ExpiresAt   string `json:"expires_at,omitempty"`
	ExpiresIn   string `json:"expires_in,omitempty"`
	Refreshable bool   `json:"refreshable,omitempty"`
}

// WhoamiContext holds the resolved tenant, project, and environment with their sources.
type WhoamiContext struct {
	Tenant      WhoamiContextValue `json:"tenant"`
	Project     WhoamiContextValue `json:"project"`
	Environment WhoamiContextValue `json:"environment"`
}

// WhoamiContextValue pairs a resolved context value with the configuration tier it came from.
type WhoamiContextValue struct {
	Value  string `json:"value,omitempty"`
	Name   string `json:"name,omitempty"`
	Source string `json:"source"`
}

// WhoamiOptions configures RunWhoami.
type WhoamiOptions struct {
	Cmd          *cobra.Command
	ConfigDir    string
	CWD          string
	ProfileFlag  string
	EndpointFlag string
	TenantFlag   string
	ProjectFlag  string
	EnvFlag      string
	Format       string
	Quiet        bool
	Now          time.Time
	Out          io.Writer
	ErrOut       io.Writer
}

var whoamiCmd = &cobra.Command{
	Use:   "whoami",
	Short: "Show active profile, endpoint, user, context, and session status",
	Args:  noArgs("westyx whoami takes no arguments"),
	RunE: func(cmd *cobra.Command, _ []string) error {
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		cwd, _ := os.Getwd()
		format, _ := cmd.Flags().GetString("format")
		quiet, _ := cmd.Flags().GetBool("quiet")

		return RunWhoami(WhoamiOptions{
			Cmd:       cmd,
			ConfigDir: filepath.Join(base, "westyx"),
			CWD:       cwd,
			Format:    format,
			Quiet:     quiet,
			Out:       cmd.OutOrStdout(),
			ErrOut:    cmd.ErrOrStderr(),
		})
	},
}

func init() {
	whoamiCmd.Flags().String("env", "", "Override active environment for this command")
	rootCmd.AddCommand(whoamiCmd)
}

// RunWhoami resolves and renders the active CLI identity, context, and session state.
func RunWhoami(opts WhoamiOptions) error {
	format := opts.Format
	if format == "" {
		format = whoamiFormatTable
	}
	if format != whoamiFormatTable && format != whoamiFormatJSON && format != whoamiFormatPlain {
		return clierror.ErrUsage(fmt.Sprintf("unknown format %q: must be table, json, or plain", format))
	}

	info, err := ResolveWhoami(opts)
	if err != nil {
		return err
	}

	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	errOut := opts.ErrOut
	if errOut == nil {
		errOut = os.Stderr
	}
	switch format {
	case whoamiFormatJSON:
		return json.NewEncoder(out).Encode(info)
	case whoamiFormatPlain:
		return renderWhoamiPlain(out, info)
	default:
		return renderWhoamiTable(out, errOut, info, opts.Quiet)
	}
}

// ResolveWhoami gathers local profile, endpoint, identity, session, and context
// state using the shared CLI precedence resolvers without making network calls.
func ResolveWhoami(opts WhoamiOptions) (WhoamiInfo, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	cmd := whoamiCommandForOptions(opts)
	profileName, profileSource, store, err := resolveWhoamiProfile(cmd, opts.ConfigDir)
	if err != nil {
		return WhoamiInfo{}, err
	}

	var cfg *config.Config
	if store != nil {
		cfg, err = store.Load()
		if err != nil {
			return WhoamiInfo{}, err
		}
	}

	rawEndpoint, epSource := resolveEndpointOverrideWithSource(cmd, store)
	epURL := endpoint.ResolveAPIBase(rawEndpoint)
	epSourceLabel := string(epSource)
	if epSource == envSourceNone {
		epSourceLabel = whoamiSourceDefault
	}

	tenant, project := resolveContextWithSource(cmd, store, opts.CWD)
	envVal, envSource := resolveEnvironment(cmd, store, opts.CWD)
	ctxVal := WhoamiContext{
		Tenant:      toWhoamiContextValue(tenant),
		Project:     toWhoamiContextValue(project),
		Environment: WhoamiContextValue{Value: envVal, Source: normalizeContextSource(envSource)},
	}

	token := os.Getenv("WESTYX_TOKEN")
	authMode := whoamiAuthModeProfile
	var user WhoamiUser
	var session WhoamiSession
	if token != "" {
		authMode = whoamiAuthModeToken
		user, session = resolveWhoamiTokenAuth(token, now)
	} else {
		user, session = resolveWhoamiProfileAuth(cfg, now)
	}

	return WhoamiInfo{
		AuthMode:       authMode,
		Profile:        profileName,
		ProfileSource:  profileSource,
		Endpoint:       epURL,
		EndpointSource: epSourceLabel,
		User:           user,
		Session:        session,
		Context:        ctxVal,
	}, nil
}

// whoamiCommandForOptions returns opts.Cmd when provided by Cobra, or builds a
// lightweight synthetic command carrying any explicit flag overrides from tests.
func whoamiCommandForOptions(opts WhoamiOptions) *cobra.Command {
	if opts.Cmd != nil {
		return opts.Cmd
	}
	cmd := &cobra.Command{Use: "whoami"}
	cmd.Flags().String("profile", opts.ProfileFlag, "")
	cmd.Flags().String("endpoint", opts.EndpointFlag, "")
	cmd.Flags().String("tenant", opts.TenantFlag, "")
	cmd.Flags().String("project", opts.ProjectFlag, "")
	cmd.Flags().String("env", opts.EnvFlag, "")
	return cmd
}

func resolveWhoamiProfile(cmd *cobra.Command, configDir string) (string, string, *config.Store, error) {
	explicit, explicitSource, err := resolveProfileWithSource(cmd)
	if err != nil {
		return "", "", nil, err
	}

	var store *config.Store
	if configDir != "" {
		store, err = config.OpenAtProfile(configDir, explicit)
		if err != nil {
			return "", "", nil, err
		}
	}

	if explicit != "" {
		return explicit, string(explicitSource), store, nil
	}
	if store != nil {
		active, err := store.ActiveProfile()
		if err != nil {
			return "", "", nil, err
		}
		if active != "" {
			return active, whoamiSourceActive, store, nil
		}
	}
	return config.DefaultProfile, whoamiSourceDefault, store, nil
}

func toWhoamiContextValue(v resolvedContextValue) WhoamiContextValue {
	return WhoamiContextValue{
		Value:  v.Value,
		Name:   v.Name,
		Source: normalizeContextSource(v.Source),
	}
}

func normalizeContextSource(s environmentSource) string {
	if s == envSourceNone {
		return whoamiSourceNone
	}
	return string(s)
}

func resolveWhoamiTokenAuth(token string, now time.Time) (WhoamiUser, WhoamiSession) {
	claims, ok := auth.ParseJWTClaims(token)
	if !ok {
		return WhoamiUser{}, WhoamiSession{Status: whoamiSessionActive}
	}
	user := WhoamiUser{
		Email:   claims.Email,
		Subject: claims.Subject,
	}
	if user.Email == "" && strings.Contains(claims.PreferredUsername, "@") {
		user.Email = claims.PreferredUsername
	}
	if claims.ExpiresAt.IsZero() {
		return user, WhoamiSession{Status: whoamiSessionActive}
	}
	return user, buildSessionStatus(claims.ExpiresAt, now, false)
}

func resolveWhoamiProfileAuth(cfg *config.Config, now time.Time) (WhoamiUser, WhoamiSession) {
	if cfg == nil || (cfg.Auth.AccessToken == "" && cfg.Auth.RefreshToken == "") {
		return WhoamiUser{}, WhoamiSession{Status: whoamiSessionUnauthenticated}
	}

	user := WhoamiUser{Email: cfg.Auth.UserEmail}
	if claims, ok := auth.ParseJWTClaims(cfg.Auth.AccessToken); ok {
		if user.Email == "" {
			user.Email = claims.Email
		}
		user.Subject = claims.Subject
	}

	hasRefresh := cfg.Auth.RefreshToken != ""
	if cfg.Auth.AccessToken == "" {
		return user, WhoamiSession{
			Status:      whoamiSessionExpired,
			Refreshable: hasRefresh,
		}
	}
	return user, buildSessionStatus(cfg.Auth.ExpiresAt, now, hasRefresh)
}

func buildSessionStatus(expiresAt, now time.Time, refreshable bool) WhoamiSession {
	if expiresAt.IsZero() {
		return WhoamiSession{
			Status:      whoamiSessionExpired,
			Refreshable: refreshable,
		}
	}
	ts := expiresAt.UTC().Format(time.RFC3339)
	if !expiresAt.After(now) {
		return WhoamiSession{
			Status:      whoamiSessionExpired,
			ExpiresAt:   ts,
			Refreshable: refreshable,
		}
	}
	return WhoamiSession{
		Status:      whoamiSessionValid,
		ExpiresAt:   ts,
		ExpiresIn:   formatExpiry(expiresAt, now),
		Refreshable: refreshable,
	}
}

func renderWhoamiTable(out, errOut io.Writer, info WhoamiInfo, quiet bool) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "FIELD\tVALUE\tSOURCE")
	fmt.Fprintf(tw, "Auth mode\t%s\t%s\n", formatAuthModeLabel(info.AuthMode), formatAuthModeSource(info.AuthMode))
	fmt.Fprintf(tw, "Profile\t%s\t%s\n", formatProfileValue(info), formatSourceCell(info.ProfileSource))
	fmt.Fprintf(tw, "Endpoint\t%s\t%s\n", info.Endpoint, formatSourceCell(info.EndpointSource))
	fmt.Fprintf(tw, "User\t%s\t%s\n", formatUserValue(info), formatUserSource(info))
	fmt.Fprintf(tw, "Session\t%s\t%s\n", formatSessionValue(info), whoamiEmptyCell)
	fmt.Fprintf(tw, "Tenant\t%s\t%s\n", formatContextValue(info.Context.Tenant), formatSourceCell(info.Context.Tenant.Source))
	fmt.Fprintf(tw, "Project\t%s\t%s\n", formatContextValue(info.Context.Project), formatSourceCell(info.Context.Project.Source))
	fmt.Fprintf(tw, "Environment\t%s\t%s\n", formatContextValue(info.Context.Environment), formatSourceCell(info.Context.Environment.Source))
	if err := tw.Flush(); err != nil {
		return err
	}

	if !quiet {
		if hint := whoamiHint(info); hint != "" {
			fmt.Fprintln(errOut, hint)
		}
	}
	return nil
}

func formatAuthModeLabel(mode string) string {
	if mode == whoamiAuthModeToken {
		return "WESTYX_TOKEN"
	}
	return whoamiAuthModeProfile
}

func formatAuthModeSource(mode string) string {
	if mode == whoamiAuthModeToken {
		return string(envSourceEnvVar)
	}
	return whoamiEmptyCell
}

func formatProfileValue(info WhoamiInfo) string {
	if info.AuthMode == whoamiAuthModeToken {
		return fmt.Sprintf("%s (tokens bypassed by WESTYX_TOKEN)", info.Profile)
	}
	return info.Profile
}

func formatUserValue(info WhoamiInfo) string {
	if info.User.Email != "" {
		return info.User.Email
	}
	if info.User.Subject != "" {
		return info.User.Subject
	}
	if info.AuthMode == whoamiAuthModeToken {
		return "(opaque token)"
	}
	return "(not logged in)"
}

func formatUserSource(info WhoamiInfo) string {
	if info.AuthMode == whoamiAuthModeToken {
		return whoamiAuthModeToken
	}
	if info.Session.Status == whoamiSessionUnauthenticated {
		return whoamiEmptyCell
	}
	return "session"
}

func formatSessionValue(info WhoamiInfo) string {
	switch info.Session.Status {
	case whoamiSessionValid:
		return fmt.Sprintf("✓ valid (expires %s, %s)", info.Session.ExpiresIn, info.Session.ExpiresAt)
	case whoamiSessionActive:
		return "✓ active (WESTYX_TOKEN)"
	case whoamiSessionExpired:
		return formatExpiredSession(info.Session)
	default:
		return "✗ unauthenticated"
	}
}

func formatExpiredSession(s WhoamiSession) string {
	if s.Refreshable {
		if s.ExpiresAt != "" {
			return fmt.Sprintf("⚠ expired (%s; refresh token stored)", s.ExpiresAt)
		}
		return "⚠ expired (refresh token stored)"
	}
	if s.ExpiresAt != "" {
		return fmt.Sprintf("✗ expired (%s)", s.ExpiresAt)
	}
	return "✗ expired"
}

func formatContextValue(cv WhoamiContextValue) string {
	if cv.Value == "" {
		return whoamiNoneLabel
	}
	if cv.Name != "" && cv.Name != cv.Value {
		return fmt.Sprintf("%s (%s)", cv.Name, cv.Value)
	}
	return cv.Value
}

func formatSourceCell(source string) string {
	if source == "" || source == whoamiSourceNone {
		return whoamiEmptyCell
	}
	return source
}

func whoamiHint(info WhoamiInfo) string {
	if info.AuthMode == whoamiAuthModeToken {
		if info.Session.Status == whoamiSessionExpired {
			return "WESTYX_TOKEN appears expired. Provision a new token."
		}
		return ""
	}
	if info.Session.Status == whoamiSessionUnauthenticated {
		return "Run 'westyx login' to authenticate."
	}
	if info.Session.Status == whoamiSessionExpired && !info.Session.Refreshable {
		return "Run 'westyx login' to re-authenticate."
	}
	return ""
}

func renderWhoamiPlain(out io.Writer, info WhoamiInfo) error {
	rows := [][2]string{
		{"auth_mode", info.AuthMode},
		{"profile", info.Profile},
		{"profile_source", info.ProfileSource},
		{"endpoint", info.Endpoint},
		{"endpoint_source", info.EndpointSource},
		{"user_email", info.User.Email},
		{"user_subject", info.User.Subject},
		{"session_status", info.Session.Status},
		{"session_expires_at", info.Session.ExpiresAt},
		{"session_expires_in", info.Session.ExpiresIn},
		{"session_refreshable", strconv.FormatBool(info.Session.Refreshable)},
		{"tenant", info.Context.Tenant.Value},
		{"tenant_name", info.Context.Tenant.Name},
		{"tenant_source", info.Context.Tenant.Source},
		{"project", info.Context.Project.Value},
		{"project_name", info.Context.Project.Name},
		{"project_source", info.Context.Project.Source},
		{"environment", info.Context.Environment.Value},
		{"environment_source", info.Context.Environment.Source},
	}
	for _, r := range rows {
		fmt.Fprintf(out, "%s\t%s\n", r[0], r[1])
	}
	return nil
}
