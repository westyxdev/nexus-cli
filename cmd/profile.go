package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/auth"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
)

var profileCmd = &cobra.Command{
	Use:   "profile",
	Short: "Manage authentication profiles",
}

var profileListCmd = &cobra.Command{
	Use:   "list",
	Short: "List configured profiles",
	Args:  noArgs("westyx profile list takes no arguments"),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, err := config.Open()
		if err != nil {
			return err
		}
		format, _ := cmd.Flags().GetString("format")
		return RunProfileList(store.Dir(), os.Stdout, format)
	},
}

var profileUseCmd = &cobra.Command{
	Use:   "use <name>",
	Short: "Switch the active profile",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, err := config.Open()
		if err != nil {
			return err
		}
		quiet, _ := cmd.Flags().GetBool("quiet")
		return RunProfileUse(store.Dir(), args[0], os.Stdout, quiet)
	},
}

var profileDeleteCmd = &cobra.Command{
	Use:   "delete <name>",
	Short: "Delete a profile and its Developer WIF credentials",
	Args:  exactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := config.ValidateProfileName(args[0]); err != nil {
			return clierror.ErrUsage(err.Error())
		}
		targetStore, err := config.OpenProfile(args[0])
		if err != nil {
			return err
		}
		var revoke func(context.Context, string) error
		bt, endpointOverride, _, _, _, _, btErr := newBaseTransportForStore(cmd.Context(), cmd, targetStore)
		if btErr != nil {
			fmt.Fprintf(os.Stderr, "⚠ Could not initialize HTTP transport for server revocation (%v) - deleting local profile.\n", btErr)
		} else {
			defer bt.Close() //nolint:errcheck
			ep, epErr := endpoint.ResolveWithClient(endpointOverride, &http.Client{Transport: bt.RoundTripper()})
			if epErr != nil {
				fmt.Fprintf(os.Stderr, "⚠ Could not resolve endpoint for server revocation (%v) - deleting local profile.\n", epErr)
			} else {
				bt.RegisterAuthHost(ep.KeycloakIssuer)
				hc := &http.Client{Transport: bt.RoundTripper(), Timeout: 10 * time.Second}
				revoke = func(ctx context.Context, refreshToken string) error {
					return auth.Revoke(ctx, hc, ep, refreshToken)
				}
			}
		}
		quiet, _ := cmd.Flags().GetBool("quiet")
		return RunProfileDeleteWithRevoke(cmd.Context(), targetStore.Dir(), args[0], os.Stdout, quiet, revoke)
	},
}

func init() {
	profileCmd.AddCommand(profileListCmd, profileUseCmd, profileDeleteCmd)
	rootCmd.AddCommand(profileCmd)
}

// RunProfileList renders all configured profiles in table, json, or plain format.
func RunProfileList(configDir string, out io.Writer, format string) error {
	store, err := config.OpenAt(configDir)
	if err != nil {
		return err
	}
	profiles, err := store.ListProfiles()
	if err != nil {
		return err
	}

	switch format {
	case "json":
		return json.NewEncoder(out).Encode(profiles)
	case "plain":
		return profileListPlain(profiles, out)
	default:
		return profileListTable(profiles, out)
	}
}

func profileTenantName(p config.ProfileSummary) string {
	if p.Tenant == nil {
		return ""
	}
	return p.Tenant.Name
}

func profileActiveMarker(active bool, inactive string) string {
	if active {
		return "*"
	}
	return inactive
}

func profileListPlain(profiles []config.ProfileSummary, out io.Writer) error {
	for _, p := range profiles {
		fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\n",
			profileActiveMarker(p.Active, " "), p.Name, p.UserEmail, profileTenantName(p), p.Endpoint)
	}
	return nil
}

