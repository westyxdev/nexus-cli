package cmd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
)

func clearWhoamiEnv(t *testing.T) {
	t.Helper()
	t.Setenv("WESTYX_TOKEN", "")
	t.Setenv("WESTYX_PROFILE", "")
	t.Setenv("WESTYX_ENDPOINT", "")
	t.Setenv("WESTYX_TENANT", "")
	t.Setenv("WESTYX_PROJECT", "")
	t.Setenv("WESTYX_ENV", "")
}

func makeTestJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	payloadBytes, err := json.Marshal(claims)
	require.NoError(t, err)
	payload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	sig := base64.RawURLEncoding.EncodeToString([]byte("test-signature-secret-bytes"))
	return header + "." + payload + "." + sig
}

func seedWhoamiConfig(t *testing.T, dir, profile string, cfg *config.Config) {
	t.Helper()
	store, err := config.OpenAtProfile(dir, profile)
	require.NoError(t, err)
	require.NoError(t, store.Save(cfg))
}

func TestRunWhoami_Formats(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	expires := now.Add(25*time.Minute + 10*time.Second)
	accessTok := makeTestJWT(t, map[string]any{
		"email": "alice@example.com",
		"sub":   "user-sub-42",
		"exp":   expires.Unix(),
	})
	refreshTok := "super-secret-refresh-token-value"

	dir := filepath.Join(t.TempDir(), "westyx")
	seedWhoamiConfig(t, dir, "work", &config.Config{
		Auth: config.AuthConfig{
			AccessToken:  accessTok,
			RefreshToken: refreshTok,
			ExpiresAt:    expires,
			UserEmail:    "alice@example.com",
		},
		Context: config.ContextConfig{
			Tenant:      config.NamedRef{ID: "t-123", Name: "Acme"},
			Project:     config.NamedRef{ID: "p-456", Name: "Billing"},
			Environment: "staging",
		},
		Endpoint: "https://api.corp.westyx.dev",
	})

	clearWhoamiEnv(t)

	t.Run("table", func(t *testing.T) {
		var out, errOut bytes.Buffer
		err := RunWhoami(WhoamiOptions{
			ConfigDir: dir,
			Format:    "table",
			Now:       now,
			Out:       &out,
			ErrOut:    &errOut,
		})
		require.NoError(t, err)
		got := out.String()
		assert.Contains(t, got, "FIELD")
		assert.Contains(t, got, "work")
		assert.Contains(t, got, "https://api.corp.westyx.dev")
		assert.Contains(t, got, "alice@example.com")
		assert.Contains(t, got, "✓ valid")
		assert.Contains(t, got, "in 25m 10s")
		assert.Contains(t, got, "Acme (t-123)")
		assert.Contains(t, got, "Billing (p-456)")
		assert.Contains(t, got, "staging")
		assert.Empty(t, errOut.String())
		assert.NotContains(t, got, accessTok)
		assert.NotContains(t, got, refreshTok)
	})

	t.Run("json", func(t *testing.T) {
		var out, errOut bytes.Buffer
		err := RunWhoami(WhoamiOptions{
			ConfigDir: dir,
			Format:    "json",
			Now:       now,
			Out:       &out,
			ErrOut:    &errOut,
		})
		require.NoError(t, err)
		raw := out.String()
		assert.Empty(t, errOut.String())
		assert.NotContains(t, raw, accessTok)
		assert.NotContains(t, raw, refreshTok)

		var info WhoamiInfo
		require.NoError(t, json.Unmarshal(out.Bytes(), &info))
		assert.Equal(t, whoamiAuthModeProfile, info.AuthMode)
		assert.Equal(t, "work", info.Profile)
		assert.Equal(t, whoamiSourceActive, info.ProfileSource)
		assert.Equal(t, "https://api.corp.westyx.dev", info.Endpoint)
		assert.Equal(t, string(envSourceGlobal), info.EndpointSource)
		assert.Equal(t, "alice@example.com", info.User.Email)
		assert.Equal(t, "user-sub-42", info.User.Subject)
		assert.Equal(t, whoamiSessionValid, info.Session.Status)
		assert.Equal(t, "2026-12-21T12:25:10Z", info.Session.ExpiresAt)
		assert.Equal(t, "in 25m 10s", info.Session.ExpiresIn)
		assert.True(t, info.Session.Refreshable)
		assert.Equal(t, WhoamiContextValue{Value: "t-123", Name: "Acme", Source: string(envSourceGlobal)}, info.Context.Tenant)
		assert.Equal(t, WhoamiContextValue{Value: "p-456", Name: "Billing", Source: string(envSourceGlobal)}, info.Context.Project)
		assert.Equal(t, WhoamiContextValue{Value: "staging", Source: string(envSourceGlobal)}, info.Context.Environment)
	})

	t.Run("plain", func(t *testing.T) {
		var out, errOut bytes.Buffer
		err := RunWhoami(WhoamiOptions{
			ConfigDir: dir,
			Format:    "plain",
			Now:       now,
			Out:       &out,
			ErrOut:    &errOut,
		})
		require.NoError(t, err)
		got := out.String()
		assert.Empty(t, errOut.String())
		assert.Contains(t, got, "auth_mode\tprofile\n")
		assert.Contains(t, got, "profile\twork\n")
		assert.Contains(t, got, "endpoint\thttps://api.corp.westyx.dev\n")
		assert.Contains(t, got, "user_email\talice@example.com\n")
		assert.Contains(t, got, "user_subject\tuser-sub-42\n")
		assert.Contains(t, got, "session_status\tvalid\n")
		assert.Contains(t, got, "session_expires_in\tin 25m 10s\n")
		assert.Contains(t, got, "session_refreshable\ttrue\n")
		assert.Contains(t, got, "tenant\tt-123\n")
		assert.Contains(t, got, "project\tp-456\n")
		assert.Contains(t, got, "environment\tstaging\n")
		assert.NotContains(t, got, accessTok)
		assert.NotContains(t, got, refreshTok)
	})

	t.Run("invalid format returns usage error", func(t *testing.T) {
		var out, errOut bytes.Buffer
		err := RunWhoami(WhoamiOptions{
			ConfigDir: dir,
			Format:    "yaml",
			Now:       now,
			Out:       &out,
			ErrOut:    &errOut,
		})
		require.Error(t, err)
		assert.Equal(t, 2, clierror.ExitCode(err))
		assert.Empty(t, out.String())
	})
}

