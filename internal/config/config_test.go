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
		Endpoint:    "https://custom.api.com",
		HubURL:      "wss://wxnet.example.com/ws/client",
		ConnectorID: "conn-123",
		HubCACert:   "/etc/wxnet/hub-ca.pem",
		CACertFile:  "/etc/wxnet/nexus-ca.pem",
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
	if got.HubURL != want.HubURL {
		t.Errorf("HubURL = %q, want %q", got.HubURL, want.HubURL)
	}
	if got.ConnectorID != want.ConnectorID {
		t.Errorf("ConnectorID = %q, want %q", got.ConnectorID, want.ConnectorID)
	}
	if got.HubCACert != want.HubCACert {
		t.Errorf("HubCACert = %q, want %q", got.HubCACert, want.HubCACert)
	}
	if got.CACertFile != want.CACertFile {
		t.Errorf("CACertFile = %q, want %q", got.CACertFile, want.CACertFile)
	}
}

func TestProfileTunnelCertPathsAndAtomicWrite(t *testing.T) {
	base := t.TempDir()
	certPath, keyPath, caPath, err := config.ProfileTunnelCertPathsAt(base, "work")
	if err != nil {
		t.Fatalf("ProfileTunnelCertPathsAt: %v", err)
	}
	wantDir := filepath.Join(base, "profiles", "work")
	if filepath.Dir(certPath) != wantDir || filepath.Dir(keyPath) != wantDir || filepath.Dir(caPath) != wantDir {
		t.Fatalf("unexpected cert paths: %q %q %q", certPath, keyPath, caPath)
	}
	if _, _, _, err := config.ProfileTunnelCertPathsAt(base, "bad/name"); err == nil {
		t.Fatal("expected invalid profile name to be rejected")
	}

	if err := config.WriteFileAtomic(keyPath, []byte("secret-key"), 0600); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}
	dirInfo, err := os.Stat(wantDir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if mode := dirInfo.Mode().Perm(); mode != 0700 {
		t.Errorf("dir mode = %o, want 0700", mode)
	}
	fileInfo, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat file: %v", err)
	}
	if mode := fileInfo.Mode().Perm(); mode != 0600 {
		t.Errorf("file mode = %o, want 0600", mode)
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

func TestV1Migration_LoadsAsDefaultAndPersistsV2OnSave(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "westyx")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	v1JSON := `{"auth":{"access_token":"v1-tok","refresh_token":"v1-ref","user_email":"v1@example.com"},"context":{"tenant":{"id":"t-1","name":"Acme"}},"endpoint":"https://v1.westyx.dev"}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(v1JSON), 0600); err != nil {
		t.Fatal(err)
	}

	store, err := config.OpenAt(dir)
	if err != nil {
		t.Fatalf("OpenAt: %v", err)
	}
	cfg, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Auth.AccessToken != "v1-tok" || cfg.Context.Tenant.ID != "t-1" || cfg.Endpoint != "https://v1.westyx.dev" {
		t.Fatalf("migrated config mismatch: %+v", cfg)
	}
	active, err := store.ActiveProfile()
	if err != nil || active != config.DefaultProfile {
		t.Fatalf("ActiveProfile = %q (err=%v), want %q", active, err, config.DefaultProfile)
	}

	// Saving a second profile migrates disk format to v2 while preserving default.
	workStore, err := config.OpenAtProfile(dir, "work")
	if err != nil {
		t.Fatalf("OpenAtProfile: %v", err)
	}
	if err := workStore.Save(&config.Config{Auth: config.AuthConfig{UserEmail: "work@example.com"}}); err != nil {
		t.Fatalf("workStore.Save: %v", err)
	}

	gotDefault, err := store.Load()
	if err != nil || gotDefault.Auth.UserEmail != "v1@example.com" {
		t.Fatalf("default profile corrupted after saving work: %+v (err=%v)", gotDefault, err)
	}
	gotWork, err := workStore.Load()
	if err != nil || gotWork.Auth.UserEmail != "work@example.com" {
		t.Fatalf("work profile mismatch: %+v (err=%v)", gotWork, err)
	}
}

func TestProfileLifecycle_ListUseDeleteAndValidation(t *testing.T) {
	if err := config.ValidateProfileName("bad name!"); err == nil {
		t.Fatal("expected invalid profile name error")
	}
	if err := config.ValidateProfileName("-starts-with-dash"); err == nil {
		t.Fatal("expected leading dash to be rejected")
	}
	if err := config.ValidateProfileName("work_prod-1"); err != nil {
		t.Fatalf("unexpected error for valid name: %v", err)
	}

	dir := filepath.Join(t.TempDir(), "westyx")
	defStore, _ := config.OpenAtProfile(dir, "default")
	_ = defStore.Save(&config.Config{Auth: config.AuthConfig{UserEmail: "def@example.com"}})
	workStore, _ := config.OpenAtProfile(dir, "work")
	_ = workStore.Save(&config.Config{Auth: config.AuthConfig{UserEmail: "work@example.com"}, Endpoint: "https://work.westyx.dev"})
	stagingStore, _ := config.OpenAtProfile(dir, "staging")
	_ = stagingStore.Save(&config.Config{Auth: config.AuthConfig{UserEmail: "stg@example.com"}})

	rootStore, _ := config.OpenAt(dir)
	if err := rootStore.SetActiveProfile("work"); err != nil {
		t.Fatalf("SetActiveProfile: %v", err)
	}
	list, err := rootStore.ListProfiles()
	if err != nil || len(list) != 3 {
		t.Fatalf("ListProfiles = %+v (err=%v)", list, err)
	}
	if list[0].Name != "default" || list[1].Name != "staging" || list[2].Name != "work" || !list[2].Active {
		t.Fatalf("unexpected list order/active: %+v", list)
	}

	// Deleting active profile falls back to "default" when present.
	if err := rootStore.DeleteProfile("work"); err != nil {
		t.Fatalf("DeleteProfile(work): %v", err)
	}
	active, _ := rootStore.ActiveProfile()
	if active != "default" {
		t.Fatalf("active after deleting work = %q, want default", active)
	}

	// Deleting "default" falls back to first remaining alphabetically ("staging").
	if err := rootStore.DeleteProfile("default"); err != nil {
		t.Fatalf("DeleteProfile(default): %v", err)
	}
	active, _ = rootStore.ActiveProfile()
	if active != "staging" {
		t.Fatalf("active after deleting default = %q, want staging", active)
	}

	// Deleting the last profile clears active_profile.
	if err := rootStore.DeleteProfile("staging"); err != nil {
		t.Fatalf("DeleteProfile(staging): %v", err)
	}
	active, _ = rootStore.ActiveProfile()
	if active != "" {
		t.Fatalf("active after deleting last profile = %q, want empty", active)
	}
}
