package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/updatecheck"
)

func TestRegisterPostRunE_SkipsNagWhenCachedEntryFailed(t *testing.T) {
	prevVersion := rootCmd.Version
	rootCmd.Version = "0.5.0"
	defer func() {
		rootCmd.Version = prevVersion
		updateChecker = nil
		cachedEntry = nil
		updateCachePath = ""
	}()

	cachedEntry = &updatecheck.CacheEntry{
		CheckedAt:     time.Now().UTC(),
		LatestVersion: "0.9.0",
		Failed:        true,
	}

	var errBuf bytes.Buffer
	dummy := &cobra.Command{Use: "dummy"}
	dummy.SetErr(&errBuf)

	require.NoError(t, registerPostRunE(dummy, nil))
	assert.Empty(t, errBuf.String(), "failed cache entry must not emit upgrade nag line")
}

func TestRegisterPostRunE_WritesNegativeCacheOnTimeout(t *testing.T) {
	prevVersion := rootCmd.Version
	rootCmd.Version = "0.5.0"
	defer func() {
		rootCmd.Version = prevVersion
		updateChecker = nil
		cachedEntry = nil
		updateCachePath = ""
	}()

	blocker := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-blocker
	}))

	cachePath := filepath.Join(t.TempDir(), "westyx", "cache", "version-check.json")
	prev := &updatecheck.CacheEntry{
		CheckedAt:       time.Now().Add(-48 * time.Hour),
		LatestVersion:   "0.9.0",
		DeprecatedBelow: "0.4.0",
	}

	ctx, cancel := context.WithCancel(context.Background())
	checker := updatecheck.StartChecker(ctx, srv.Client(), srv.URL+"/manifest.json", cachePath, prev)
	defer func() {
		cancel()
		close(blocker)
		checker.Wait(time.Now().Add(2 * time.Second))
		srv.Close()
	}()

	cachedEntry = prev
	updateCachePath = cachePath
	updateDeadline = time.Now().Add(-1 * time.Millisecond) // already expired
	updateChecker = checker

	var errBuf bytes.Buffer
	dummy := &cobra.Command{Use: "dummy"}
	dummy.SetErr(&errBuf)

	require.NoError(t, registerPostRunE(dummy, nil))
	assert.Empty(t, errBuf.String(), "timed-out fetch must not emit upgrade nag line")

	got, err := updatecheck.ReadCache(cachePath)
	require.NoError(t, err)
	assert.True(t, got.Failed)
	assert.True(t, updatecheck.IsFresh(*got, time.Now()))
	assert.Equal(t, "0.9.0", got.LatestVersion)
	assert.Equal(t, "0.4.0", got.DeprecatedBelow)
}

func TestRegisterPostRunE_SlowCommandDoesNotOverwriteSucceededFetch(t *testing.T) {
	prevVersion := rootCmd.Version
	rootCmd.Version = "0.5.0"
	defer func() {
		rootCmd.Version = prevVersion
		updateChecker = nil
		cachedEntry = nil
		updateCachePath = ""
	}()

	manifest := []byte(`{"manifest_version":1,"channel":"stable","version":"0.9.0","deprecated_below":"0.4.0","platforms":[]}`)
	sum := sha256Hex(manifest)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = w.Write(manifest)
		case "/manifest.json.sha256":
			_, _ = w.Write([]byte(sum))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "westyx", "cache", "version-check.json")
	checker := updatecheck.StartChecker(context.Background(), srv.Client(), srv.URL+"/manifest.json", cachePath, nil)

	// Wait until the fetch goroutine has definitely completed and populated cachePath.
	require.Eventually(t, func() bool {
		entry, err := updatecheck.ReadCache(cachePath)
		return err == nil && entry.LatestVersion == "0.9.0"
	}, 2*time.Second, 5*time.Millisecond)

	// Simulate a command (like interactive login) whose runtime exceeded the 2s budget.
	updateCachePath = cachePath
	updateDeadline = time.Now().Add(-5 * time.Second)
	updateChecker = checker

	var errBuf bytes.Buffer
	dummy := &cobra.Command{Use: "login"}
	dummy.SetErr(&errBuf)

	require.NoError(t, registerPostRunE(dummy, nil))
	assert.Contains(t, errBuf.String(), "0.9.0")

	got, err := updatecheck.ReadCache(cachePath)
	require.NoError(t, err)
	assert.False(t, got.Failed, "slow command must not overwrite completed fetch with negative cache")
	assert.Equal(t, "0.9.0", got.LatestVersion)
}

func TestRegisterDeprecationWarning_HonorsPreservedDeprecatedBelowWhenFailed(t *testing.T) {
	cfgRoot := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgRoot)
	t.Setenv("HOME", cfgRoot)

	prevVersion := rootCmd.Version
	rootCmd.Version = "0.3.0"
	defer func() { rootCmd.Version = prevVersion }()

	cachePath, err := versionCachePath()
	require.NoError(t, err)
	require.NoError(t, updatecheck.WriteNegativeCache(cachePath, &updatecheck.CacheEntry{
		LatestVersion:   "0.9.0",
		DeprecatedBelow: "0.4.0",
	}, time.Now()))

	var errBuf bytes.Buffer
	dummy := &cobra.Command{Use: "dummy"}
	dummy.SetErr(&errBuf)

	registerDeprecationWarning(dummy)
	assert.Contains(t, errBuf.String(), "deprecated")
}

func TestResolveEndpointOverride_Precedence(t *testing.T) {
	store, err := config.OpenAt(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, store.Save(&config.Config{Endpoint: "https://saved.corp.internal"}))

	newCmd := func(flagVal string) *cobra.Command {
		c := &cobra.Command{Use: "test"}
		c.Flags().String("endpoint", "", "")
		if flagVal != "" {
			require.NoError(t, c.Flags().Set("endpoint", flagVal))
		}
		return c
	}

	t.Run("flag wins over env and config", func(t *testing.T) {
		t.Setenv("WESTYX_ENDPOINT", "https://env.corp.internal")
		got := resolveEndpointOverride(newCmd("https://flag.corp.internal"), store)
		assert.Equal(t, "https://flag.corp.internal", got)
	})

	t.Run("env wins over config", func(t *testing.T) {
		t.Setenv("WESTYX_ENDPOINT", "https://env.corp.internal")
		got := resolveEndpointOverride(newCmd(""), store)
		assert.Equal(t, "https://env.corp.internal", got)
	})

	t.Run("config used when flag and env unset", func(t *testing.T) {
		t.Setenv("WESTYX_ENDPOINT", "")
		got := resolveEndpointOverride(newCmd(""), store)
		assert.Equal(t, "https://saved.corp.internal", got)
	})

	t.Run("empty when all unset", func(t *testing.T) {
		t.Setenv("WESTYX_ENDPOINT", "")
		emptyStore, err := config.OpenAt(t.TempDir())
		require.NoError(t, err)
		got := resolveEndpointOverride(newCmd(""), emptyStore)
		assert.Equal(t, "", got)
	})
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