func TestResolveWhoami_ContextPrecedence(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "westyx")
	seedWhoamiConfig(t, dir, "default", &config.Config{
		Auth: config.AuthConfig{
			AccessToken: "tok",
			ExpiresAt:   now.Add(time.Hour),
			UserEmail:   "dev@example.com",
		},
		Context: config.ContextConfig{
			Tenant:      config.NamedRef{ID: "t-global", Name: "GlobalTenant"},
			Project:     config.NamedRef{ID: "p-global", Name: "GlobalProject"},
			Environment: "dev",
		},
	})

	wsDir := t.TempDir()
	writeWorkspaceConfig(t, wsDir, "workspace {\n  tenant = \"t-ws\"\n  project = \"p-ws\"\n  environment = \"staging\"\n}\n")

	t.Run("workspace overrides global", func(t *testing.T) {
		clearWhoamiEnv(t)

		info, err := ResolveWhoami(WhoamiOptions{ConfigDir: dir, CWD: wsDir, Now: now})
		require.NoError(t, err)
		assert.Equal(t, WhoamiContextValue{Value: "t-ws", Source: string(envSourceWorkspace)}, info.Context.Tenant)
		assert.Equal(t, WhoamiContextValue{Value: "p-ws", Source: string(envSourceWorkspace)}, info.Context.Project)
		assert.Equal(t, WhoamiContextValue{Value: "staging", Source: string(envSourceWorkspace)}, info.Context.Environment)
	})

	t.Run("env vars override workspace and do not leak workspace project on tenant override", func(t *testing.T) {
		clearWhoamiEnv(t)
		t.Setenv("WESTYX_TENANT", "t-env")
		t.Setenv("WESTYX_ENV", "prod")

		info, err := ResolveWhoami(WhoamiOptions{ConfigDir: dir, CWD: wsDir, Now: now})
		require.NoError(t, err)
		assert.Equal(t, WhoamiContextValue{Value: "t-env", Source: string(envSourceEnvVar)}, info.Context.Tenant)
		assert.Equal(t, WhoamiContextValue{Source: whoamiSourceNone}, info.Context.Project)
		assert.Equal(t, WhoamiContextValue{Value: "prod", Source: string(envSourceEnvVar)}, info.Context.Environment)
	})

	t.Run("flags win over env vars and workspace", func(t *testing.T) {
		clearWhoamiEnv(t)
		t.Setenv("WESTYX_TENANT", "t-env")
		t.Setenv("WESTYX_PROJECT", "p-env")
		t.Setenv("WESTYX_ENV", "staging")
		t.Setenv("WESTYX_ENDPOINT", "https://env.westyx.dev")

		info, err := ResolveWhoami(WhoamiOptions{
			ConfigDir:    dir,
			CWD:          wsDir,
			TenantFlag:   "t-flag",
			ProjectFlag:  "p-flag",
			EnvFlag:      "prod",
			EndpointFlag: "https://flag.westyx.dev/",
			Now:          now,
		})
		require.NoError(t, err)
		assert.Equal(t, "https://flag.westyx.dev", info.Endpoint)
		assert.Equal(t, string(envSourceFlag), info.EndpointSource)
		assert.Equal(t, WhoamiContextValue{Value: "t-flag", Source: string(envSourceFlag)}, info.Context.Tenant)
		assert.Equal(t, WhoamiContextValue{Value: "p-flag", Source: string(envSourceFlag)}, info.Context.Project)
		assert.Equal(t, WhoamiContextValue{Value: "prod", Source: string(envSourceFlag)}, info.Context.Environment)
	})

	t.Run("project flag alone keeps workspace tenant", func(t *testing.T) {
		clearWhoamiEnv(t)

		info, err := ResolveWhoami(WhoamiOptions{
			ConfigDir:   dir,
			CWD:         wsDir,
			ProjectFlag: "p-override",
			Now:         now,
		})
		require.NoError(t, err)
		assert.Equal(t, WhoamiContextValue{Value: "t-ws", Source: string(envSourceWorkspace)}, info.Context.Tenant)
		assert.Equal(t, WhoamiContextValue{Value: "p-override", Source: string(envSourceFlag)}, info.Context.Project)
	})
}

