package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/endpoint"
)

type FlowKind int

const (
	Browser FlowKind = iota
	Device
)

// Tokens holds the result of a successful OAuth2 flow.
type Tokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
	UserEmail    string
}

// DetectFlow returns the appropriate auth flow based on environment signals.
// Device-flow overrides are checked first; browser signals are the fallback.
const (
	tokenEndpointPath  = "/protocol/openid-connect/token"
	revokeEndpointPath = "/protocol/openid-connect/revoke"

	// OAuth form fields and values shared by the token, device and revocation
	// calls; "refresh_token" is both a field name and a grant type.
	formClientID       = "client_id"
	formGrantType      = "grant_type"
	oauthRefreshToken  = "refresh_token"
	headerContentType  = "Content-Type"
	mimeFormURLEncoded = "application/x-www-form-urlencoded"
)

func DetectFlow(noBrowser bool) FlowKind {
	if noBrowser {
		return Device
	}
	if os.Getenv("WESTYX_NO_BROWSER") != "" {
		return Device
	}
	if os.Getenv("SSH_TTY") != "" {
		return Device
	}
	if !stdinIsTTY() {
		return Device
	}
	if os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" {
		return Browser
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return Browser
	}
	return Device
}

// stdinIsTTY reports whether os.Stdin is connected to a terminal.
func stdinIsTTY() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// PKCEFlow performs Authorization Code + PKCE using http.DefaultClient.
func PKCEFlow(ctx context.Context, ep endpoint.Config, openURL func(string) error) (*Tokens, error) {
	return PKCEFlowWithClient(ctx, ep, openURL, nil)
}

// PKCEFlowWithClient performs Authorization Code + PKCE (RFC 7636 + RFC 8252)
// using hc (when non-nil) for token exchange.
//
// openURL is called with the browser authorization URL. Pass nil to use the
// default system browser opener. Tests pass a custom function to simulate the
// browser redirect.
func PKCEFlowWithClient(ctx context.Context, ep endpoint.Config, openURL func(string) error, hc *http.Client) (*Tokens, error) {
	// 1. Generate PKCE verifier + challenge.
	verifier, err := generateVerifier()
	if err != nil {
		return nil, fmt.Errorf("generate PKCE verifier: %w", err)
	}
	challenge := s256Challenge(verifier)

	// 2. Bind ephemeral callback listener.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("bind callback listener: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)

	// 3. Build state + authorization URL.
	state, err := generateState()
	if err != nil {
		ln.Close() //nolint:errcheck
		return nil, fmt.Errorf("generate state: %w", err)
	}

	authURL := buildAuthURL(ep, redirectURI, challenge, state)

	// 4. Start callback server; waits for exactly one request.
	type callbackResult struct {
		code string
		err  error
	}
	callbackCh := make(chan callbackResult, 1)

	srv := &http.Server{
		// Timeouts guard the loopback callback server against a slow-client
		// (Slowloris) hold-open even though it only ever serves one short
		// local request. ReadHeaderTimeout is the key mitigation.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("state") != state {
				http.Error(w, "invalid state", http.StatusBadRequest)
				callbackCh <- callbackResult{err: clierror.ErrUsage("OAuth state mismatch - possible CSRF")}
				return
			}
			if errParam := q.Get("error"); errParam != "" {
				desc := q.Get("error_description")
				http.Error(w, desc, http.StatusBadRequest)
				callbackCh <- callbackResult{err: fmt.Errorf("auth error: %s - %s", errParam, desc)}
				return
			}
			// Static const success page (see loginSuccessHTML); no request data
			// is interpolated into it, so there is no XSS sink here.
			io.WriteString(w, loginSuccessHTML) //nolint:errcheck // nosemgrep: go.lang.security.audit.xss.no-io-writestring-to-responsewriter.no-io-writestring-to-responsewriter
			callbackCh <- callbackResult{code: q.Get("code")}
		}),
	}
	go srv.Serve(ln)  //nolint:errcheck
	defer srv.Close() //nolint:errcheck

	// 5. Open browser.
	opener := openURL
	if opener == nil {
		opener = defaultBrowserOpener
	}
	if err := opener(authURL); err != nil {
		return nil, fmt.Errorf("open browser: %w", err)
	}

	// 6. Wait for callback or context cancellation.
	var result callbackResult
	select {
	case result = <-callbackCh:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if result.err != nil {
		return nil, result.err
	}

	// 7. Exchange code for tokens.
	return exchangeCode(ctx, hc, ep, result.code, verifier, redirectURI)
}