func profileListTable(profiles []config.ProfileSummary, out io.Writer) error {
	if len(profiles) == 0 {
		fmt.Fprintln(out, "No profiles configured. Run `westyx login` to authenticate.")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ACTIVE\tNAME\tUSER\tTENANT\tENDPOINT")
	for _, p := range profiles {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			profileActiveMarker(p.Active, ""), p.Name, p.UserEmail, profileTenantName(p), p.Endpoint)
	}
	return tw.Flush()
}

// RunProfileUse sets active_profile to name.
func RunProfileUse(configDir, name string, out io.Writer, quiet bool) error {
	if err := config.ValidateProfileName(name); err != nil {
		return clierror.ErrUsage(err.Error())
	}
	store, err := config.OpenAt(configDir)
	if err != nil {
		return err
	}
	if err := store.SetActiveProfile(name); err != nil {
		return clierror.ErrUsage(err.Error())
	}
	if !quiet {
		fmt.Fprintf(out, "✓ Active profile set to %q.\n", name)
	}
	return nil
}

// RunProfileDelete deletes a profile and its Developer WIF credentials without server revocation.
func RunProfileDelete(configDir, name string, out io.Writer, quiet bool) error {
	return RunProfileDeleteWithRevoke(context.Background(), configDir, name, out, quiet, nil)
}

// RunProfileDeleteWithRevoke revokes the profile's offline refresh token (if
// available), deletes the profile from config.json, and clears its entries from
// dev-credentials.json.
func RunProfileDeleteWithRevoke(ctx context.Context, configDir, name string, out io.Writer, quiet bool, revoke func(context.Context, string) error) error {
	if err := config.ValidateProfileName(name); err != nil {
		return clierror.ErrUsage(err.Error())
	}
	rootStore, err := config.OpenAt(configDir)
	if err != nil {
		return err
	}
	hasProfile, err := rootStore.HasProfile(name)
	if err != nil {
		return err
	}
	if !hasProfile {
		return clierror.ErrUsage(fmt.Sprintf("profile %q does not exist", name))
	}

	targetStore, err := config.OpenAtProfile(configDir, name)
	if err != nil {
		return err
	}
	cfg, err := targetStore.Load()
	if err != nil {
		return err
	}

	var revokeErr error
	if cfg.Auth.RefreshToken != "" && revoke != nil {
		revokeErr = revoke(ctx, cfg.Auth.RefreshToken)
	}

	activeBefore, _ := rootStore.ActiveProfile()
	if err := rootStore.DeleteProfile(name); err != nil {
		return clierror.ErrUsage(err.Error())
	}
	if err := clearProfileDevCreds(configDir, name); err != nil {
		return err
	}
	if err := removeProfileTunnelFiles(configDir, name); err != nil {
		return err
	}
	activeAfter, _ := rootStore.ActiveProfile()

	if revokeErr != nil {
		fmt.Fprintf(out, "⚠ The session for %q could not be revoked at the server (%v) - local profile removed.\n", name, revokeErr)
	}
	if !quiet {
		if activeBefore == name && activeAfter != "" {
			fmt.Fprintf(out, "✓ Deleted profile %q. Active profile is now %q.\n", name, activeAfter)
		} else {
			fmt.Fprintf(out, "✓ Deleted profile %q.\n", name)
		}
	}
	return nil
}

func removeProfileTunnelFiles(configDir, profile string) error {
	certPath, keyPath, caPath, err := config.ProfileTunnelCertPathsAt(configDir, profile)
	if err != nil {
		return err
	}
	dir := filepath.Dir(certPath)
	for _, p := range []string{
		certPath,
		keyPath,
		caPath,
		filepath.Join(dir, "client.pem"),
		filepath.Join(dir, ".rotate.lock"),
	} {
		if rmErr := os.Remove(p); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			return fmt.Errorf("remove tunnel file %s: %w", p, rmErr)
		}
	}
	if rmErr := os.Remove(dir); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
		// Leave non-empty directories (e.g. user-placed files) untouched.
		return nil
	}
	return nil
}
