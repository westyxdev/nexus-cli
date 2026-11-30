package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/selfupdate"
	"github.com/westyxdev/nexus-cli/internal/semverx"
	"github.com/westyxdev/nexus-cli/internal/termx"
)

var upgradeCmd = &cobra.Command{
	Use:   "upgrade",
	Short: "Upgrade the westyx CLI to a newer version",
	RunE:  runUpgrade,
}

func init() {
	upgradeCmd.Flags().Bool("check", false, "Check for updates without downloading")
	upgradeCmd.Flags().Bool("force", false, "Upgrade even when installed via a package manager")
	upgradeCmd.Flags().String("version", "", "Target version (vX.Y.Z or vX.Y)")
	upgradeCmd.Flags().String("channel", "stable", "Release channel: stable, beta, dev")
	rootCmd.AddCommand(upgradeCmd)
}

func runUpgrade(cmd *cobra.Command, _ []string) error {
	check, _ := cmd.Flags().GetBool("check")
	force, _ := cmd.Flags().GetBool("force")
	version, _ := cmd.Flags().GetString("version")
	channel, _ := cmd.Flags().GetString("channel")

	origin := os.Getenv("WESTYX_UPDATE_URL")
	if origin == "" {
		origin = selfupdate.DefaultOrigin
	}

	if check {
		ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Second)
		defer cancel()
		return RunUpgradeCheck(ctx, cmd.OutOrStdout(), http.DefaultClient, origin, rootCmd.Version, version, channel)
	}

	execPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	execPath, err = filepath.EvalSymlinks(execPath)
	if err != nil {
		return fmt.Errorf("resolve symlinks: %w", err)
	}

	managed := selfupdate.DetectManaged(execPath)

	ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
	defer cancel()

	progress := io.Discard
	if termx.IsTerminal(os.Stderr) {
		progress = os.Stderr
	}

	return RunUpgrade(ctx, cmd.OutOrStdout(), os.Stdin, progress, http.DefaultClient, UpgradeParams{
		Origin:         origin,
		RunningVersion: rootCmd.Version,
		ExecPath:       execPath,
		Version:        version,
		Channel:        channel,
		Managed:        managed,
		Force:          force,
		Interactive:    termx.IsTerminal(os.Stdin),
	})
}

// RunUpgradeCheck fetches the relevant version manifest, compares it to
// runningVersion, and prints a summary to out. Exits 0; never mutates the binary.
//
// version can be "", "vX.Y.Z", or "vX.Y". channel is "stable", "beta", or "dev".
// origin is the distribution base URL (WESTYX_UPDATE_URL or DefaultOrigin).
func RunUpgradeCheck(ctx context.Context, out io.Writer, client *http.Client, origin, runningVersion, version, channel string) error {
	url, prefix := selfupdate.ManifestURL(origin, version, channel)

	m, err := selfupdate.Fetch(ctx, client, url)
	if err != nil {
		return fmt.Errorf("fetch manifest: %w", err)
	}

	if prefix != "" && !strings.HasPrefix(m.Version, prefix) {
		return fmt.Errorf("no v%s available in %s channel. Latest %s: v%s",
			version, channel, channel, m.Version)
	}

	fmt.Fprintf(out, "Running:  %s\n", runningVersion)
	fmt.Fprintf(out, "Latest:   %s (%s)\n", m.Version, m.Channel)

	cmp := semverx.Compare(runningVersion, m.Version)
	switch {
	case cmp < 0:
		fmt.Fprintf(out, "Update available. Run: westyx upgrade\n")
	case cmp > 0:
		fmt.Fprintf(out, "You are running a newer version than the latest %s release.\n", m.Channel)
	default:
		fmt.Fprintf(out, "Up to date.\n")
	}
	return nil
}

// UpgradeParams groups the value and flag parameters for RunUpgrade.
//
// Origin is the distribution base URL (WESTYX_UPDATE_URL or DefaultOrigin).
// RunningVersion is the currently-installed version; ExecPath is the binary to
// replace. Version can be "", "vX.Y.Z", or "vX.Y"; Channel is "stable", "beta",
// or "dev". Managed indicates a package-manager install, Force bypasses the
// managed-install refusal and downgrade prompt, and Interactive signals a TTY.
type UpgradeParams struct {
	Origin         string
	RunningVersion string
	ExecPath       string
	Version        string
	Channel        string
	Managed        bool
	Force          bool
	Interactive    bool
}

