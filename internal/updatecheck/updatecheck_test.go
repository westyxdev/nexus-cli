package updatecheck_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/updatecheck"
)

func TestIsFresh_WithinTTL(t *testing.T) {
	now := time.Date(2026, 6, 19, 12, 0, 0, 0, time.UTC)
	entry := updatecheck.CacheEntry{CheckedAt: now.Add(-1 * time.Hour)}
	if !updatecheck.IsFresh(entry, now) {
		t.Error("expected IsFresh = true for entry 1h old, got false")
	}
}

func TestIsFresh_Expired(t *testing.T) {
	now := time.Date(2026, 6, 19, 12, 0, 0, 0, time.UTC)
	entry := updatecheck.CacheEntry{CheckedAt: now.Add(-25 * time.Hour)}
	if updatecheck.IsFresh(entry, now) {
		t.Error("expected IsFresh = false for entry 25h old, got true")
	}
}

func TestIsDeprecated(t *testing.T) {
	tests := []struct {
		name            string
		running         string
		deprecatedBelow string
		want            bool
	}{
		{"running below threshold", "0.5.0", "0.6.0", true},
		{"running at threshold", "0.6.0", "0.6.0", false},
		{"running above threshold", "0.7.0", "0.6.0", false},
		{"empty deprecated_below", "0.6.0", "", false},
		{"dev version running", "dev", "0.6.0", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := updatecheck.IsDeprecated(tt.running, tt.deprecatedBelow)
			if got != tt.want {
				t.Errorf("IsDeprecated(%q, %q) = %v, want %v", tt.running, tt.deprecatedBelow, got, tt.want)
			}
		})
	}
}

func TestShouldFetch(t *testing.T) {
	tests := []struct {
		name          string
		isTTY         bool
		noUpdateCheck bool
		hasToken      bool
		cmdName       string
		want          bool
	}{
		{"non-TTY stdout", false, false, false, "secret", false},
		{"WESTYX_NO_UPDATE_CHECK", true, true, false, "secret", false},
		{"WESTYX_TOKEN", true, false, true, "secret", false},
		{"upgrade command", true, false, false, "upgrade", false},
		{"version command", true, false, false, "version", false},
		{"normal command, TTY, no env", true, false, false, "secret", true},
		{"normal command login", true, false, false, "login", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := updatecheck.ShouldFetch(tt.isTTY, tt.noUpdateCheck, tt.hasToken, tt.cmdName)
			if got != tt.want {
				t.Errorf("ShouldFetch(%v, %v, %v, %q) = %v, want %v",
					tt.isTTY, tt.noUpdateCheck, tt.hasToken, tt.cmdName, got, tt.want)
			}
		})
	}
}

func TestNagLine(t *testing.T) {
	tests := []struct {
		name          string
		latest        string
		running       string
		managed       bool
		goos          string
		wantSubstring string
	}{
		{"self-managed", "0.7.0", "0.6.0", false, "linux", "westyx upgrade"},
		{"managed macOS homebrew", "0.7.0", "0.6.0", true, "darwin", "brew upgrade westyx"},
		{"managed linux", "0.7.0", "0.6.0", true, "linux", "your package manager"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := updatecheck.NagLine(tt.latest, tt.running, tt.managed, tt.goos)
			if !strings.Contains(got, tt.wantSubstring) {
				t.Errorf("NagLine() = %q, want it to contain %q", got, tt.wantSubstring)
			}
			if !strings.Contains(got, tt.latest) {
				t.Errorf("NagLine() = %q, missing latest version %q", got, tt.latest)
			}
			if !strings.Contains(got, tt.running) {
				t.Errorf("NagLine() = %q, missing running version %q", got, tt.running)
			}
		})
	}
}

func TestChecker_FetchesAndCachesResult(t *testing.T) {
	body := []byte(`{"manifest_version":1,"channel":"stable","version":"0.7.0","deprecated_below":"0.5.0","platforms":[]}`)
	sum := sha256hex(body)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			w.Write(body) //nolint:errcheck
		case "/manifest.json.sha256":
			w.Write([]byte(sum)) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	cachePath := filepath.Join(dir, "version-check.json")

	checker := updatecheck.StartChecker(context.Background(), srv.Client(), srv.URL+"/manifest.json", cachePath)
	entry := checker.Wait(time.Now().Add(5 * time.Second))

	if entry == nil {
		t.Fatal("expected entry from Wait, got nil")
	}
	if entry.LatestVersion != "0.7.0" {
		t.Errorf("LatestVersion = %q, want 0.7.0", entry.LatestVersion)
	}
	if entry.DeprecatedBelow != "0.5.0" {
		t.Errorf("DeprecatedBelow = %q, want 0.5.0", entry.DeprecatedBelow)
	}

	cached, err := updatecheck.ReadCache(cachePath)
	if err != nil {
		t.Fatalf("ReadCache after Wait: %v", err)
	}
	if cached.LatestVersion != "0.7.0" {
		t.Errorf("cached LatestVersion = %q, want 0.7.0", cached.LatestVersion)
	}
}

func TestChecker_NetworkError_ReturnsNil(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "fail", http.StatusInternalServerError)
	}))
	srv.Close()

	dir := t.TempDir()
	cachePath := filepath.Join(dir, "version-check.json")

	checker := updatecheck.StartChecker(context.Background(), srv.Client(), srv.URL+"/manifest.json", cachePath)
	entry := checker.Wait(time.Now().Add(2 * time.Second))
	if entry != nil {
		t.Errorf("expected nil entry on network error, got %+v", entry)
	}
}

func sha256hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestCache_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "version-check.json")

	entry := updatecheck.CacheEntry{
		CheckedAt:       time.Date(2026, 6, 19, 12, 0, 0, 0, time.UTC),
		LatestVersion:   "0.7.0",
		DeprecatedBelow: "0.5.0",
	}

	if err := updatecheck.WriteCache(path, entry); err != nil {
		t.Fatalf("WriteCache: %v", err)
	}

	got, err := updatecheck.ReadCache(path)
	if err != nil {
		t.Fatalf("ReadCache: %v", err)
	}
	if got.LatestVersion != entry.LatestVersion {
		t.Errorf("LatestVersion = %q, want %q", got.LatestVersion, entry.LatestVersion)
	}
	if got.DeprecatedBelow != entry.DeprecatedBelow {
		t.Errorf("DeprecatedBelow = %q, want %q", got.DeprecatedBelow, entry.DeprecatedBelow)
	}
	if !got.CheckedAt.Equal(entry.CheckedAt) {
		t.Errorf("CheckedAt = %v, want %v", got.CheckedAt, entry.CheckedAt)
	}
}
