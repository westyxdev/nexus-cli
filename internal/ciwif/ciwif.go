package ciwif

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/westyxdev/nexus-cli/internal/clierror"
)

const (
	// DefaultAudience is the default OIDC audience requested from CI/CD identity providers.
	DefaultAudience = "westyx-nexus"

	maxResponseBytes = 1 << 20 // 1 MiB
	mimeJSON         = "application/json"
)

// EnvLookup resolves an environment variable; defaults to os.LookupEnv.
type EnvLookup func(key string) (string, bool)

// ExchangeResult is the response from POST <service-url>/v1/auth/token-exchange.
type ExchangeResult struct {
	SessionToken string `json:"session_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	ServiceKind  string `json:"service_kind"`
	WIFProvider  string `json:"wif_provider"`
	Scope        string `json:"scope,omitempty"`
}

func resolveAudience(audience string, lookup EnvLookup) string {
	if trimmed := strings.TrimSpace(audience); trimmed != "" {
		return trimmed
	}
	if v, ok := lookup("WESTYX_WIF_AUDIENCE"); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return DefaultAudience
}

func readOIDCTokenFile(path string) (string, error) {
	raw, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return "", fmt.Errorf("read WESTYX_OIDC_TOKEN_FILE: %w", err)
	}
	tok := strings.TrimSpace(string(raw))
	if tok == "" {
		return "", errors.New("WESTYX_OIDC_TOKEN_FILE is empty")
	}
	return tok, nil
}

func lookupFirstEnv(lookup EnvLookup, keys ...string) (string, string, bool) {
	for _, k := range keys {
		if v, ok := lookup(k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), k, true
		}
	}
	return "", "", false
}

// DetectOIDCToken discovers a CI/CD or workload OIDC JWT from the environment without interactive login.
// Priority: WESTYX_OIDC_TOKEN -> WESTYX_OIDC_TOKEN_FILE -> GitHub Actions -> CircleCI -> Bitbucket.
// Note: Default Kubernetes SA tokens are never read implicitly; set WESTYX_OIDC_TOKEN_FILE to an audience-bound projected token path.
func DetectOIDCToken(ctx context.Context, hc *http.Client, audience string, lookup EnvLookup) (token, source string, err error) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	audience = resolveAudience(audience, lookup)

	if tok, src, ok := lookupFirstEnv(lookup, "WESTYX_OIDC_TOKEN"); ok {
		return tok, src, nil
	}
	if p, ok := lookup("WESTYX_OIDC_TOKEN_FILE"); ok && strings.TrimSpace(p) != "" {
		tok, readErr := readOIDCTokenFile(p)
		if readErr != nil {
			return "", "", readErr
		}
		return tok, "WESTYX_OIDC_TOKEN_FILE", nil
	}

	reqURL, hasURL := lookup("ACTIONS_ID_TOKEN_REQUEST_URL")
	reqTok, hasTok := lookup("ACTIONS_ID_TOKEN_REQUEST_TOKEN")
	if hasURL && hasTok && strings.TrimSpace(reqURL) != "" && strings.TrimSpace(reqTok) != "" {
		tok, ghErr := fetchGitHubActionsOIDCToken(ctx, hc, strings.TrimSpace(reqURL), strings.TrimSpace(reqTok), audience)
		if ghErr != nil {
			return "", "", ghErr
		}
		return tok, "github_actions", nil
	}

	if tok, src, ok := lookupFirstEnv(lookup, "CIRCLE_OIDC_TOKEN_V2", "CIRCLE_OIDC_TOKEN", "BITBUCKET_STEP_OIDC_TOKEN"); ok {
		return tok, src, nil
	}

	return "", "", clierror.ErrAuth("no CI/CD OIDC token detected: auto-detection supports GitHub Actions, CircleCI, and Bitbucket; for GitLab CI, Azure Pipelines, or Kubernetes/Argo Workflows set WESTYX_OIDC_TOKEN or WESTYX_OIDC_TOKEN_FILE")
}

func fetchGitHubActionsOIDCToken(ctx context.Context, hc *http.Client, reqURL, bearer, audience string) (string, error) {
	u, err := url.Parse(reqURL)
	if err != nil {
		return "", fmt.Errorf("invalid ACTIONS_ID_TOKEN_REQUEST_URL: %w", err)
	}
	q := u.Query()
	if audience != "" {
		q.Set("audience", audience)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", fmt.Errorf("build github oidc request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", mimeJSON)

	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("request github oidc token: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return "", fmt.Errorf("read github oidc response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("github oidc token request failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var payload struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || strings.TrimSpace(payload.Value) == "" {
		return "", errors.New("github oidc response missing token value")
	}
	return strings.TrimSpace(payload.Value), nil
}

// ValidateServiceURL requires https:// for remote service endpoints, allowing plain http:// only on loopback for local development.
func ValidateServiceURL(raw string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	if base == "" {
		return "", clierror.ErrUsage("service URL is required (pass --service-url or set WESTYX_SERVICE_URL)")
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return "", clierror.ErrUsage(fmt.Sprintf("invalid service URL %q", raw))
	}
	switch u.Scheme {
	case "https":
		return base, nil
	case "http":
		host := strings.ToLower(u.Hostname())
		if host == "localhost" {
			return base, nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return base, nil
		}
		return "", clierror.ErrUsage("WESTYX_SERVICE_URL must use https:// (plain http:// is only allowed on localhost/loopback)")
	default:
		return "", clierror.ErrUsage("WESTYX_SERVICE_URL must use https://")
	}
}

// ExchangeToken exchanges an upstream OIDC JWT for a short-lived Nexus WIF session token at <serviceURL>/v1/auth/token-exchange.
func ExchangeToken(ctx context.Context, hc *http.Client, serviceURL, oidcToken string) (ExchangeResult, error) {
	base, err := ValidateServiceURL(serviceURL)
	if err != nil {
		return ExchangeResult{}, err
	}
	if strings.TrimSpace(oidcToken) == "" {
		return ExchangeResult{}, clierror.ErrAuth("oidc token is empty")
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}

	reqBody, err := json.Marshal(map[string]string{"oidc_token": oidcToken})
	if err != nil {
		return ExchangeResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/auth/token-exchange", bytes.NewReader(reqBody))
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("build token-exchange request: %w", err)
	}
	req.Header.Set("Content-Type", mimeJSON)
	req.Header.Set("Accept", mimeJSON)

	resp, err := hc.Do(req)
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("token-exchange request failed: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("read token-exchange response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := extractErrorMessage(body)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return ExchangeResult{}, clierror.ErrAuth(fmt.Sprintf("WIF token exchange rejected (HTTP %d): %s", resp.StatusCode, msg))
		}
		return ExchangeResult{}, fmt.Errorf("WIF token exchange failed (HTTP %d): %s", resp.StatusCode, msg)
	}
	var out ExchangeResult
	if err := json.Unmarshal(body, &out); err != nil {
		return ExchangeResult{}, fmt.Errorf("decode token-exchange response: %w", err)
	}
	if out.SessionToken == "" {
		return ExchangeResult{}, errors.New("token-exchange response missing session_token")
	}
	return out, nil
}

func extractErrorMessage(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err == nil && e.Error != "" {
		return e.Error
	}
	return strings.TrimSpace(string(body))
}
