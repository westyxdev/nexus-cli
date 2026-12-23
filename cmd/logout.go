package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/auth"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
)

var logoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Clear stored credentials",
	RunE: func(cmd *cobra.Command, args []string) error {
		quiet, _ := cmd.Flags().GetBool("quiet")
		explicitProfile, err := resolveProfile(cmd)
		if err != nil {
			return err
		}
		store, err := config.OpenProfile(explicitProfile)
		if err != nil {
			return err
		}
		profileName, err := store.ProfileName()
		if err != nil {
			return err
		}
		store, err = config.OpenProfile(profileName)
		if err != nil {
			return err
		}
		configDir := store.Dir()
		var revoke func(context.Context, string) error
		bt, endpointOverride, _, _, _, _, btErr := newBaseTransportForStore(cmd.Context(), cmd, store)
		if btErr != nil {
			fmt.Fprintf(os.Stderr, "⚠ Could not initialize HTTP transport for server revocation (%v) - clearing local credentials.\n", btErr)
		} else {
			defer bt.Close() //nolint:errcheck
			ep, epErr := endpoint.ResolveWithClient(endpointOverride, &http.Client{Transport: bt.RoundTripper()})
			if epErr != nil {
				fmt.Fprintf(os.Stderr, "⚠ Could not resolve endpoint for server revocation (%v) - clearing local credentials.\n", epErr)
			} else {
				bt.RegisterAuthHost(ep.KeycloakIssuer)
				hc := &http.Client{Transport: bt.RoundTripper(), Timeout: 10 * time.Second}
				revoke = func(ctx context.Context, refreshToken string) error {
					return auth.Revoke(ctx, hc, ep, refreshToken)
				}
			}
		}
		return RunLogoutProfile(cmd.Context(), configDir, profileName, os.Stdout, quiet, revoke)
	},
}

func init() {
	rootCmd.AddCommand(logoutCmd)
}

// RunLogout is the testable entry point for westyx logout on the active profile.
func RunLogout(ctx context.Context, configDir string, out io.Writer, quiet bool, revoke func(context.Context, string) error) error {
	return RunLogoutProfile(ctx, configDir, "", out, quiet, revoke)
}

// RunLogoutProfile ends the session for the target profile (or active profile
// when profile is empty), clearing its auth, context, and Developer WIF sessions
// while preserving other profiles.
func RunLogoutProfile(ctx context.Context, configDir, profile string, out io.Writer, quiet bool, revoke func(context.Context, string) error) error {
	if os.Getenv("WESTYX_TOKEN") != "" {
		return clierror.ErrUsage("WESTYX_TOKEN is set - 'westyx logout' is disabled. Unset WESTYX_TOKEN to manage credentials interactively.")
	}

	store, err := config.OpenAtProfile(configDir, profile)
	if err != nil {
		return err
	}
	targetProfile, err := store.ProfileName()
	if err != nil {
		return err
	}
	store, err = config.OpenAtProfile(configDir, targetProfile)
	if err != nil {
		return err
	}
	hasProfile, err := store.HasProfile(targetProfile)
	if err != nil {
		return err
	}

	var revokeErr error
	if hasProfile {
		cfg, err := store.Load()
		if err != nil {
			return err
		}
		if cfg.Auth.RefreshToken != "" && revoke != nil {
			revokeErr = revoke(ctx, cfg.Auth.RefreshToken)
		}
		cfg.Auth = config.AuthConfig{}
		cfg.Context = config.ContextConfig{}
		if err := store.Save(cfg); err != nil {
			return err
		}
	}

	if err := clearProfileDevCreds(configDir, targetProfile); err != nil {
		return err
	}

	if revokeErr != nil {
		fmt.Fprintf(out, "⚠ The session could not be revoked at the server (%v) - local credentials are removed, but the login stays valid there until it expires.\n", revokeErr)
	}
	if !quiet {
		fmt.Fprintln(out, "✓ Logged out: login, active context and Developer WIF credentials removed.")
	}
	return nil
}

func clearProfileDevCreds(configDir, profile string) error {
	entries, err := devcreds.Load(configDir)
	if err != nil {
		// Fall back to removing the file on corrupt/legacy format so live tokens never linger on disk.
		for _, p := range []string{devcreds.Path(configDir), devcreds.LegacyPath(configDir)} {
			if rmErr := os.Remove(p); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
				return fmt.Errorf("remove Developer WIF credentials: %w", rmErr)
			}
		}
		return nil
	}

	if entries != nil {
		remaining := devcreds.RemoveByProfile(entries, profile)
		if len(remaining) > 0 {
			return devcreds.Save(configDir, remaining)
		}
		if err := os.Remove(devcreds.Path(configDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove Developer WIF credentials: %w", err)
		}
	}
	if err := os.Remove(devcreds.LegacyPath(configDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove Developer WIF credentials: %w", err)
	}
	return nil
}
