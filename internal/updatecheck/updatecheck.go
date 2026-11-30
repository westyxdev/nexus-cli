package updatecheck

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/westyxdev/nexus-cli/internal/selfupdate"
	"github.com/westyxdev/nexus-cli/internal/semverx"
)

// CacheEntry is the schema for the version-check cache file.
type CacheEntry struct {
	CheckedAt       time.Time `json:"checked_at"`
	LatestVersion   string    `json:"latest_version"`
	DeprecatedBelow string    `json:"deprecated_below"`
}

// ShouldFetch reports whether the background update check should be performed.
// It returns false when stdout is not a TTY, when WESTYX_NO_UPDATE_CHECK or
// WESTYX_TOKEN is set, or when the command is "upgrade" or "version".
func ShouldFetch(isTTY, noUpdateCheck, hasToken bool, cmdName string) bool {
	if !isTTY || noUpdateCheck || hasToken {
		return false
	}
	switch cmdName {
	case "upgrade", "version":
		return false
	}
	return true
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
// cachePath on success. Call Wait to harvest the result.
func StartChecker(ctx context.Context, client *http.Client, manifestURL, cachePath string) *Checker {
	ch := make(chan *CacheEntry, 1)
	c := &Checker{ch: ch}
	go func() {
		m, err := selfupdate.Fetch(ctx, client, manifestURL)
		if err != nil {
			ch <- nil
			return
		}
		entry := CacheEntry{
			CheckedAt:       time.Now(),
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

// WriteCache serialises entry to the cache file at path (0600).
func WriteCache(path string, entry CacheEntry) error {
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
