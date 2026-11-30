package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ErrNotFound is returned by Fetch when the manifest URL returns HTTP 404.
var ErrNotFound = errors.New("not found")

// Manifest is the JSON document describing one release.
type Manifest struct {
	ManifestVersion int        `json:"manifest_version"`
	Channel         string     `json:"channel"`
	Version         string     `json:"version"`
	ReleasedAt      string     `json:"released_at"`
	ReleaseNotes    string     `json:"release_notes"`
	DeprecatedBelow string     `json:"deprecated_below"`
	Platforms       []Platform `json:"platforms"`
}

// Platform is a single platform entry in a manifest.
type Platform struct {
	OS             string `json:"os"`
	Arch           string `json:"arch"`
	DownloadURL    string `json:"download_url"`
	ChecksumSHA256 string `json:"checksum_sha256"`
}

// Fetch fetches the manifest at url using client, verifies the sha256 companion
// (url + ".sha256"), and returns the parsed manifest. Returns an error on sha256
// mismatch, network error, or malformed JSON.
func Fetch(ctx context.Context, client *http.Client, url string) (*Manifest, error) {
	body, err := get(ctx, client, url)
	if err != nil {
		return nil, fmt.Errorf("fetch manifest: %w", err)
	}

	sumBody, err := get(ctx, client, url+".sha256")
	if err != nil {
		return nil, fmt.Errorf("fetch manifest checksum: %w", err)
	}

	got := sha256.Sum256(body)
	// The .sha256 companion is a plain-text file (generate-manifest.py writes
	// hexdigest + "\n"); hex.DecodeString has zero tolerance for the trailing
	// newline, so trim surrounding whitespace before decoding.
	want, err := hex.DecodeString(strings.TrimSpace(string(sumBody)))
	if err != nil || got != [32]byte(want) {
		return nil, fmt.Errorf("manifest checksum mismatch")
	}

	var m Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	return &m, nil
}

func get(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// FindPlatform returns the platform entry matching goos/goarch, or an error if
// no entry exists.
func FindPlatform(m *Manifest, goos, goarch string) (*Platform, error) {
	for i := range m.Platforms {
		if m.Platforms[i].OS == goos && m.Platforms[i].Arch == goarch {
			return &m.Platforms[i], nil
		}
	}
	return nil, fmt.Errorf("no platform entry for %s/%s", goos, goarch)
}
