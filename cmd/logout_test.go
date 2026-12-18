package cmd_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

func logoutConfigDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "westyx")
}

func saveConfig(t *testing.T, dir string, cfg *config.Config) {
	t.Helper()
	s, _ := config.OpenAt(dir)
	if err := s.Save(cfg); err != nil {
		t.Fatalf("saveConfig: %v", err)
	}
}

func loadConfig(t *testing.T, dir string) *config.Config {
	t.Helper()
	s, _ := config.OpenAt(dir)
	cfg, err := s.Load()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	return cfg
}

func TestLogout_IdempotentWhenNoConfigFile(t *testing.T) {
	dir := logoutConfigDir(t) // fresh temp dir, no config.json
	var out bytes.Buffer
	if err := cmd.RunLogout(context.Background(), dir, &out, false, nil); err != nil {
		t.Fatalf("RunLogout on missing file: %v", err)
	}
	if !strings.Contains(out.String(), "Logged out") {
		t.Errorf("expected success message, got: %q", out.String())
	}
}

func TestLogout_IdempotentWhenAuthAlreadyEmpty(t *testing.T) {
	dir := logoutConfigDir(t)
	saveConfig(t, dir, &config.Config{
		Context: config.ContextConfig{
			Tenant: config.NamedRef{ID: "t-1", Name: "Acme"},
		},
	})
	var out bytes.Buffer
	if err := cmd.RunLogout(context.Background(), dir, &out, false, nil); err != nil {
		t.Fatalf("RunLogout with empty auth: %v", err)
	}
	if !strings.Contains(out.String(), "Logged out") {
		t.Errorf("expected success message, got: %q", out.String())
	}
	// Logged out means no account state at all, whether or not a login was held.
	cfg := loadConfig(t, dir)
	if cfg.Context.Tenant.ID != "" {
		t.Errorf("context survived logout: %+v", cfg.Context)
	}
}

func TestLogout_WESTYXTokenSetReturnsErrUsage(t *testing.T) {
	t.Setenv("WESTYX_TOKEN", "some-token")
	err := cmd.RunLogout(context.Background(), logoutConfigDir(t), &bytes.Buffer{}, false, nil)
	if err == nil {
		t.Fatal("expected error when WESTYX_TOKEN is set, got nil")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Errorf("expected ErrUsage (code 2), got: %v", err)
	}
}

