package cmd

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/ciwif"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/httpclient"
	"github.com/westyxdev/nexus-cli/internal/httpdebug"
)

// resolveResourceClient returns a CI/CD OIDC WIF ServiceClient when WESTYX_SERVICE_URL is set
// (and WESTYX_TOKEN is unset), otherwise falls back to the standard Admin API client via newEnv.
func resolveResourceClient(cmd *cobra.Command) (*Env, ResourceAPI, ResourceDeleter, error) {
	serviceURL := strings.TrimSpace(os.Getenv("WESTYX_SERVICE_URL"))
	if serviceURL != "" && os.Getenv("WESTYX_TOKEN") == "" {
		return newCIWIFResourceEnv(cmd, serviceURL)
	}
	env, err := newEnv(cmd)
	if err != nil {
		return nil, nil, nil, err
	}
	return env, env.Client, env.Client, nil
}

func newCIWIFClients(ctx context.Context, cmd *cobra.Command) (directHC, nexusHC *http.Client, bt *httpclient.BaseTransport, err error) {
	debug, _ := cmd.Flags().GetBool("debug")
	directRT := http.DefaultTransport
	if httpdebug.Enabled(debug) {
		directRT = &httpdebug.Transport{Inner: directRT, Out: os.Stderr}
	}
	// Keep cloud/CI OIDC token detection on a direct, untunneled HTTP client.
	directHC = &http.Client{Transport: directRT, Timeout: 30 * time.Second}

	var store *config.Store
	if profile, pErr := resolveProfile(cmd); pErr == nil {
		if opened, oErr := config.OpenProfile(profile); oErr == nil {
			store = opened
		}
	}
	bt, _, _, _, _, _, err = newBaseTransportForStore(ctx, cmd, store)
	if err != nil {
		return nil, nil, nil, err
	}
	if bt.HasHubURL() && !bt.HasWorkloadCert() {
		_ = bt.Close()
		return nil, nil, nil, errors.New("CI/CD WIF over wxnet requires an enrolled Tier 2 workload certificate (run 'westyx tunnel enroll')")
	}
	nexusRT := bt.RoundTripper()
	if httpdebug.Enabled(debug) {
		nexusRT = &httpdebug.Transport{Inner: nexusRT, Out: os.Stderr}
	}
	nexusHC = &http.Client{Transport: nexusRT, Timeout: 30 * time.Second}
	return directHC, nexusHC, bt, nil
}

func newCIWIFResourceEnv(cmd *cobra.Command, serviceURL string) (*Env, ResourceAPI, ResourceDeleter, error) {
	directHC, nexusHC, bt, err := newCIWIFClients(cmd.Context(), cmd)
	if err != nil {
		return nil, nil, nil, err
	}

	var sc *ciwif.ServiceClient
	if apiKey := strings.TrimSpace(os.Getenv("WESTYX_API_KEY")); apiKey != "" {
		validatedURL, err := ciwif.ValidateServiceURL(serviceURL)
		if err != nil {
			_ = bt.Close()
			return nil, nil, nil, err
		}
		sc = ciwif.NewAPIKeyServiceClient(validatedURL, apiKey, nexusHC)
	} else {
		oidcToken, _, err := ciwif.DetectOIDCToken(cmd.Context(), directHC, "", nil)
		if err != nil {
			_ = bt.Close()
			return nil, nil, nil, err
		}
		res, err := ciwif.ExchangeToken(cmd.Context(), nexusHC, serviceURL, oidcToken)
		if err != nil {
			_ = bt.Close()
			return nil, nil, nil, err
		}
		sc = ciwif.NewServiceClient(serviceURL, res, nexusHC)
	}
	sc.SetVersion(rootCmd.Version)
	setActiveBaseTransport(bt)

	format, _ := cmd.Flags().GetString("format")
	quiet, _ := cmd.Flags().GetBool("quiet")
	env := &Env{
		ProjectID:     "wif-project",
		Format:        format,
		Quiet:         quiet,
		Out:           os.Stdout,
		Err:           os.Stderr,
		BaseTransport: bt,
	}
	return env, sc, sc, nil
}

// runWIFToken executes `westyx wif token`, printing a short-lived Nexus session JWT exchanged from a CI/CD OIDC token.
func runWIFToken(ctx context.Context, cmd *cobra.Command, serviceURL, oidcToken, audience string) error {
	if strings.TrimSpace(serviceURL) == "" {
		serviceURL = strings.TrimSpace(os.Getenv("WESTYX_SERVICE_URL"))
	}
	directHC, nexusHC, bt, err := newCIWIFClients(ctx, cmd)
	if err != nil {
		return err
	}
	defer bt.Close() //nolint:errcheck

	if strings.TrimSpace(oidcToken) == "" {
		oidcToken, _, err = ciwif.DetectOIDCToken(ctx, directHC, audience, nil)
		if err != nil {
			return err
		}
	}
	res, err := ciwif.ExchangeToken(ctx, nexusHC, serviceURL, oidcToken)
	if err != nil {
		return err
	}
	format, _ := cmd.Flags().GetString("format")
	return renderWIFTokenOutput(cmd.OutOrStdout(), format, res)
}
