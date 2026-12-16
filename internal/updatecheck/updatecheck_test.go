package updatecheck_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestIsFresh_FailedEntry(t *testing.T) {
	now := time.Date(2026, 6, 19, 12, 0, 0, 0, time.UTC)
	entry := updatecheck.CacheEntry{
		CheckedAt: now.Add(-1 * time.Hour),
		Failed:    true,
	}
	if !updatecheck.IsFresh(entry, now) {
		t.Error("expected IsFresh = true for recent failed entry, got false")
	}
	expired := updatecheck.CacheEntry{
		CheckedAt: now.Add(-25 * time.Hour),
		Failed:    true,
	}
	if updatecheck.IsFresh(expired, now) {
		t.Error("expected IsFresh = false for expired failed entry, got true")
	}
}

func TestIsClosedNetwork(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{"true lowercase", "true", true},
		{"TRUE uppercase", "TRUE", true},
		{"one", "1", true},
		{"whitespace true", " True ", true},
		{"false", "false", false},
		{"zero", "0", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := updatecheck.IsClosedNetwork(tt.raw); got != tt.want {
				t.Errorf("IsClosedNetwork(%q) = %v, want %v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestShouldFetch(t *testing.T) {
	tests := []struct {
		name string
		opts updatecheck.FetchOptions
		want bool
	}{
		{
			name: "non-TTY stdout",
			opts: updatecheck.FetchOptions{IsTTY: false, CmdName: "secret"},
			want: false,
		},
		{
			name: "WESTYX_NO_UPDATE_CHECK",
			opts: updatecheck.FetchOptions{IsTTY: true, NoUpdateCheck: true, CmdName: "secret"},
			want: false,
		},
		{
			name: "WESTYX_CLOSED_NETWORK",
			opts: updatecheck.FetchOptions{IsTTY: true, ClosedNetwork: true, CmdName: "secret"},
			want: false,
		},
		{
			name: "WESTYX_TOKEN",
			opts: updatecheck.FetchOptions{IsTTY: true, HasToken: true, CmdName: "secret"},
			want: false,
		},
		{
			name: "upgrade command",
			opts: updatecheck.FetchOptions{IsTTY: true, CmdName: "upgrade"},
			want: false,
		},
		{
			name: "version command",
			opts: updatecheck.FetchOptions{IsTTY: true, CmdName: "version"},
			want: false,
		},
		{
			name: "default empty endpoint",
			opts: updatecheck.FetchOptions{IsTTY: true, CmdName: "secret"},
			want: true,
		},
		{
			name: "default api.westyx.dev endpoint",
			opts: updatecheck.FetchOptions{IsTTY: true, Endpoint: "https://api.westyx.dev", CmdName: "login"},
			want: true,
		},
		{
			name: "apex westyx.dev endpoint",
			opts: updatecheck.FetchOptions{IsTTY: true, Endpoint: "https://westyx.dev", CmdName: "secret"},
			want: true,
		},
		{
			name: "self-hosted endpoint skipped",
			opts: updatecheck.FetchOptions{IsTTY: true, Endpoint: "https://nexus.corp.internal", CmdName: "secret"},
			want: false,
		},
		{
			name: "spoofed substring endpoint skipped",
			opts: updatecheck.FetchOptions{IsTTY: true, Endpoint: "https://evil-westyx.dev.attacker.com", CmdName: "secret"},
			want: false,
		},
		{
			name: "localhost endpoint skipped",
			opts: updatecheck.FetchOptions{IsTTY: true, Endpoint: "http://localhost:8080", CmdName: "secret"},
			want: false,
		},
		{
			name: "malformed endpoint skipped",
			opts: updatecheck.FetchOptions{IsTTY: true, Endpoint: "://bad", CmdName: "secret"},
			want: false,
		},
		{
			name: "explicit WESTYX_UPDATE_URL allows check on custom endpoint",
			opts: updatecheck.FetchOptions{IsTTY: true, HasUpdateURL: true, Endpoint: "https://nexus.corp.internal", CmdName: "secret"},
			want: true,
		},
		{
			name: "WESTYX_CLOSED_NETWORK overrides WESTYX_UPDATE_URL",
			opts: updatecheck.FetchOptions{IsTTY: true, ClosedNetwork: true, HasUpdateURL: true, Endpoint: "https://api.westyx.dev", CmdName: "secret"},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := updatecheck.ShouldFetch(tt.opts)
			if got != tt.want {
				t.Errorf("ShouldFetch(%+v) = %v, want %v", tt.opts, got, tt.want)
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

	checker := updatecheck.StartChecker(context.Background(), srv.Client(), srv.URL+"/manifest.json", cachePath, nil)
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

func TestChecker_NetworkError_WritesNegativeCachePreservingMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "fail", http.StatusInternalServerError)
	}))
	srv.Close()

	dir := t.TempDir()
	cachePath := filepath.Join(dir, "version-check.json")
	prev := &updatecheck.CacheEntry{
		CheckedAt:       time.Now().Add(-48 * time.Hour),
		LatestVersion:   "0.9.0",
		DeprecatedBelow: "0.5.0",
	}

	checker := updatecheck.StartChecker(context.Background(), srv.Client(), srv.URL+"/manifest.json", cachePath, prev)
	entry := checker.Wait(time.Now().Add(2 * time.Second))
	if entry != nil {
		t.Errorf("expected nil entry on network error, got %+v", entry)
	}

	cached, err := updatecheck.ReadCache(cachePath)
	if err != nil {
		t.Fatalf("ReadCache after network error: %v", err)
	}
	if !cached.Failed {
		t.Error("expected negative cache entry with Failed=true")
	}
	if !updatecheck.IsFresh(*cached, time.Now()) {
		t.Error("expected negative cache entry to be fresh")
	}
	if cached.LatestVersion != "0.9.0" {
		t.Errorf("LatestVersion = %q, want preserved 0.9.0", cached.LatestVersion)
	}
	if cached.DeprecatedBelow != "0.5.0" {
		t.Errorf("DeprecatedBelow = %q, want preserved 0.5.0", cached.DeprecatedBelow)
	}
}

func TestWriteNegativeCache_NilPrev(t *testing.T) {
	dir := t.TempDir()
	cachePath := filepath.Join(dir, "nested", "version-check.json")
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	if err := updatecheck.WriteNegativeCache(cachePath, nil, now); err != nil {
		t.Fatalf("WriteNegativeCache: %v", err)
	}
	got, err := updatecheck.ReadCache(cachePath)
	if err != nil {
		t.Fatalf("ReadCache: %v", err)
	}
	if !got.Failed {
		t.Error("expected Failed=true")
	}
	if !got.CheckedAt.Equal(now) {
		t.Errorf("CheckedAt = %v, want %v", got.CheckedAt, now)
	}
	if got.LatestVersion != "" || got.DeprecatedBelow != "" {
		t.Errorf("expected empty metadata when prev is nil, got %+v", got)
	}
	info, err := os.Stat(cachePath)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("file mode = %o, want 0600", info.Mode().Perm())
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