// --- helpers ---

func generateVerifier() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func s256Challenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func generateState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func buildAuthURL(ep endpoint.Config, redirectURI, challenge, state string) string {
	params := url.Values{
		"response_type":         {"code"},
		formClientID:            {ep.OAuthClientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {"openid email offline_access"},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	return ep.KeycloakIssuer + "/protocol/openid-connect/auth?" + params.Encode()
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	IDToken      string `json:"id_token"`
}

func exchangeCode(ctx context.Context, hc *http.Client, ep endpoint.Config, code, verifier, redirectURI string) (*Tokens, error) {
	if hc == nil {
		hc = http.DefaultClient
	}
	tokenURL := ep.KeycloakIssuer + tokenEndpointPath
	body := url.Values{
		formGrantType:   {"authorization_code"},
		formClientID:    {ep.OAuthClientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(body.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set(headerContentType, mimeFormURLEncoded)

	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("token exchange: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, clierror.ErrAuth(fmt.Sprintf("token exchange failed (%d): %s", resp.StatusCode, string(b)))
	}

	var tr tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return nil, fmt.Errorf("decode token response: %w", err)
	}

	return &Tokens{
		AccessToken:  tr.AccessToken,
		RefreshToken: tr.RefreshToken,
		ExpiresAt:    time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second),
		UserEmail:    emailFromIDToken(tr.IDToken),
	}, nil
}

// DeviceFlow performs RFC 8628 Device Authorization Grant using http.DefaultClient.
func DeviceFlow(ctx context.Context, ep endpoint.Config, out io.Writer, pollOverride ...time.Duration) (*Tokens, error) {
	return DeviceFlowWithClient(ctx, ep, out, nil, pollOverride...)
}

// DeviceFlowWithClient performs RFC 8628 Device Authorization Grant using hc (when non-nil).
// It prints the verification URI, user code, and a waiting message to out,
// then polls the token endpoint until success, expiry, or cancellation.
// pollOverride, if non-zero, caps the polling interval (tests pass time.Millisecond).
func DeviceFlowWithClient(ctx context.Context, ep endpoint.Config, out io.Writer, hc *http.Client, pollOverride ...time.Duration) (*Tokens, error) {
	if hc == nil {
		hc = http.DefaultClient
	}
	deviceURL := ep.KeycloakIssuer + "/protocol/openid-connect/auth/device"
	body := url.Values{
		formClientID: {ep.OAuthClientID},
		"scope":      {"openid email offline_access"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, deviceURL, strings.NewReader(body.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set(headerContentType, mimeFormURLEncoded)

	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("device auth request: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	var dar struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&dar); err != nil {
		return nil, fmt.Errorf("decode device auth response: %w", err)
	}

	pollInterval := time.Duration(dar.Interval) * time.Second
	if pollInterval == 0 {
		pollInterval = 5 * time.Second
	}
	if len(pollOverride) > 0 && pollOverride[0] > 0 {
		pollInterval = pollOverride[0]
	}
	deadline := time.Now().Add(time.Duration(dar.ExpiresIn)*time.Second - 5*time.Second)

	fmt.Fprintf(out, "Open %s\nEnter code: %s\nWaiting for browser authentication...\n",
		dar.VerificationURI, dar.UserCode)

	// Trap SIGINT/SIGTERM: print cancellation message and return error.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	return deviceFlowPoll(ctx, hc, ep, out, sigCh, devicePollParams{
		deviceCode:   dar.DeviceCode,
		pollInterval: pollInterval,
		deadline:     deadline,
	})
}

type devicePollParams struct {
	deviceCode   string
	pollInterval time.Duration
	deadline     time.Time
}

// deviceFlowPoll polls the token endpoint until the user authorizes the device,
// the device code expires, or the flow is cancelled (context cancellation or a
// SIGINT/SIGTERM delivered on sigCh). pollInterval is the starting cadence and
// grows on a slow_down response.
func deviceFlowPoll(
	ctx context.Context,
	hc *http.Client,
	ep endpoint.Config,
	out io.Writer,
	sigCh <-chan os.Signal,
	params devicePollParams,
) (*Tokens, error) {
	pollInterval := params.pollInterval
	deadline := params.deadline
	deviceCode := params.deviceCode
	tokenURL := ep.KeycloakIssuer + tokenEndpointPath
	var networkErrCount int

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-sigCh:
			fmt.Fprintln(out, "✗ Login cancelled.")
			return nil, fmt.Errorf("login cancelled")
		default:
		}

		if time.Now().After(deadline) {
			return nil, clierror.ErrAuth("✗ Device code expired. Run 'westyx login' to start over.")
		}

		tok, err := pollDeviceToken(ctx, hc, tokenURL, ep.OAuthClientID, deviceCode)
		if err != nil {
			networkErrCount++
			if networkErrCount >= 3 {
				return nil, fmt.Errorf("✗ Unreachable: %s", ep.KeycloakIssuer)
			}
			// small backoff before retry
			select {
			case <-time.After(pollInterval):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			continue
		}
		networkErrCount = 0

		switch tok.oauthErr {
		case "":
			// Success
			return &Tokens{
				AccessToken:  tok.AccessToken,
				RefreshToken: tok.RefreshToken,
				ExpiresAt:    time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second),
				UserEmail:    emailFromIDToken(tok.IDToken),
			}, nil
		case "authorization_pending":
			// keep polling
		case "slow_down":
			pollInterval += 5 * time.Second
		case "expired_token":
			return nil, clierror.ErrAuth("✗ Device code expired. Run 'westyx login' to start over.")
		default:
			return nil, fmt.Errorf("device flow error: %s", tok.oauthErr)
		}

		select {
		case <-time.After(pollInterval):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

type pollResult struct {
	tokenResponse
	oauthErr string
}

func pollDeviceToken(ctx context.Context, hc *http.Client, tokenURL, clientID, deviceCode string) (*pollResult, error) {
	if hc == nil {
		hc = http.DefaultClient
	}
	body := url.Values{
		formGrantType: {"urn:ietf:params:oauth:grant-type:device_code"},
		formClientID:  {clientID},
		"device_code": {deviceCode},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(body.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set(headerContentType, mimeFormURLEncoded)

	resp, err := hc.Do(req)
	if err != nil {
		return nil, err // caller counts network errors
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode == http.StatusBadRequest {
		var errResp struct {
			Error string `json:"error"`
		}
		json.NewDecoder(resp.Body).Decode(&errResp) //nolint:errcheck
		return &pollResult{oauthErr: errResp.Error}, nil
	}

	var tr tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return nil, err
	}
	return &pollResult{tokenResponse: tr}, nil
}

// NewTransport returns an http.RoundTripper for authenticated Nexus API calls
// backed by http.DefaultTransport.
func NewTransport(store *config.Store, ep endpoint.Config) http.RoundTripper {
	return NewTransportWithBase(store, ep, http.DefaultTransport)
}

// NewTransportWithBase returns an http.RoundTripper for authenticated Nexus API
// calls backed by base (falling back to http.DefaultTransport if nil).
//
// If WESTYX_TOKEN is set at construction time, returns a bypass transport that
// injects that token verbatim and never reads or writes the config store.
//
// Otherwise returns an eager-refresh transport: before each request it checks
// whether the stored access token expires within 60 seconds, refreshes if so
// (persisting the rotated refresh token immediately), then attaches the
// Authorization header.
func NewTransportWithBase(store *config.Store, ep endpoint.Config, base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	if tok := os.Getenv("WESTYX_TOKEN"); tok != "" {
		return &bypassTransport{token: tok, base: base}
	}
	return &refreshTransport{store: store, ep: ep, base: base}
}

// bypassTransport injects WESTYX_TOKEN as the bearer token.
type bypassTransport struct {
	token string
	base  http.RoundTripper
}

func (t *bypassTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+t.token)
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(r)
}

// refreshTransport eagerly refreshes tokens before each request.
type refreshTransport struct {
	store *config.Store
	ep    endpoint.Config
	base  http.RoundTripper
}

func (t *refreshTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cfg, err := t.store.Load()
	if err != nil {
		return nil, err
	}

	if time.Until(cfg.Auth.ExpiresAt) < 60*time.Second {
		newCfg, err := t.refresh(req.Context(), cfg)
		if err != nil {
			return nil, err
		}
		cfg = newCfg
	}

	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+cfg.Auth.AccessToken)
	return t.base.RoundTrip(r)
}

func (t *refreshTransport) refresh(ctx context.Context, cfg *config.Config) (*config.Config, error) {
	tokenURL := t.ep.KeycloakIssuer + tokenEndpointPath
	body := url.Values{
		formGrantType:     {oauthRefreshToken},
		formClientID:      {t.ep.OAuthClientID},
		oauthRefreshToken: {cfg.Auth.RefreshToken},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(body.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set(headerContentType, mimeFormURLEncoded)

	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, clierror.ErrAuth("Your session has expired or been revoked. Run 'westyx login' to authenticate.")
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		return nil, clierror.ErrAuth("Your session has expired or been revoked. Run 'westyx login' to authenticate.")
	}

	var tr tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return nil, fmt.Errorf("decode refresh response: %w", err)
	}

	cfg.Auth.AccessToken = tr.AccessToken
	cfg.Auth.RefreshToken = tr.RefreshToken
	cfg.Auth.ExpiresAt = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	if err := t.store.Save(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// JWTClaims holds non-sensitive identity and expiry metadata decoded from a JWT
// payload for local display. Signatures are not verified and raw tokens are
// never retained.
type JWTClaims struct {
	Email             string
	PreferredUsername string
	Subject           string
	ExpiresAt         time.Time
}

// ParseJWTClaims decodes standard identity and expiry claims from a JWT payload
// without verifying its signature. Returns ok=false if token is not a decodable JWT.
func ParseJWTClaims(token string) (JWTClaims, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return JWTClaims{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return JWTClaims{}, false
	}
	var raw struct {
		Email             string          `json:"email"`
		PreferredUsername string          `json:"preferred_username"`
		Subject           string          `json:"sub"`
		Exp               json.RawMessage `json:"exp"`
	}
	if err := json.Unmarshal(payload, &raw); err != nil {
		return JWTClaims{}, false
	}
	return JWTClaims{
		Email:             raw.Email,
		PreferredUsername: raw.PreferredUsername,
		Subject:           raw.Subject,
		ExpiresAt:         parseJWTExp(raw.Exp),
	}, true
}

func parseJWTExp(raw json.RawMessage) time.Time {
	if len(raw) == 0 {
		return time.Time{}
	}
	var exp float64
	if err := json.Unmarshal(raw, &exp); err != nil || exp <= 0 || math.IsNaN(exp) || math.IsInf(exp, 0) || exp > math.MaxInt64/2 {
		return time.Time{}
	}
	return time.Unix(int64(exp), 0).UTC()
}

// emailFromIDToken extracts the email claim from a JWT without verifying the
// signature (the token was just issued by our trusted Keycloak).
func emailFromIDToken(idToken string) string {
	claims, ok := ParseJWTClaims(idToken)
	if !ok {
		return ""
	}
	return claims.Email
}

const loginSuccessHTML = `<!DOCTYPE html><html><body>
<h2>Login successful</h2><p>You can close this tab.</p>
</body></html>`

// Revoke asks Keycloak to revoke refreshToken (RFC 7009). The CLI holds an
// offline token, which outlives any local file: clearing the file alone would
// leave every copy of it working until it expires.
func Revoke(ctx context.Context, hc *http.Client, ep endpoint.Config, refreshToken string) error {
	body := url.Values{
		formClientID:      {ep.OAuthClientID},
		"token":           {refreshToken},
		"token_type_hint": {oauthRefreshToken},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.KeycloakIssuer+revokeEndpointPath, strings.NewReader(body.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set(headerContentType, mimeFormURLEncoded)
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("revoke: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("revoke: Keycloak answered %d", resp.StatusCode)
	}
	return nil
}
