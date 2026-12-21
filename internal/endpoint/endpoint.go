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

// Resolve returns the endpoint configuration. When override is non-empty, it
// replaces APIBase and queries GET <APIBase>/v1/version to discover the
// server's KeycloakIssuer and OAuthClientID (falling back to built-in defaults
// if the server is unreachable or omits those fields). WESTYX_KEYCLOAK_ISSUER
// and WESTYX_OAUTH_CLIENT_ID explicitly override the resolved OAuth settings.
func Resolve(override string) (Config, error) {
	cfg := Config{
		APIBase:        ResolveAPIBase(override),
		KeycloakIssuer: defaultKeycloakIssuer,
		OAuthClientID:  defaultOAuthClientID,
	}
	if strings.TrimSpace(override) != "" {
		if strings.Contains(cfg.APIBase, ".westyx.cloud") {
			cfg.KeycloakIssuer = devKeycloakIssuer
		}
		if iss, cid := discoverAuth(cfg.APIBase); iss != "" {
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

func discoverAuth(apiBase string) (issuer, clientID string) {
	hc := &http.Client{Timeout: discoveryTimeout}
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