func TestLogout_QuietSuppressesSuccessLine(t *testing.T) {
	dir := logoutConfigDir(t)
	saveConfig(t, dir, &config.Config{
		Auth: config.AuthConfig{AccessToken: "tok"},
	})
	var out bytes.Buffer
	if err := cmd.RunLogout(context.Background(), dir, &out, true, nil); err != nil {
		t.Fatalf("RunLogout quiet: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("expected no output with --quiet, got: %q", out.String())
	}
}

func TestLogout_ClearsAuthAndContextPreservesEndpoint(t *testing.T) {
	dir := logoutConfigDir(t)
	saveConfig(t, dir, &config.Config{
		Auth: config.AuthConfig{
			AccessToken:  "access-tok",
			RefreshToken: "refresh-tok",
			ExpiresAt:    time.Now().Add(time.Hour),
			UserEmail:    "user@example.com",
		},
		Context: config.ContextConfig{
			Tenant:  config.NamedRef{ID: "t-1", Name: "Acme"},
			Project: config.NamedRef{ID: "p-1", Name: "backend"},
		},
		Endpoint: "https://custom.api.com",
	})

	if err := cmd.RunLogout(context.Background(), dir, &bytes.Buffer{}, false, nil); err != nil {
		t.Fatalf("RunLogout error: %v", err)
	}

	cfg := loadConfig(t, dir)
	if cfg.Auth.AccessToken != "" || cfg.Auth.RefreshToken != "" || cfg.Auth.UserEmail != "" {
		t.Errorf("auth not cleared: %+v", cfg.Auth)
	}
	// The context belongs to the account: the next login may be another one.
	if cfg.Context.Tenant.ID != "" || cfg.Context.Project.ID != "" {
		t.Errorf("context survived logout: %+v", cfg.Context)
	}
	if cfg.Endpoint != "https://custom.api.com" {
		t.Errorf("endpoint should be unchanged: %q", cfg.Endpoint)
	}
}

func seedLoggedIn(t *testing.T, dir string) {
	t.Helper()
	store, err := config.OpenAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{}
	cfg.Auth.AccessToken, cfg.Auth.RefreshToken = "access", "offline-refresh"
	cfg.Context.Tenant = config.NamedRef{ID: "t-1", Name: "Westyx Kft."}
	cfg.Context.Project = config.NamedRef{ID: "p-1", Name: "example.com"}
	cfg.Context.Environment = "develop"
	if err := store.Save(&cfg); err != nil {
		t.Fatal(err)
	}
	if err := devcreds.Save(dir, []devcreds.Entry{{ServiceName: "website", Endpoint: "https://x.westyx.dev", Token: "live"}}); err != nil {
		t.Fatal(err)
	}
}

// Switching accounts is logout then login, so nothing of the previous account
// may survive it: not the login, not its context, not its Developer WIF sessions.
func TestRunLogout_LeavesNothingOfTheAccountBehind(t *testing.T) {
	dir := logoutConfigDir(t)
	seedLoggedIn(t, dir)
	var revoked string
	revoke := func(_ context.Context, tok string) error { revoked = tok; return nil }

	if err := cmd.RunLogout(context.Background(), dir, &bytes.Buffer{}, true, revoke); err != nil {
		t.Fatalf("RunLogout: %v", err)
	}
	if revoked != "offline-refresh" {
		t.Errorf("the offline token must be revoked at the server; revoked %q", revoked)
	}
	store, _ := config.OpenAt(dir)
	cfg, _ := store.Load()
	if cfg.Auth.RefreshToken != "" || cfg.Context.Tenant.ID != "" || cfg.Context.Project.ID != "" || cfg.Context.Environment != "" {
		t.Errorf("login or context survived: %+v", cfg)
	}
	if _, err := os.Stat(devcreds.Path(dir)); !os.IsNotExist(err) {
		t.Errorf("Developer WIF credentials survived logout: %v", err)
	}
}

// A revocation that fails must not leave the local credentials in place.
func TestRunLogout_FailedRevocationStillCleansUpAndSaysSo(t *testing.T) {
	dir := logoutConfigDir(t)
	seedLoggedIn(t, dir)
	var out bytes.Buffer
	revoke := func(context.Context, string) error { return errors.New("dial tcp: connection refused") }

	if err := cmd.RunLogout(context.Background(), dir, &out, false, revoke); err != nil {
		t.Fatalf("RunLogout: %v", err)
	}
	store, _ := config.OpenAt(dir)
	cfg, _ := store.Load()
	if cfg.Auth.RefreshToken != "" {
		t.Error("the local login must be cleared even when revocation fails")
	}
	if _, err := os.Stat(devcreds.Path(dir)); !os.IsNotExist(err) {
		t.Error("the credentials must be removed even when revocation fails")
	}
	if !strings.Contains(out.String(), "could not be revoked") {
		t.Errorf("the failure must be reported; got %q", out.String())
	}
}

func TestRunLogoutProfile_PreservesOtherProfilesAndDevCreds(t *testing.T) {
	dir := logoutConfigDir(t)
	defStore, _ := config.OpenAtProfile(dir, "default")
	_ = defStore.Save(&config.Config{
		Auth:    config.AuthConfig{AccessToken: "def-acc", RefreshToken: "def-ref", UserEmail: "def@example.com"},
		Context: config.ContextConfig{Tenant: config.NamedRef{ID: "t-def", Name: "Default"}},
	})
	workStore, _ := config.OpenAtProfile(dir, "work")
	_ = workStore.Save(&config.Config{
		Auth:    config.AuthConfig{AccessToken: "work-acc", RefreshToken: "work-ref", UserEmail: "work@example.com"},
		Context: config.ContextConfig{Tenant: config.NamedRef{ID: "t-work", Name: "Work"}},
	})
	if err := devcreds.Save(dir, []devcreds.Entry{
		{ServiceID: "s1", ServiceName: "api", Endpoint: "https://a.westyx.dev", Token: "t-def", Profile: "default"},
		{ServiceID: "s2", ServiceName: "api", Endpoint: "https://b.westyx.dev", Token: "t-work", Profile: "work"},
	}); err != nil {
		t.Fatal(err)
	}

	var revoked string
	revoke := func(_ context.Context, tok string) error { revoked = tok; return nil }
	if err := cmd.RunLogoutProfile(context.Background(), dir, "work", &bytes.Buffer{}, true, revoke); err != nil {
		t.Fatalf("RunLogoutProfile: %v", err)
	}
	if revoked != "work-ref" {
		t.Errorf("revoked = %q, want work-ref", revoked)
	}

	gotDef, _ := defStore.Load()
	if gotDef.Auth.AccessToken != "def-acc" || gotDef.Context.Tenant.ID != "t-def" {
		t.Errorf("default profile was modified: %+v", gotDef)
	}
	gotWork, _ := workStore.Load()
	if gotWork.Auth.AccessToken != "" || gotWork.Context.Tenant.ID != "" {
		t.Errorf("work profile was not cleared: %+v", gotWork)
	}

	remaining, err := devcreds.Load(dir)
	if err != nil {
		t.Fatalf("devcreds.Load: %v", err)
	}
	if len(remaining) != 1 || remaining[0].Profile != "default" {
		t.Errorf("expected only default devcreds remaining, got %+v", remaining)
	}
}

func TestRunLogoutProfile_NonexistentAndCorruptDevCreds(t *testing.T) {
	dir := logoutConfigDir(t)
	defStore, _ := config.OpenAtProfile(dir, "default")
	_ = defStore.Save(&config.Config{Auth: config.AuthConfig{AccessToken: "def-acc"}})

	// Nonexistent profile must not create an empty entry in config.json.
	if err := cmd.RunLogoutProfile(context.Background(), dir, "typo", &bytes.Buffer{}, true, nil); err != nil {
		t.Fatalf("RunLogoutProfile(typo): %v", err)
	}
	hasTypo, err := defStore.HasProfile("typo")
	if err != nil || hasTypo {
		t.Fatalf("expected typo profile not to be created (hasTypo=%v, err=%v)", hasTypo, err)
	}

	// Corrupt dev-credentials.json must still be removed on logout.
	if err := os.WriteFile(devcreds.Path(dir), []byte("{corrupt-json"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cmd.RunLogoutProfile(context.Background(), dir, "default", &bytes.Buffer{}, true, nil); err != nil {
		t.Fatalf("RunLogoutProfile with corrupt dev-credentials.json: %v", err)
	}
	if _, err := os.Stat(devcreds.Path(dir)); !os.IsNotExist(err) {
		t.Errorf("corrupt dev-credentials.json survived logout: %v", err)
	}
}