func TestRunWhoami_WestyxTokenMode(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "westyx")
	seedWhoamiConfig(t, dir, "corp", &config.Config{
		Auth: config.AuthConfig{
			AccessToken: "stored-access-token",
			ExpiresAt:   now.Add(time.Hour),
			UserEmail:   "local-dev@example.com",
		},
		Context: config.ContextConfig{
			Tenant:      config.NamedRef{ID: "t-global", Name: "LocalTenant"},
			Project:     config.NamedRef{ID: "p-global", Name: "LocalProject"},
			Environment: "dev",
		},
		Endpoint: "https://api.corp.westyx.dev",
	})

	t.Run("valid JWT token skips global context, surfaces profile for endpoint, and hides secret", func(t *testing.T) {
		clearWhoamiEnv(t)
		ciTok := makeTestJWT(t, map[string]any{
			"email": "ci-bot@example.com",
			"sub":   "svc-ci-1",
			"exp":   float64(now.Add(45*time.Minute).Unix()) + 0.5,
		})
		t.Setenv("WESTYX_TOKEN", ciTok)
		t.Setenv("WESTYX_TENANT", "t-ci")

		var out, errOut bytes.Buffer
		err := RunWhoami(WhoamiOptions{ConfigDir: dir, Format: "json", Now: now, Out: &out, ErrOut: &errOut})
		require.NoError(t, err)
		assert.NotContains(t, out.String(), ciTok)
		assert.NotContains(t, out.String(), "stored-access-token")

		var info WhoamiInfo
		require.NoError(t, json.Unmarshal(out.Bytes(), &info))
		assert.Equal(t, whoamiAuthModeToken, info.AuthMode)
		assert.Equal(t, "corp", info.Profile)
		assert.Equal(t, whoamiSourceActive, info.ProfileSource)
		assert.Equal(t, "https://api.corp.westyx.dev", info.Endpoint)
		assert.Equal(t, string(envSourceGlobal), info.EndpointSource)
		assert.Equal(t, "ci-bot@example.com", info.User.Email)
		assert.Equal(t, "svc-ci-1", info.User.Subject)
		assert.Equal(t, whoamiSessionValid, info.Session.Status)
		assert.Equal(t, WhoamiContextValue{Value: "t-ci", Source: string(envSourceEnvVar)}, info.Context.Tenant)
		assert.Equal(t, WhoamiContextValue{Source: whoamiSourceNone}, info.Context.Project)
		assert.Equal(t, WhoamiContextValue{Source: whoamiSourceNone}, info.Context.Environment)
	})

	t.Run("opaque token reports active without leaking token", func(t *testing.T) {
		clearWhoamiEnv(t)
		opaqueTok := "wx_live_secret_opaque_token_123456"
		t.Setenv("WESTYX_TOKEN", opaqueTok)

		var tableOut, errOut bytes.Buffer
		err := RunWhoami(WhoamiOptions{ConfigDir: dir, Format: "table", Now: now, Out: &tableOut, ErrOut: &errOut})
		require.NoError(t, err)
		got := tableOut.String()
		assert.Contains(t, got, "WESTYX_TOKEN")
		assert.Contains(t, got, "corp (tokens bypassed by WESTYX_TOKEN)")
		assert.Contains(t, got, "(opaque token)")
		assert.Contains(t, got, "✓ active (WESTYX_TOKEN)")
		assert.Empty(t, errOut.String())
		assert.NotContains(t, got, opaqueTok)
		assert.NotContains(t, got, "LocalTenant")
	})

	t.Run("expired JWT token reports expired and writes hint to stderr", func(t *testing.T) {
		clearWhoamiEnv(t)
		expiredTok := makeTestJWT(t, map[string]any{
			"sub": "svc-expired",
			"exp": now.Add(-10 * time.Minute).Unix(),
		})
		t.Setenv("WESTYX_TOKEN", expiredTok)

		var out, errOut bytes.Buffer
		err := RunWhoami(WhoamiOptions{ConfigDir: dir, Format: "table", Now: now, Out: &out, ErrOut: &errOut})
		require.NoError(t, err)
		assert.Contains(t, out.String(), "svc-expired")
		assert.Contains(t, out.String(), "✗ expired")
		assert.NotContains(t, out.String(), "WESTYX_TOKEN appears expired")
		assert.Contains(t, errOut.String(), "WESTYX_TOKEN appears expired")
		assert.NotContains(t, out.String(), expiredTok)
		assert.NotContains(t, errOut.String(), expiredTok)
	})
}

