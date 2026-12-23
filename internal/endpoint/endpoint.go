package endpoint

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	defaultAPIBase        = "https://api.westyx.dev"
	defaultKeycloakIssuer = "https://auth.westyx.dev/realms/westyx-nexus-prod"
	devKeycloakIssuer     = "https://auth.westyx.cloud/realms/westyx-nexus-dev"
	defaultOAuthClientID  = "nexus-api"
	discoveryTimeout      = 2 * time.Second
)

type Config struct {
	APIBase        string
	KeycloakIssuer string
	OAuthClientID  string
}

type versionDiscovery struct {
	KeycloakIssuer string `json:"keycloak_issuer"`
	OAuthClientID  string `json:"oauth_client_id"`
}

// ResolveAPIBase returns the normalized API base URL without making any network
// calls. Used by offline inspection commands such as `westyx whoami`.
func ResolveAPIBase(override string) string {
	if trimmed := strings.TrimRight(strings.TrimSpace(override), "/"); trimmed != "" {
		return trimmed
	}
	return defaultAPIBase
}

// Resolve returns the endpoint configuration using a default HTTP client.
func Resolve(override string) (Config, error) {
	return ResolveWithClient(override, nil)
}

// ResolveWithClient returns the endpoint configuration, using hc (when non-nil)
// to query GET <APIBase>/v1/version so custom Root CAs and wxnet tunnels apply.
// WESTYX_KEYCLOAK_ISSUER and WESTYX_OAUTH_CLIENT_ID explicitly override the
// resolved OAuth settings.
func ResolveWithClient(override string, hc *http.Client) (Config, error) {
	cfg := Config{
		APIBase:        ResolveAPIBase(override),
		KeycloakIssuer: defaultKeycloakIssuer,
		OAuthClientID:  defaultOAuthClientID,
	}
	if strings.TrimSpace(override) != "" {
		if strings.Contains(cfg.APIBase, ".westyx.cloud") {
			cfg.KeycloakIssuer = devKeycloakIssuer
		}
		if iss, cid := discoverAuth(cfg.APIBase, hc); iss != "" {
			cfg.KeycloakIssuer = iss
			if cid != "" {
				cfg.OAuthClientID = cid
			}
		}
	}
	if iss := strings.TrimSpace(os.Getenv("WESTYX_KEYCLOAK_ISSUER")); iss != "" {
		cfg.KeycloakIssuer = strings.TrimRight(iss, "/")
	}
	if cid := strings.TrimSpace(os.Getenv("WESTYX_OAUTH_CLIENT_ID")); cid != "" {
		cfg.OAuthClientID = cid
	}
	return cfg, nil
}

func discoverAuth(apiBase string, base *http.Client) (issuer, clientID string) {
	hc := &http.Client{Timeout: discoveryTimeout}
	if base != nil {
		hc.Transport = base.Transport
	}
	resp, err := hc.Get(apiBase + "/v1/version")
	if err != nil {
		return "", ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", ""
	}
	var v versionDiscovery
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return "", ""
	}
	return strings.TrimRight(strings.TrimSpace(v.KeycloakIssuer), "/"), strings.TrimSpace(v.OAuthClientID)
}
