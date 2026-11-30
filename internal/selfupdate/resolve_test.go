package selfupdate_test

import (
	"testing"

	"github.com/westyxdev/nexus-cli/internal/selfupdate"
)

func TestFindPlatform(t *testing.T) {
	m := &selfupdate.Manifest{
		Platforms: []selfupdate.Platform{
			{OS: "linux", Arch: "amd64", DownloadURL: "https://example.com/linux-amd64.tar.gz", ChecksumSHA256: "abc"},
			{OS: "darwin", Arch: "arm64", DownloadURL: "https://example.com/darwin-arm64.tar.gz", ChecksumSHA256: "def"},
		},
	}

	t.Run("matching platform returned", func(t *testing.T) {
		p, err := selfupdate.FindPlatform(m, "linux", "amd64")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if p.DownloadURL != "https://example.com/linux-amd64.tar.gz" {
			t.Errorf("DownloadURL = %q, want linux-amd64 URL", p.DownloadURL)
		}
	})

	t.Run("missing platform returns error", func(t *testing.T) {
		_, err := selfupdate.FindPlatform(m, "windows", "amd64")
		if err == nil {
			t.Fatal("expected error for missing platform, got nil")
		}
	})
}

func TestManifestURL(t *testing.T) {
	const origin = "https://example.com/cli"

	tests := []struct {
		name       string
		version    string
		channel    string
		wantURL    string
		wantPrefix string
	}{
		{
			name:       "stable channel, no version",
			version:    "",
			channel:    "stable",
			wantURL:    "https://example.com/cli/manifest.json",
			wantPrefix: "",
		},
		{
			name:       "beta channel",
			version:    "",
			channel:    "beta",
			wantURL:    "https://example.com/cli/channels/beta/manifest.json",
			wantPrefix: "",
		},
		{
			name:       "dev channel",
			version:    "",
			channel:    "dev",
			wantURL:    "https://example.com/cli/channels/dev/manifest.json",
			wantPrefix: "",
		},
		{
			name:       "exact version with v prefix",
			version:    "v0.6.0",
			channel:    "stable",
			wantURL:    "https://example.com/cli/0.6.0/manifest.json",
			wantPrefix: "",
		},
		{
			name:       "exact version without v prefix",
			version:    "0.6.0",
			channel:    "stable",
			wantURL:    "https://example.com/cli/0.6.0/manifest.json",
			wantPrefix: "",
		},
		{
			name:       "major.minor with v prefix uses channel URL and returns prefix",
			version:    "v0.6",
			channel:    "stable",
			wantURL:    "https://example.com/cli/manifest.json",
			wantPrefix: "0.6.",
		},
		{
			name:       "major.minor on beta channel",
			version:    "v1.2",
			channel:    "beta",
			wantURL:    "https://example.com/cli/channels/beta/manifest.json",
			wantPrefix: "1.2.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotURL, gotPrefix := selfupdate.ManifestURL(origin, tt.version, tt.channel)
			if gotURL != tt.wantURL {
				t.Errorf("URL = %q, want %q", gotURL, tt.wantURL)
			}
			if gotPrefix != tt.wantPrefix {
				t.Errorf("prefix = %q, want %q", gotPrefix, tt.wantPrefix)
			}
		})
	}
}
