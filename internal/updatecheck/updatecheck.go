package updatecheck

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/westyxdev/nexus-cli/internal/selfupdate"
	"github.com/westyxdev/nexus-cli/internal/semverx"
)

// FetchTimeout bounds manifest HTTP fetches below root's 2s post-run deadline
// so blackholed endpoints time out and persist a negative cache before exit.
const FetchTimeout = 1500 * time.Millisecond

// CacheEntry is the schema for the version-check cache file.
type CacheEntry struct {
	CheckedAt       time.Time `json:"checked_at"`
	LatestVersion   string    `json:"latest_version"`
	DeprecatedBelow string    `json:"deprecated_below"`
	Failed          bool      `json:"failed,omitempty"`
}

// FetchOptions configures ShouldFetch evaluation.
type FetchOptions struct {
	IsTTY         bool
	NoUpdateCheck bool
	ClosedNetwork bool
	HasToken      bool
	HasUpdateURL  bool
	Endpoint      string
	CmdName       string
}

// IsClosedNetwork reports whether WESTYX_CLOSED_NETWORK enables closed-network mode.
func IsClosedNetwork(raw string) bool {
	v := strings.TrimSpace(raw)
	return v == "1" || strings.EqualFold(v, "true")
}

// ShouldFetch reports whether the background update check should be performed.
func ShouldFetch(opts FetchOptions) bool {
	if !opts.IsTTY || opts.NoUpdateCheck || opts.ClosedNetwork || opts.HasToken {
		return false
	}
	switch opts.CmdName {
	case "upgrade", "version":
		return false
	}
	if !opts.HasUpdateURL && !isWestyxDevEndpoint(opts.Endpoint) {
		return false
	}
	return true
}

func isWestyxDevEndpoint(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	return host == "westyx.dev" || strings.HasSuffix(host, ".westyx.dev")
}

// NagLine returns the update-available nag message for stderr.
// managed and goos determine the upgrade action text.
func NagLine(latestVersion, runningVersion string, managed bool, goos string) string {
	action := "westyx upgrade"
	if managed {
		if goos == "darwin" {
			action = "brew upgrade westyx"
		} else {
			action = "your package manager to upgrade westyx"
		}
	}
	return fmt.Sprintf("✦ westyx %s is available (you have %s). Run: %s", latestVersion, runningVersion, action)
}

// Checker holds a background fetch goroutine.
type Checker struct {
	ch chan *CacheEntry
}

// StableManifestURL returns the stable-channel manifest URL for the given origin.
func StableManifestURL(origin string) string {
	return origin + "/manifest.json"
}

// StartChecker launches the background manifest fetch goroutine. It always
// fetches the stable channel manifest at manifestURL. The result is written to
// cachePath on success, and a negative cache entry (preserving prior metadata)
// is written on failure. Call Wait to harvest the result.
func StartChecker(
	ctx context.Context,
	client *http.Client,
	manifestURL string,
	cachePath string,
	prev *CacheEntry,
) *Checker {
	if client == nil {
		client = &http.Client{Timeout: FetchTimeout}
	}
	ch := make(chan *CacheEntry, 1)
	c := &Checker{ch: ch}
	go func() {
		m, err := selfupdate.Fetch(ctx, client, manifestURL)
		if err != nil {
			_ = WriteNegativeCache(cachePath, prev, time.Now())
			ch <- nil
			return
		}
		entry := CacheEntry{
			CheckedAt:       time.Now().UTC(),
			LatestVersion:   m.Version,
			DeprecatedBelow: m.DeprecatedBelow,
		}
		_ = WriteCache(cachePath, entry)
		ch <- &entry
	}()
	return c
}

// Wait blocks until the goroutine result is available or deadline passes.
// Returns nil on network error or timeout.
func (c *Checker) Wait(deadline time.Time) *CacheEntry {
	select {
	case entry := <-c.ch:
		return entry
	default:
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return nil
	}
	select {
	case entry := <-c.ch:
		return entry
	case <-time.After(remaining):
		return nil
	}
}

// ReadCache reads the cache file at path and returns the parsed entry.
func ReadCache(path string) (*CacheEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var entry CacheEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return nil, err
	}
	return &entry, nil
}

const cacheTTL = 24 * time.Hour

// IsDeprecated reports whether running is below the deprecatedBelow threshold.
// Returns false when either version is unparseable (e.g. "dev") or deprecatedBelow is empty.
func IsDeprecated(running, deprecatedBelow string) bool {
	if deprecatedBelow == "" {
		return false
	}
	return semverx.Compare(running, deprecatedBelow) < 0
}

// IsFresh reports whether entry was checked within the 24h TTL.
func IsFresh(entry CacheEntry, now time.Time) bool {
	return now.Sub(entry.CheckedAt) < cacheTTL
}

// WriteNegativeCache records a failed update check so subsequent runs skip
// network retries for cacheTTL while preserving any prior version/deprecation metadata.
func WriteNegativeCache(path string, prev *CacheEntry, now time.Time) error {
	entry := CacheEntry{
		CheckedAt: now.UTC(),
		Failed:    true,
	}
	if prev != nil {
		entry.LatestVersion = prev.LatestVersion
		entry.DeprecatedBelow = prev.DeprecatedBelow
	}
	return WriteCache(path, entry)
}

// WriteCache serialises entry atomically to the cache file at path (0600).
func WriteCache(path string, entry CacheEntry) error {
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "version-check-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, 0600); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