func TestRunWhoami_SessionStatesAndQuiet(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	clearWhoamiEnv(t)

	t.Run("unauthenticated writes login hint to stderr unless quiet", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "westyx")

		var normalOut, normalErr bytes.Buffer
		require.NoError(t, RunWhoami(WhoamiOptions{ConfigDir: dir, Format: "table", Now: now, Out: &normalOut, ErrOut: &normalErr}))
		assert.Contains(t, normalOut.String(), "✗ unauthenticated")
		assert.NotContains(t, normalOut.String(), "Run 'westyx login'")
		assert.Contains(t, normalErr.String(), "Run 'westyx login' to authenticate.")

		var quietOut, quietErr bytes.Buffer
		require.NoError(t, RunWhoami(WhoamiOptions{ConfigDir: dir, Format: "table", Quiet: true, Now: now, Out: &quietOut, ErrOut: &quietErr}))
		assert.Contains(t, quietOut.String(), "✗ unauthenticated")
		assert.Empty(t, quietErr.String())
	})

	t.Run("expired with refresh token marks refreshable", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "westyx")
		seedWhoamiConfig(t, dir, "default", &config.Config{
			Auth: config.AuthConfig{
				AccessToken:  "old-access",
				RefreshToken: "offline-refresh",
				ExpiresAt:    now.Add(-5 * time.Minute),
				UserEmail:    "bob@example.com",
			},
		})

		var out, errOut bytes.Buffer
		require.NoError(t, RunWhoami(WhoamiOptions{ConfigDir: dir, Format: "table", Now: now, Out: &out, ErrOut: &errOut}))
		got := out.String()
		assert.Contains(t, got, "⚠ expired")
		assert.Contains(t, got, "refresh token stored")
		assert.Empty(t, errOut.String())
		assert.NotContains(t, got, "old-access")
		assert.NotContains(t, got, "offline-refresh")
	})

	t.Run("expired without refresh token writes re-auth hint to stderr unless quiet", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "westyx")
		seedWhoamiConfig(t, dir, "default", &config.Config{
			Auth: config.AuthConfig{
				AccessToken: "old-access",
				ExpiresAt:   now.Add(-5 * time.Minute),
				UserEmail:   "bob@example.com",
			},
		})

		var normalOut, normalErr bytes.Buffer
		require.NoError(t, RunWhoami(WhoamiOptions{ConfigDir: dir, Format: "table", Now: now, Out: &normalOut, ErrOut: &normalErr}))
		assert.Contains(t, normalOut.String(), "✗ expired")
		assert.Contains(t, normalErr.String(), "Run 'westyx login' to re-authenticate.")

		var quietOut, quietErr bytes.Buffer
		require.NoError(t, RunWhoami(WhoamiOptions{ConfigDir: dir, Format: "table", Quiet: true, Now: now, Out: &quietOut, ErrOut: &quietErr}))
		assert.Contains(t, quietOut.String(), "✗ expired")
		assert.Empty(t, quietErr.String())
	})

	t.Run("invalid profile flag returns usage error", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "westyx")
		var out, errOut bytes.Buffer
		err := RunWhoami(WhoamiOptions{ConfigDir: dir, ProfileFlag: "bad profile!", Now: now, Out: &out, ErrOut: &errOut})
		require.Error(t, err)
		assert.Equal(t, 2, clierror.ExitCode(err))
	})

	t.Run("cobra command rejects positional arguments", func(t *testing.T) {
		err := whoamiCmd.Args(whoamiCmd, []string{"unexpected"})
		require.Error(t, err)
		assert.Equal(t, 2, clierror.ExitCode(err))
		assert.True(t, strings.Contains(err.Error(), "unexpected"))
	})
}
