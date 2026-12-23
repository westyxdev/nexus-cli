package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/selfupdate"
	"github.com/westyxdev/nexus-cli/internal/semverx"
	"github.com/westyxdev/nexus-cli/internal/termx"
	"github.com/westyxdev/nexus-cli/internal/updatecheck"
)

var (
	updateChecker   *updatecheck.Checker
	updateDeadline  time.Time
	cachedEntry     *updatecheck.CacheEntry
	updateCachePath string
)

var rootCmd = &cobra.Command{
	Use:   "westyx",
	Short: "Westyx CLI - developer companion for the Westyx platform",
	// Errors and usage are rendered by renderExecuteError, which knows
	// --format and prints the usage block only for a usage error.
	SilenceUsage:  true,
	SilenceErrors: true,
}

func versionCachePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	cacheDir := filepath.Join(dir, "westyx", "cache")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(cacheDir, "version-check.json"), nil
}

func resolveExecPath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}

func Execute(version string) error {
	rootCmd.Version = version
	rootCmd.SetVersionTemplate(plainVersionLine(version))
	executed, err := rootCmd.ExecuteC()
	if err != nil {
		renderExecuteError(executed, err)
	}
	return err
}

// renderExecuteError prints a failed command's error to stderr in the
// requested format, and the usage block only for a usage error. The exit code
// is main's job (clierror.ExitCode).
func renderExecuteError(cmd *cobra.Command, err error) {
	if clierror.IsSilent(err) {
		return
	}
	if cmd == nil {
		cmd = rootCmd
	}
	out := cmd.ErrOrStderr()
	if format, _ := rootCmd.PersistentFlags().GetString("format"); format == "json" {
		// One envelope for every command: both keys always present, so a
		// script can read them without knowing which command failed.
		enc := json.NewEncoder(out)
		enc.Encode(map[string]string{ //nolint:errcheck
			"error":   clierror.Reason(err),
			"message": err.Error(),
		})
		return
	}
	fmt.Fprintln(out, "Error:", err.Error())
	if clierror.ShouldShowUsage(err) {
		fmt.Fprintln(out, cmd.UsageString())
	}
}

func init() {
	registerPersistentFlags()
	// Wrap flag parse errors so main.go exits 2 (usage error) not 1.
	rootCmd.SetFlagErrorFunc(registerFlagErrorFunc)
	rootCmd.PersistentPreRunE = registerPreRunE
	rootCmd.PersistentPostRunE = registerPostRunE
}

func registerPersistentFlags() {
	rootCmd.PersistentFlags().String("tenant", "", "Override active tenant for this command")
	rootCmd.PersistentFlags().String("project", "", "Override active project for this command")
	rootCmd.PersistentFlags().String("profile", "", "Override active profile for this command")
	rootCmd.PersistentFlags().StringP("format", "f", "table", "Output format: table, json, plain")
	rootCmd.PersistentFlags().BoolP("quiet", "q", false, "Suppress non-essential output")
	rootCmd.PersistentFlags().String("endpoint", "", "Override API endpoint")
	rootCmd.PersistentFlags().String("hub-url", "", "Override wxnet hub WebSocket URL (also WESTYX_HUB_URL)")
	rootCmd.PersistentFlags().Bool("no-browser", false, "Force Device Flow authentication")
	rootCmd.PersistentFlags().Bool("debug", false, "Trace HTTP requests to stderr (also WESTYX_DEBUG=1)")
}

func registerFlagErrorFunc(_ *cobra.Command, err error) error {
	return clierror.ErrInvocation(err.Error())
}

func registerPreRunE(cmd *cobra.Command, _ []string) error {
	registerDeprecationWarning(cmd)
	registerBackgroundFetch(cmd)
	return nil
}

func registerDeprecationWarning(cmd *cobra.Command) {
	// Deprecation warning: evaluated from cache on every invocation, not TTY-gated.
	if cachePath, err := versionCachePath(); err == nil {
		if entry, err := updatecheck.ReadCache(cachePath); err == nil {
			if updatecheck.IsDeprecated(rootCmd.Version, entry.DeprecatedBelow) {
				cmd.PrintErrln("✗ This version of westyx is deprecated. Please upgrade immediately.")
			}
		}
	}
}

