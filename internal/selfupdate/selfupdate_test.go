package selfupdate_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/selfupdate"
)

func TestFetch_SHA256Mismatch(t *testing.T) {
	body := []byte(`{"manifest_version":1,"version":"0.6.0","platforms":[]}`)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			w.Write(body) //nolint:errcheck
		case "/manifest.json.sha256":
			w.Write([]byte("0000000000000000000000000000000000000000000000000000000000000000")) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err := selfupdate.Fetch(context.Background(), srv.Client(), srv.URL+"/manifest.json")
	if err == nil {
		t.Fatal("expected error for sha256 mismatch, got nil")
	}
}

func TestFetch_MalformedJSON(t *testing.T) {
	body := []byte(`not json`)
	sum := sha256.Sum256(body)
	sumHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			w.Write(body) //nolint:errcheck
		case "/manifest.json.sha256":
			w.Write([]byte(sumHex)) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err := selfupdate.Fetch(context.Background(), srv.Client(), srv.URL+"/manifest.json")
	if err == nil {
		t.Fatal("expected error for malformed JSON, got nil")
	}
}

func TestFetch_NotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	_, err := selfupdate.Fetch(context.Background(), srv.Client(), srv.URL+"/0.5.0/manifest.json")
	if err == nil {
		t.Fatal("expected error for 404, got nil")
	}
	if !errors.Is(err, selfupdate.ErrNotFound) {
		t.Errorf("expected ErrNotFound, got: %v", err)
	}
}

// TestFetch_TrailingNewlineInChecksumFile pins the real R2 shape:
// scripts/generate-manifest.py writes the .sha256 companion as hexdigest+"\n",
// so a checksum that matches byte-for-byte must still succeed with that
// newline in place, not just in a fixture that omits it.
func TestFetch_TrailingNewlineInChecksumFile(t *testing.T) {
	manifest := selfupdate.Manifest{ManifestVersion: 1, Channel: "stable", Version: "0.9.0"}
	body, _ := json.Marshal(manifest)
	sum := sha256.Sum256(body)
	sumHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			w.Write(body) //nolint:errcheck
		case "/manifest.json.sha256":
			w.Write([]byte(sumHex + "\n")) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	got, err := selfupdate.Fetch(context.Background(), srv.Client(), srv.URL+"/manifest.json")
	if err != nil {
		t.Fatalf("unexpected error with a trailing-newline checksum file: %v", err)
	}
	if got.Version != "0.9.0" {
		t.Errorf("Version = %q, want 0.9.0", got.Version)
	}
}

func TestFetch_HappyPath(t *testing.T) {
	manifest := selfupdate.Manifest{
		ManifestVersion: 1,
		Channel:         "stable",
		Version:         "0.6.0",
		Platforms: []selfupdate.Platform{
			{OS: "linux", Arch: "amd64", DownloadURL: "https://example.com/archive.tar.gz", ChecksumSHA256: "abc"},
		},
	}
	body, _ := json.Marshal(manifest)
	sum := sha256.Sum256(body)
	sumHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			w.Write(body) //nolint:errcheck
		case "/manifest.json.sha256":
			w.Write([]byte(sumHex)) //nolint:errcheck
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	got, err := selfupdate.Fetch(context.Background(), srv.Client(), srv.URL+"/manifest.json")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Version != "0.6.0" {
		t.Errorf("Version = %q, want 0.6.0", got.Version)
	}
	if len(got.Platforms) != 1 {
		t.Errorf("Platforms len = %d, want 1", len(got.Platforms))
	}
}
