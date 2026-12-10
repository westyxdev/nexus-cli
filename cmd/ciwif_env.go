package cmd

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/ciwif"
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

func newCIWIFResourceEnv(cmd *cobra.Command, serviceURL string) (*Env, ResourceAPI, ResourceDeleter, error) {
	debug, _ := cmd.Flags().GetBool("debug")
	var rt http.RoundTripper = http.DefaultTransport
	if httpdebug.Enabled(debug) {
		rt = &httpdebug.Transport{Inner: rt, Out: os.Stderr}
	}
	hc := &http.Client{Transport: rt, Timeout: 30 * time.Second}

	var sc *ciwif.ServiceClient
	if apiKey := strings.TrimSpace(os.Getenv("WESTYX_API_KEY")); apiKey != "" {
		validatedURL, err := ciwif.ValidateServiceURL(serviceURL)
		if err != nil {
			return nil, nil, nil, err
		}
		sc = ciwif.NewAPIKeyServiceClient(validatedURL, apiKey, hc)
	} else {
		oidcToken, _, err := ciwif.DetectOIDCToken(cmd.Context(), hc, "", nil)
		if err != nil {
			return nil, nil, nil, err
		}
		res, err := ciwif.ExchangeToken(cmd.Context(), hc, serviceURL, oidcToken)
		if err != nil {
			return nil, nil, nil, err
		}
		sc = ciwif.NewServiceClient(serviceURL, res, hc)
	}
	sc.SetVersion(rootCmd.Version)

	format, _ := cmd.Flags().GetString("format")
	quiet, _ := cmd.Flags().GetBool("quiet")
	env := &Env{
		ProjectID: "wif-project",
		Format:    format,
		Quiet:     quiet,
		Out:       os.Stdout,
		Err:       os.Stderr,
	}
	return env, sc, sc, nil
}

// runWIFToken executes `westyx wif token`, printing a short-lived Nexus session JWT exchanged from a CI/CD OIDC token.
func runWIFToken(ctx context.Context, cmd *cobra.Command, serviceURL, oidcToken, audience string) error {
	if strings.TrimSpace(serviceURL) == "" {
		serviceURL = strings.TrimSpace(os.Getenv("WESTYX_SERVICE_URL"))
	}
	debug, _ := cmd.Flags().GetBool("debug")
	var rt http.RoundTripper = http.DefaultTransport
	if httpdebug.Enabled(debug) {
		rt = &httpdebug.Transport{Inner: rt, Out: os.Stderr}
	}
	hc := &http.Client{Transport: rt, Timeout: 30 * time.Second}

	if strings.TrimSpace(oidcToken) == "" {
		var err error
		oidcToken, _, err = ciwif.DetectOIDCToken(ctx, hc, audience, nil)
		if err != nil {
			return err
		}
	}
	res, err := ciwif.ExchangeToken(ctx, hc, serviceURL, oidcToken)
	if err != nil {
		return err
	}
	format, _ := cmd.Flags().GetString("format")
	return renderWIFTokenOutput(cmd.OutOrStdout(), format, res)
}
