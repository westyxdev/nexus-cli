package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/config"
)

func TestSave_CreatesFileWithRestrictedPermissions(t *testing.T) {
	dir := t.TempDir()
	store, err := config.OpenAt(filepath.Join(dir, "westyx"))
	if err != nil {
		t.Fatalf("OpenAt: %v", err)
	}

	if err := store.Save(&config.Config{}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0600 {
		t.Errorf("file mode = %o, want 0600", mode)
	}
}

func TestSave_CreatesParentDirectoryIfMissing(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "does", "not", "exist", "westyx")
	store, err := config.OpenAt(nested)
	if err != nil {
		t.Fatalf("OpenAt: %v", err)
	}

	if err := store.Save(&config.Config{}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if _, err := os.Stat(store.Path()); err != nil {
		t.Errorf("file not created: %v", err)
	}
}

func TestLoadAfterSave_RoundTripsAllFields(t *testing.T) {
	dir := t.TempDir()
	store, _ := config.OpenAt(filepath.Join(dir, "westyx"))

	want := &config.Config{
		Auth: config.AuthConfig{
			AccessToken:  "access-tok",
			RefreshToken: "refresh-tok",
			ExpiresAt:    time.Date(2026, 5, 24, 12, 0, 0, 0, time.UTC),
			UserEmail:    "user@example.com",
		},
		Context: config.ContextConfig{
			Tenant:  config.NamedRef{ID: "tenant-id", Name: "Acme"},
			Project: config.NamedRef{ID: "project-id", Name: "backend"},
		},
		Endpoint: "https://custom.api.com",
	}

	if err := store.Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if got.Auth.AccessToken != want.Auth.AccessToken {
		t.Errorf("AccessToken = %q, want %q", got.Auth.AccessToken, want.Auth.AccessToken)
	}
	if got.Auth.RefreshToken != want.Auth.RefreshToken {
		t.Errorf("RefreshToken = %q, want %q", got.Auth.RefreshToken, want.Auth.RefreshToken)
	}
	if !got.Auth.ExpiresAt.Equal(want.Auth.ExpiresAt) {
		t.Errorf("ExpiresAt = %v, want %v", got.Auth.ExpiresAt, want.Auth.ExpiresAt)
	}
	if got.Auth.UserEmail != want.Auth.UserEmail {
		t.Errorf("UserEmail = %q, want %q", got.Auth.UserEmail, want.Auth.UserEmail)
	}
	if got.Context.Tenant != want.Context.Tenant {
		t.Errorf("Tenant = %+v, want %+v", got.Context.Tenant, want.Context.Tenant)
	}
	if got.Context.Project != want.Context.Project {
		t.Errorf("Project = %+v, want %+v", got.Context.Project, want.Context.Project)
	}
	if got.Endpoint != want.Endpoint {
		t.Errorf("Endpoint = %q, want %q", got.Endpoint, want.Endpoint)
	}
}

func TestLoad_MissingFileReturnsEmptyConfig(t *testing.T) {
	dir := t.TempDir()
	store, _ := config.OpenAt(filepath.Join(dir, "westyx"))

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load on missing file should not error, got: %v", err)
	}
	if got == nil {
		t.Fatal("expected non-nil Config")
	}
	if got.Auth.AccessToken != "" || got.Auth.RefreshToken != "" {
		t.Errorf("expected empty auth, got %+v", got.Auth)
	}
}

func TestPath_ReturnsExpectedLocation(t *testing.T) {
	dir := t.TempDir()
	configDir := filepath.Join(dir, "westyx")
	store, _ := config.OpenAt(configDir)

	want := filepath.Join(configDir, "config.json")
	if store.Path() != want {
		t.Errorf("Path() = %q, want %q", store.Path(), want)
	}
}