func registerBackgroundFetch(cmd *cobra.Command) {
	updateChecker = nil
	cachedEntry = nil
	updateCachePath = ""

	opts := updatecheck.FetchOptions{
		IsTTY:         termx.IsTerminal(os.Stdout),
		NoUpdateCheck: os.Getenv("WESTYX_NO_UPDATE_CHECK") != "",
		ClosedNetwork: updatecheck.IsClosedNetwork(os.Getenv("WESTYX_CLOSED_NETWORK")),
		HasToken:      os.Getenv("WESTYX_TOKEN") != "",
		HasUpdateURL:  os.Getenv("WESTYX_UPDATE_URL") != "",
		CmdName:       cmd.Name(),
	}
	// Short-circuit before touching config.json when local gates already skip fetching.
	if !updatecheck.ShouldFetch(opts) {
		return
	}
	if !opts.HasUpdateURL {
		profile, _ := resolveProfile(cmd)
		store, _ := config.OpenProfile(profile)
		opts.Endpoint = resolveEndpointOverride(cmd, store)
		if !updatecheck.ShouldFetch(opts) {
			return
		}
	}
	cachePath, err := versionCachePath()
	if err != nil {
		return
	}
	existing, _ := updatecheck.ReadCache(cachePath)
	if existing != nil {
		cachedEntry = existing
	}
	updateCachePath = cachePath
	// Only fetch if cache is stale or missing.
	if existing == nil || !updatecheck.IsFresh(*existing, time.Now()) {
		registerStartFetch(cmd, cachePath, existing)
	}
}

func registerStartFetch(cmd *cobra.Command, cachePath string, prev *updatecheck.CacheEntry) {
	origin := os.Getenv("WESTYX_UPDATE_URL")
	if origin == "" {
		origin = selfupdate.DefaultOrigin
	}
	manifestURL := updatecheck.StableManifestURL(origin)
	updateDeadline = time.Now().Add(2 * time.Second)
	client := &http.Client{Timeout: updatecheck.FetchTimeout}
	updateChecker = updatecheck.StartChecker(cmd.Context(), client, manifestURL, cachePath, prev)
}

func registerPostRunE(cmd *cobra.Command, _ []string) error {
	defer closeActiveBaseTransport()
	var entry *updatecheck.CacheEntry
	fetched := updateChecker != nil

	if fetched {
		// Harvest the goroutine result within the remaining 2s budget.
		entry = updateChecker.Wait(updateDeadline)
		updateChecker = nil
	}

	prev := cachedEntry
	cachePath := updateCachePath
	cachedEntry = nil
	updateCachePath = ""

	if fetched && entry == nil {
		if cachePath != "" {
			_ = updatecheck.WriteNegativeCache(cachePath, prev, time.Now())
		}
		return nil
	}

	if !fetched {
		entry = prev
	}

	if entry == nil || entry.Failed || semverx.Compare(rootCmd.Version, entry.LatestVersion) >= 0 {
		return nil
	}
	execPath, err := resolveExecPath()
	managed := err == nil && selfupdate.DetectManaged(execPath)
	cmd.PrintErrln(updatecheck.NagLine(entry.LatestVersion, rootCmd.Version, managed, runtime.GOOS))
	return nil
}

// exactArgs wraps cobra.ExactArgs so arg-count violations exit 2 (usage error).
func exactArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.ExactArgs(n)(cmd, args); err != nil {
			return clierror.ErrInvocation(err.Error())
		}
		return nil
	}
}

// maxArgs wraps cobra.MaximumNArgs so arg-count violations exit 2 (usage error).
func maxArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.MaximumNArgs(n)(cmd, args); err != nil {
			return clierror.ErrInvocation(err.Error())
		}
		return nil
	}
}

// noArgs rejects any positional argument with exit 2 (usage error).
// When hint is non-empty, it tells the user which flag to pass instead.
func noArgs(hint string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		if hint != "" {
			return clierror.ErrInvocation(fmt.Sprintf("unexpected argument %q - %s", args[0], hint))
		}
		return clierror.ErrInvocation(fmt.Sprintf("unexpected argument %q - this command takes no positional arguments", args[0]))
	}
}