// RunUpgrade performs the full self-upgrade: resolves manifest, downloads and
// verifies the archive, extracts the binary, and atomically replaces execPath.
//
// in is used only when a downgrade confirmation prompt is required.
// p.Interactive signals whether stdin is a TTY; non-interactive + downgrade without p.Force → exit 2.
// p.Managed indicates whether the binary was installed by a package manager.
// p.Force bypasses the managed-install refusal and the downgrade prompt.
// progress receives download progress bytes; pass io.Discard for no output.
func RunUpgrade(ctx context.Context, out io.Writer, in io.Reader, progress io.Writer, client *http.Client, p UpgradeParams) error {
	if p.Managed && !p.Force {
		return &clierror.CLIError{Code: 1, Msg: "This binary is managed by a package manager. " +
			"Use your package manager to upgrade, or pass --force to override."}
	}

	m, err := upgradeFetchManifest(ctx, client, p.Origin, p.Version, p.Channel)
	if err != nil {
		return err
	}

	decision := selfupdate.ClassifyUpgrade(p.RunningVersion, m.Version, selfupdate.VersionForm(p.Version))
	proceed, err := upgradeConfirmDecision(out, in, decision, p, m.Version)
	if err != nil {
		return err
	}
	if !proceed {
		return nil
	}

	if err := upgradeInstall(ctx, client, progress, m, p.ExecPath); err != nil {
		return err
	}

	fmt.Fprintf(out, "westyx upgraded: %s → %s\n", p.RunningVersion, m.Version)
	return nil
}

// upgradeFetchManifest resolves the manifest URL for the requested version and
// channel, fetches it, and validates the channel prefix. A not-found error on
// an exact version is mapped to a friendly CLIError.
func upgradeFetchManifest(ctx context.Context, client *http.Client, origin, version, channel string) (*selfupdate.Manifest, error) {
	url, prefix := selfupdate.ManifestURL(origin, version, channel)
	m, err := selfupdate.Fetch(ctx, client, url)
	if err != nil {
		if errors.Is(err, selfupdate.ErrNotFound) && selfupdate.VersionForm(version) == selfupdate.FormExact {
			v := version
			if v != "" && v[0] != 'v' {
				v = "v" + v
			}
			return nil, &clierror.CLIError{Code: 1, Msg: fmt.Sprintf("✗ Version %s not found.", v)}
		}
		return nil, fmt.Errorf("fetch manifest: %w", err)
	}

	if prefix != "" && !strings.HasPrefix(m.Version, prefix) {
		return nil, fmt.Errorf("no v%s available in %s channel. Latest %s: v%s",
			version, channel, channel, m.Version)
	}
	return m, nil
}

// upgradeConfirmDecision handles the pre-install decision: it prints the
// informational messages for the up-to-date and channel-edge cases, and
// prompts for confirmation on a downgrade. It returns proceed=true when the
// install should continue (DecisionProceed or a confirmed/forced downgrade).
func upgradeConfirmDecision(out io.Writer, in io.Reader, decision selfupdate.Decision, p UpgradeParams, latest string) (bool, error) {
	switch decision {
	case selfupdate.DecisionAlreadyUpToDate:
		fmt.Fprintf(out, "Already up to date (%s).\n", p.RunningVersion)
		return false, nil

	case selfupdate.DecisionChannelEdge:
		fmt.Fprintf(out, "Channel %s latest (v%s) is older than the running version (%s).\n",
			p.Channel, latest, p.RunningVersion)
		fmt.Fprintf(out, "To install anyway: westyx upgrade --version v%s --force\n", latest)
		return false, nil

	case selfupdate.DecisionDowngradePrompt:
		if !p.Force {
			if !p.Interactive {
				return false, clierror.ErrUsage(
					"downgrade requires --force in non-interactive mode")
			}
			fmt.Fprintf(out, "v%s is older than the running version (%s). Install anyway? [y/N]: ",
				latest, p.RunningVersion)
			scanner := bufio.NewScanner(in)
			scanner.Scan()
			answer := strings.TrimSpace(scanner.Text())
			if strings.ToLower(answer) != "y" {
				fmt.Fprintln(out, "Not installed.")
				return false, nil
			}
		}
	}

	// DecisionProceed or confirmed downgrade - proceed with install.
	return true, nil
}

// upgradeInstall downloads and verifies the platform archive, extracts the
// binary, and atomically replaces execPath, clearing the macOS quarantine
// attribute afterwards.
func upgradeInstall(ctx context.Context, client *http.Client, progress io.Writer, m *selfupdate.Manifest, execPath string) error {
	p, err := selfupdate.FindPlatform(m, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return fmt.Errorf("unsupported platform: %w", err)
	}

	archive, err := selfupdate.DownloadVerify(ctx, client, p.DownloadURL, p.ChecksumSHA256, progress)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}

	binary, err := selfupdate.ExtractBinary(archive, p.DownloadURL)
	if err != nil {
		return fmt.Errorf("extract: %w", err)
	}

	if err := selfupdate.ApplyBinary(binary, execPath); err != nil {
		return fmt.Errorf("apply update: %w", err)
	}

	if runtime.GOOS == "darwin" {
		exec.Command("xattr", "-d", "com.apple.quarantine", execPath).Run() //nolint:errcheck
	}
	return nil
}
