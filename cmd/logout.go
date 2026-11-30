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
		store, err := config.Open()
		if err != nil {
			return err
		}
		configDir := store.Path()[:len(store.Path())-len("/config.json")]
		endpointOverride, _ := cmd.Flags().GetString("endpoint")
		if endpointOverride == "" {
			endpointOverride = os.Getenv("WESTYX_ENDPOINT")
		}
		ep, err := endpoint.Resolve(endpointOverride)
		if err != nil {
			return err
		}
		hc := &http.Client{Timeout: 10 * time.Second}
		revoke := func(ctx context.Context, refreshToken string) error {
			return auth.Revoke(ctx, hc, ep, refreshToken)
		}
		return RunLogout(cmd.Context(), configDir, os.Stdout, quiet, revoke)
	},
}

func init() {
	rootCmd.AddCommand(logoutCmd)
}

// RunLogout is the testable entry point for westyx logout.
// RunLogout ends the session and leaves nothing of the account behind, since
// switching accounts is logout then login: the offline token is revoked at
// Keycloak, and the login, the active tenant/project/environment and the
// Developer WIF sessions - live bearer credentials of this user - are removed.
// A failed revocation still clears everything locally, and says so.
func RunLogout(ctx context.Context, configDir string, out io.Writer, quiet bool, revoke func(context.Context, string) error) error {
	if os.Getenv("WESTYX_TOKEN") != "" {
		return clierror.ErrUsage("WESTYX_TOKEN is set - 'westyx logout' is disabled. Unset WESTYX_TOKEN to manage credentials interactively.")
	}

	store, err := config.OpenAt(configDir)
	if err != nil {
		return err
	}
	cfg, err := store.Load()
	if err != nil {
		return err
	}

	var revokeErr error
	if cfg.Auth.RefreshToken != "" && revoke != nil {
		revokeErr = revoke(ctx, cfg.Auth.RefreshToken)
	}

	cfg.Auth = config.AuthConfig{}
	cfg.Context = config.ContextConfig{}
	if err := store.Save(cfg); err != nil {
		return err
	}
	for _, p := range []string{devcreds.Path(configDir), devcreds.LegacyPath(configDir)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove Developer WIF credentials: %w", err)
		}
	}

	if revokeErr != nil {
		fmt.Fprintf(out, "⚠ The session could not be revoked at the server (%v) - local credentials are removed, but the login stays valid there until it expires.\n", revokeErr)
	}
	if !quiet {
		fmt.Fprintln(out, "✓ Logged out: login, active context and Developer WIF credentials removed.")
	}
	return nil
}
