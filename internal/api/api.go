// Package api is the HTTP client for the Nexus API.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

// statusTransport converts 401/403 responses into ErrAuth before they reach
// any call site, removing per-method auth checks.
type statusTransport struct {
	inner http.RoundTripper
}

func (t *statusTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.inner.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		// Expired/invalid token - re-authenticating fixes it.
		resp.Body.Close() //nolint:errcheck
		return nil, clierror.ErrAuth("not authorised - run 'westyx login' to authenticate")
	case http.StatusForbidden:
		// Authenticated but not permitted (role/tier/addon) - login won't help.
		// The server owns authorization; surface its structured reason.
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close() //nolint:errcheck
		return nil, clierror.ErrAuth(mapForbiddenReason(body))
	}
	return resp, nil
}

// mapForbiddenReason turns a 403 response body's structured error code into a
// user-facing message. Unknown codes fall back to the raw code; an empty body
// to a generic message. Exit stays 3 (auth-class) via clierror.ErrAuth.
func mapForbiddenReason(body []byte) string {
	var er struct {
		Error string `json:"error"`
	}
	// A malformed body leaves er.Error empty, which the switch below already
	// maps to the generic message - same outcome as a genuinely empty body.
	json.Unmarshal(body, &er) //nolint:errcheck
	switch er.Error {
	case "role_insufficient":
		return "forbidden: your role cannot perform this operation in the target environment (requires admin or owner, or an Access Group grant)"
	case "insufficient_key_scope":
		return "forbidden: this API key's scope does not permit this operation"
	case "tier_excludes_flag_writes":
		return "forbidden: this project's tier does not include feature-flag writes for the target environment"
	case "addon_required":
		return "forbidden: this operation requires an addon that is not enabled for this project"
	case "snapshots_not_available":
		return "snapshots are not available on this tier - enable the Snapshots add-on (Small+) or upgrade to Large tier"
	case "tenant_access_denied":
		return "forbidden: you are not a member of the configured tenant (check .westyx/config or run 'westyx tenant set')"
	case "sse_not_supported_for_mobile_service":
		return "forbidden: SSE streaming is not supported for mobile services - use polling (/v1/sync) (sse_not_supported_for_mobile_service)"
	default:
		if er.Error != "" {
			return "forbidden: " + er.Error
		}
		return "forbidden: you are not authorised to perform this operation"
	}
}

// HeaderTenantID scopes admin requests to a repository's configured tenant without mutating the JWT claim.
const HeaderTenantID = "X-Nexus-Tenant-ID"

// HeaderSDK identifies the official Nexus CLI and its version on outbound API requests.
const HeaderSDK = "X-Nexus-SDK"

var semverRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`)

// FormatSDKHeader normalizes a CLI build version into the canonical "cli/<semver>" header value.
func FormatSDKHeader(version string) string {
	v := strings.TrimSpace(version)
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if !semverRe.MatchString(v) {
		v = "0.0.0-dev"
	}
	return "cli/" + v
}

// Client wraps an authenticated HTTP client for the Nexus API.
type Client struct {
	base      string
	tenantID  string
	sdkHeader string
	HTTP      *http.Client
	// raw skips statusTransport's 401/403 interception. Token exchange owns a
	// per-code taxonomy, so it must see those responses itself.
	raw *http.Client
}

// SetVersion configures the version reported in the X-Nexus-SDK header.
func (c *Client) SetVersion(version string) {
	c.sdkHeader = FormatSDKHeader(version)
}

// SetTenantID scopes subsequent /v1/admin/* requests to id when id is a valid UUID.
func (c *Client) SetTenantID(id string) {
	trimmed := strings.TrimSpace(id)
	if _, err := uuid.Parse(trimmed); err == nil {
		c.tenantID = trimmed
		return
	}
	c.tenantID = ""
}

// NewClient creates a Client using the provided base URL and http.Client.
// The http.Client should use auth.NewTransport for authenticated calls.
// NewClient wraps the transport with auth-error handling so callers never
// need to check for 401/403 individually.
func NewClient(base string, hc *http.Client) *Client {
	inner := http.RoundTripper(http.DefaultTransport)
	if hc.Transport != nil {
		inner = hc.Transport
	}
	return &Client{
		base:      base,
		sdkHeader: FormatSDKHeader(""),
		HTTP: &http.Client{
			Timeout:       hc.Timeout,
			CheckRedirect: hc.CheckRedirect,
			Jar:           hc.Jar,
			Transport:     &statusTransport{inner: inner},
		},
		raw: &http.Client{
			Timeout:       hc.Timeout,
			CheckRedirect: hc.CheckRedirect,
			Jar:           hc.Jar,
			Transport:     inner,
		},
	}
}

// send builds and dispatches a request to url. When body is non-nil it is
// JSON-encoded and Content-Type is set. statusTransport converts 401/403 into
// clierror.ErrAuth before this returns, so callers never see those as a
// response. Transport errors are tagged with the request's method+path.
func (c *Client) send(ctx context.Context, method, url string, body any) (*http.Response, error) {
	return c.sendWith(ctx, c.HTTP, method, url, body)
}

// sendWith is send parameterised by the http.Client, so a caller that owns its
// own status taxonomy can pass c.raw and see 401/403 responses.
func (c *Client) sendWith(ctx context.Context, hc *http.Client, method, url string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.sdkHeader != "" {
		req.Header.Set(HeaderSDK, c.sdkHeader)
	}
	if c.tenantID != "" && strings.HasPrefix(req.URL.Path, "/v1/admin/") &&
		req.URL.Path != "/v1/admin/tenants" && !strings.HasPrefix(req.URL.Path, "/v1/admin/me/") {
		req.Header.Set(HeaderTenantID, c.tenantID)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", req.Method, req.URL.Path, err)
	}
	return resp, nil
}

const errCodeMobileCannotUseWIF = "mobile_cannot_use_wif"

func mapBadRequestReason(body []byte) string {
	var er struct {
		Error string `json:"error"`
	}
	json.Unmarshal(body, &er) //nolint:errcheck
	switch er.Error {
	case "mobile_cannot_use_secrets":
		return "mobile services cannot store secrets or secret references (mobile_cannot_use_secrets)"
	case errCodeMobileCannotUseWIF:
		return "mobile services cannot use Workload Identity Federation (WIF) - use api_key auth mode (mobile_cannot_use_wif)"
	case "mobile_cannot_use_sk_key":
		return "mobile services cannot use backend (wxs_) API keys - use a public (wxp_) frontend key instead (mobile_cannot_use_sk_key)"
	case "invalid_jwks_provider":
		return "custom JWKS (--jwks-url / --static-jwks-file) is only supported for --provider kubernetes (invalid_jwks_provider)"
	case "jwks_mutually_exclusive":
		return "--jwks-url and --static-jwks-file are mutually exclusive; clear one before setting the other (jwks_mutually_exclusive)"
	case "invalid_jwks_url":
		return "invalid --jwks-url: must be a valid HTTPS URL pointing to a reachable JWKS endpoint (invalid_jwks_url)"
	case "invalid_static_jwks":
		return "invalid --static-jwks-file: must be a JSON JWKS document (<= 64 KiB) with 1-10 public RSA keys and non-empty kid values (invalid_static_jwks)"
	default:
		return ""
	}
}

// statusError reads the response body and returns the one canonical
// unexpected-status error, deriving method+path from the request so the
// message is uniform across every endpoint.
func statusError(resp *http.Response) error {
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusBadRequest {
		if msg := mapBadRequestReason(b); msg != "" {
			return fmt.Errorf("%s %s: %s", resp.Request.Method, resp.Request.URL.Path, msg)
		}
	}
	return fmt.Errorf("%s %s: server returned %d: %s",
		resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, string(b))
}

// doJSON sends a request and decodes a want-status response into T. Any other
// status becomes a statusError. (A free function because Go methods cannot have
// type parameters.)
func doJSON[T any](c *Client, ctx context.Context, method, url string, body any, want int) (T, error) {
	var zero T
	resp, err := c.send(ctx, method, url, body)
	if err != nil {
		return zero, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != want {
		return zero, statusError(resp)
	}
	var out T
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return zero, fmt.Errorf("decode %s: %w", resp.Request.URL.Path, err)
	}
	return out, nil
}

// doJSONList sends a GET and decodes a JSON list response into []T.
// It handles both bare arrays ([...]) and single-key object wrappers ({key:[...]}).
func doJSONList[T any](c *Client, ctx context.Context, url string) ([]T, error) {
	resp, err := c.send(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp)
	}
	body, _ := io.ReadAll(resp.Body)
	trimmed := bytes.TrimSpace(body)
	var items []T
	if len(trimmed) > 0 && trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("decode %s: %w", resp.Request.URL.Path, err)
		}
		return items, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, fmt.Errorf("decode %s: %w", resp.Request.URL.Path, err)
	}
	for _, raw := range obj {
		rawTrimmed := bytes.TrimSpace(raw)
		if len(rawTrimmed) > 0 && rawTrimmed[0] == '[' {
			if err := json.Unmarshal(rawTrimmed, &items); err != nil {
				return nil, fmt.Errorf("decode %s: %w", resp.Request.URL.Path, err)
			}
			return items, nil
		}
	}
	return nil, fmt.Errorf("decode %s: no array found in response body", resp.Request.URL.Path)
}

// Tenant is a Westyx organisational unit a user belongs to.
type Tenant struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"tenant_role"`
}

func (t Tenant) GetID() string   { return t.ID }
func (t Tenant) GetName() string { return t.Name }

// Nameable is implemented by any resource that can be resolved by ID or name.
type Nameable interface {
	GetID() string
	GetName() string
}

// Project is a deployable unit within a tenant.
type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Tier string `json:"tier"`
}

func (p Project) GetID() string   { return p.ID }
func (p Project) GetName() string { return p.Name }

// GetTenants returns all tenants the authenticated user has access to.
func (c *Client) GetTenants(ctx context.Context) ([]Tenant, error) {
	return doJSONList[Tenant](c, ctx, c.base+"/v1/admin/tenants")
}

// CreateTenantRequest is the body for POST /v1/admin/me/tenants.
type CreateTenantRequest struct {
	Name               string `json:"name"`
	BillingEmail       string `json:"billing_email,omitempty"`
	BillingCurrency    string `json:"billing_currency,omitempty"`
	BillingCountry     string `json:"billing_country,omitempty"`
	ProceedDespiteSoft bool   `json:"proceed_despite_soft,omitempty"`
}

// TenantCreated is the response from POST /v1/admin/me/tenants.
type TenantCreated struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Role            string `json:"tenant_role"`
	BillingCurrency string `json:"billing_currency,omitempty"`
}

// CreateTenant creates a new self-serve tenant owned by the authenticated user.
func (c *Client) CreateTenant(ctx context.Context, req CreateTenantRequest) (TenantCreated, error) {
	return doJSON[TenantCreated](c, ctx, http.MethodPost, c.base+"/v1/admin/me/tenants", req, http.StatusCreated)
}

// ProjectAuthModeResult is the response from PATCH /v1/admin/projects/{id}/auth-mode.
type ProjectAuthModeResult struct {
	OK              bool `json:"ok"`
	NoChange        bool `json:"no_change,omitempty"`
	WIFServiceCount int  `json:"wif_service_count,omitempty"`
}

// UpdateProjectAuthMode updates a project's default authentication mode ("api_key" or "wif").
func (c *Client) UpdateProjectAuthMode(ctx context.Context, projectID, authMode string) (ProjectAuthModeResult, error) {
	endpoint := fmt.Sprintf("%s/v1/admin/projects/%s/auth-mode", c.base, neturl.PathEscape(projectID))
	return doJSON[ProjectAuthModeResult](c, ctx, http.MethodPatch, endpoint, map[string]string{"auth_mode": authMode}, http.StatusOK)
}

// GetProjects returns all projects for the given tenant.
func (c *Client) GetProjects(ctx context.Context, tenantID string) ([]Project, error) {
	url := fmt.Sprintf("%s/v1/admin/projects?tenant_id=%s", c.base, tenantID)
	return doJSONList[Project](c, ctx, url)
}

// CreateProjectRequest is the body for POST /v1/admin/projects.
// When CreateDefaultEnvironments is nil or true, the server seeds default
// environments (develop at Level 4 and prod at Level 1); false creates 0.
type CreateProjectRequest struct {
	TenantID                  string `json:"tenant_id,omitempty"`
	Name                      string `json:"name"`
	Tier                      string `json:"tier,omitempty"`
	CreateDefaultEnvironments *bool  `json:"create_default_environments,omitempty"`
}

// CreateProject creates a new project in the active tenant.
func (c *Client) CreateProject(ctx context.Context, req CreateProjectRequest) (Project, error) {
	return doJSON[Project](c, ctx, http.MethodPost, c.base+"/v1/admin/projects", req, http.StatusCreated)
}

// ErrConflict is returned when a resource already exists (HTTP 409).
type ErrConflict struct {
	Key string
}

func (e *ErrConflict) Error() string { return fmt.Sprintf("resource %q already exists", e.Key) }

// ErrNotFound is returned when a resource does not exist (HTTP 404).
type ErrNotFound struct {
	Key string
}

func (e *ErrNotFound) Error() string { return fmt.Sprintf("resource %q not found", e.Key) }

// ErrDependencyConflict is returned when deleting a resource is blocked by an active reference (HTTP 409).
type ErrDependencyConflict struct {
	Kind   string
	Key    string
	Detail string
}

func (e *ErrDependencyConflict) Error() string {
	switch e.Detail {
	case "", "dependency_exists":
		return fmt.Sprintf("cannot delete %s %q: still referenced by an active config", e.Kind, e.Key)
	default:
		return fmt.Sprintf("cannot delete %s %q: conflict (%s)", e.Kind, e.Key, e.Detail)
	}
}

// NewServiceRequest is the body for POST /v1/admin/services. The optional
// fields are omitted when empty so the server applies its own defaults
// (environment: the tier's first allowed one; auth_mode: api_key).
type NewServiceRequest struct {
	ProjectID   string `json:"project_id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	IsUmbrella  bool   `json:"is_umbrella"`
	Env         string `json:"env,omitempty"`
	Description string `json:"description,omitempty"`
	AuthMode    string `json:"auth_mode,omitempty"`
}

// ServiceCreated is the 201 response from service creation.
type ServiceCreated struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Env        string `json:"env"`
	IsUmbrella bool   `json:"is_umbrella"`
}

// CreateService creates a new service and returns its assigned UUID.
func (c *Client) CreateService(ctx context.Context, req NewServiceRequest) (ServiceCreated, error) {
	return doJSON[ServiceCreated](c, ctx, http.MethodPost, c.base+"/v1/admin/services", req, http.StatusCreated)
}

// DeleteService deletes a service and everything scoped to it. The server
// rejects deleting an umbrella that still has services linked to it (409).
func (c *Client) DeleteService(ctx context.Context, serviceID string) error {
	url := fmt.Sprintf("%s/v1/admin/services/%s", c.base, serviceID)
	resp, err := c.send(ctx, http.MethodDelete, url, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusNoContent {
		return statusError(resp)
	}
	return nil
}

// LinkUmbrella links serviceID to umbrellaID (own-kind umbrella or shared Cross umbrella).
func (c *Client) LinkUmbrella(ctx context.Context, serviceID, umbrellaID string) error {
	endpoint := fmt.Sprintf("%s/v1/admin/services/%s/umbrellas", c.base, neturl.PathEscape(serviceID))
	resp, err := c.send(ctx, http.MethodPost, endpoint, map[string]string{"umbrella_id": umbrellaID})
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusOK, http.StatusNoContent:
		return nil
	default:
		return statusError(resp)
	}
}

// UnlinkUmbrella removes the link between serviceID and umbrellaID.
func (c *Client) UnlinkUmbrella(ctx context.Context, serviceID, umbrellaID string) error {
	endpoint := fmt.Sprintf("%s/v1/admin/services/%s/umbrellas/%s",
		c.base, neturl.PathEscape(serviceID), neturl.PathEscape(umbrellaID))
	resp, err := c.send(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return nil
	default:
		return statusError(resp)
	}
}

// DeleteSecret deletes a secret key (all versions when version is nil or <= 0, or a specific version).
func (c *Client) DeleteSecret(ctx context.Context, serviceID, key string, version *int) error {
	endpoint := fmt.Sprintf("%s/v1/admin/services/%s/secrets/%s",
		c.base, neturl.PathEscape(serviceID), neturl.PathEscape(key))
	if version != nil && *version > 0 {
		endpoint += "?version=" + strconv.Itoa(*version)
	}
	return c.deleteResource(ctx, "secret", endpoint, key)
}

// DeleteConfig deletes a service-owned configuration key.
func (c *Client) DeleteConfig(ctx context.Context, serviceID, key string) error {
	endpoint := fmt.Sprintf("%s/v1/admin/services/%s/configs/%s",
		c.base, neturl.PathEscape(serviceID), neturl.PathEscape(key))
	return c.deleteResource(ctx, "config", endpoint, key)
}

// DeleteFlag deletes a service-owned feature flag key.
func (c *Client) DeleteFlag(ctx context.Context, serviceID, key string) error {
	endpoint := fmt.Sprintf("%s/v1/admin/services/%s/flags/%s",
		c.base, neturl.PathEscape(serviceID), neturl.PathEscape(key))
	return c.deleteResource(ctx, "flag", endpoint, key)
}

func (c *Client) deleteResource(ctx context.Context, kind, endpoint, key string) error {
	resp, err := c.send(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return &ErrNotFound{Key: key}
	case http.StatusConflict:
		body, _ := io.ReadAll(resp.Body)
		var er struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		json.Unmarshal(body, &er) //nolint:errcheck
		detail := er.Message
		if detail == "" {
			detail = er.Error
		}
		return &ErrDependencyConflict{Kind: kind, Key: key, Detail: detail}
	default:
		return statusError(resp)
	}
}

// CreateSecret creates a new secret version for serviceID, omitting type so the server preserves any existing secret type on rotation.
func (c *Client) CreateSecret(ctx context.Context, serviceID, key, value string) error {
	return c.CreateSecretWithType(ctx, serviceID, key, value, "")
}

// CreateSecretWithType creates a new secret version for serviceID with an optional explicit secret type ("text" or "file").
func (c *Client) CreateSecretWithType(ctx context.Context, serviceID, key, value, secretType string) error {
	return c.CreateSecretWithOptions(ctx, serviceID, key, value, secretType, nil)
}

// CreateSecretWithOptions creates a new secret version with optional explicit type and metadata (e.g. filename, encoding).
func (c *Client) CreateSecretWithOptions(ctx context.Context, serviceID, key, value, secretType string, metadata map[string]any) error {
	url := fmt.Sprintf("%s/v1/admin/services/%s/secrets", c.base, serviceID)
	payload := map[string]any{"key": key, "value": value}
	if secretType != "" {
		payload["type"] = secretType
	}
	if len(metadata) > 0 {
		payload["metadata"] = metadata
	}
	return c.postResource(ctx, url, key, payload)
}

// ConfigItem is a single entry returned by GET /v1/admin/services/:id/configs.
type ConfigItem struct {
	Key    string          `json:"key"`
	Value  json.RawMessage `json:"value"`
	Source string          `json:"source,omitempty"`
}

// ListConfigs returns all configs visible on serviceID (owned and inherited).
func (c *Client) ListConfigs(ctx context.Context, serviceID string) ([]ConfigItem, error) {
	url := fmt.Sprintf("%s/v1/admin/services/%s/configs", c.base, serviceID)
	return doJSONList[ConfigItem](c, ctx, url)
}

// CreateConfig creates a new config for serviceID. Returns ErrConflict if key exists.
func (c *Client) CreateConfig(ctx context.Context, serviceID, key, value string) error {
	url := fmt.Sprintf("%s/v1/admin/services/%s/configs", c.base, serviceID)
	return c.postResource(ctx, url, key, resourcePayload(key, value))
}

// CreateConfigJSON creates a new typed JSON config for serviceID without re-encoding numbers.
func (c *Client) CreateConfigJSON(ctx context.Context, serviceID, key string, value json.RawMessage) error {
	url := fmt.Sprintf("%s/v1/admin/services/%s/configs", c.base, serviceID)
	return c.postResource(ctx, url, key, map[string]any{"key": key, "value": value})
}

// UpdateConfig replaces the value of an existing config via PATCH.
// Returns ErrNotFound if the key does not exist on the server.
func (c *Client) UpdateConfig(ctx context.Context, serviceID, key, value string) error {
	return c.patchConfig(ctx, serviceID, key, map[string]string{"value": value})
}

// UpdateConfigJSON replaces an existing config with a typed JSON value via PATCH.
// Returns ErrNotFound if the key does not exist on the server.
func (c *Client) UpdateConfigJSON(ctx context.Context, serviceID, key string, value json.RawMessage) error {
	return c.patchConfig(ctx, serviceID, key, map[string]any{"value": value})
}

func (c *Client) patchConfig(ctx context.Context, serviceID, key string, payload any) error {
	url := fmt.Sprintf("%s/v1/admin/services/%s/configs/%s", c.base, serviceID, key)
	resp, err := c.send(ctx, http.MethodPatch, url, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return &ErrNotFound{Key: key}
	default:
		return statusError(resp)
	}
}

// UpsertFlag creates a new feature flag or toggles an existing service-owned flag
// via PATCH /flags/:key/toggle so name, description, rollout_pct, and targeting_rules
// are preserved. Returns (true, nil) when created, (false, nil) when updated.
func (c *Client) UpsertFlag(ctx context.Context, serviceID, key string, enabled bool) (created bool, err error) {
	existing, err := c.ListResources(ctx, serviceID, "flags")
	if err != nil {
		return false, err
	}
	for _, r := range existing {
		if r.Key != key {
			continue
		}
		if r.Source != "" && r.Source != "service" {
			continue
		}
		if r.IsEnabled != nil && *r.IsEnabled == enabled {
			return false, nil
		}
		toggleURL := fmt.Sprintf("%s/v1/admin/services/%s/flags/%s/toggle", c.base, serviceID, neturl.PathEscape(key))
		toggleResp, err := c.send(ctx, http.MethodPatch, toggleURL, nil)
		if err != nil {
			return false, err
		}
		defer toggleResp.Body.Close() //nolint:errcheck
		if toggleResp.StatusCode != http.StatusOK {
			return false, statusError(toggleResp)
		}
		return false, nil
	}

	payload := map[string]any{"name": key, "key": key, "is_enabled": enabled}
	postURL := fmt.Sprintf("%s/v1/admin/services/%s/flags", c.base, serviceID)
	postResp, err := c.send(ctx, http.MethodPost, postURL, payload)
	if err != nil {
		return false, err
	}
	defer postResp.Body.Close() //nolint:errcheck
	if postResp.StatusCode != http.StatusCreated && postResp.StatusCode != http.StatusOK {
		return false, statusError(postResp)
	}
	return true, nil
}

// resourcePayload builds the JSON body shared by secret and config creation.
func resourcePayload(key, value string) map[string]string {
	return map[string]string{"key": key, "value": value}
}

// postResource POSTs a create payload, mapping 409 to ErrConflict.
func (c *Client) postResource(ctx context.Context, url, key string, body any) error {
	resp, err := c.send(ctx, http.MethodPost, url, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	switch resp.StatusCode {
	case http.StatusConflict:
		return &ErrConflict{Key: key}
	case http.StatusCreated:
		return nil
	default:
		return statusError(resp)
	}
}

// Service is a deployable unit within a project.
type Service struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Slug        string   `json:"slug"`
	Endpoint    string   `json:"endpoint"`
	IsUmbrella  bool     `json:"is_umbrella"`
	UmbrellaIDs []string `json:"umbrella_ids,omitempty"`
	Env         string   `json:"env"`
}

func (s Service) GetID() string   { return s.ID }
func (s Service) GetName() string { return s.Name }

// Resource is a secret, config, or flag owned by a service.
type Resource struct {
	Kind        string `json:"kind"`
	Key         string `json:"key"`
	Value       string `json:"value"`
	IsEnabled   *bool  `json:"is_enabled,omitempty"` // flags only; normalized into Value after listing
	NotSet      bool   `json:"not_set,omitempty"`    // secrets only: declared, no value yet
	Source      string `json:"source,omitempty"`     // "service" or "umbrella:<name>"
	ServiceID   string `json:"service_id"`
	Environment string `json:"environment,omitempty"` // never sent by the backend; the CLI fills it in from the resolved service's Env
}

// UnmarshalJSON accepts both string values and arbitrary typed JSON config values
// (numbers, booleans, objects, arrays, null), storing non-strings as compact raw JSON
// so integers > 2^53 and structured values are preserved without loss.
func (r *Resource) UnmarshalJSON(data []byte) error {
	type wireResource struct {
		Kind        string          `json:"kind"`
		Key         string          `json:"key"`
		Value       json.RawMessage `json:"value"`
		IsEnabled   *bool           `json:"is_enabled,omitempty"`
		NotSet      bool            `json:"not_set,omitempty"`
		Source      string          `json:"source,omitempty"`
		ServiceID   string          `json:"service_id"`
		Environment string          `json:"environment,omitempty"`
	}
	var w wireResource
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	r.Kind = w.Kind
	r.Key = w.Key
	r.IsEnabled = w.IsEnabled
	r.NotSet = w.NotSet
	r.Source = w.Source
	r.ServiceID = w.ServiceID
	r.Environment = w.Environment

	trimmed := bytes.TrimSpace(w.Value)
	switch {
	case len(trimmed) == 0:
		r.Value = ""
	case trimmed[0] == '"':
		if err := json.Unmarshal(trimmed, &r.Value); err != nil {
			return err
		}
	case bytes.Equal(trimmed, []byte("null")):
		if w.NotSet || w.Kind == "secret" {
			r.Value = ""
		} else {
			r.Value = "null"
		}
	default:
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, trimmed); err != nil {
			return err
		}
		r.Value = compacted.String()
	}
	return nil
}

// ListServices returns services for the given project. environment scopes the
// result to one environment ("" = every environment - the general list view).
func (c *Client) ListServices(ctx context.Context, projectID, environment string) ([]Service, error) {
	url := fmt.Sprintf("%s/v1/admin/services?project_id=%s", c.base, projectID)
	if environment != "" {
		url += "&env=" + neturl.QueryEscape(environment)
	}
	return doJSONList[Service](c, ctx, url)
}

// ListResources returns resources for the given service from the type-specific
// endpoint. kindPath is the URL segment: "secrets", "configs", or "flags".
func (c *Client) ListResources(ctx context.Context, serviceID, kindPath string) ([]Resource, error) {
	url := fmt.Sprintf("%s/v1/admin/services/%s/%s", c.base, serviceID, kindPath)
	items, err := doJSONList[Resource](c, ctx, url)
	if err != nil {
		return nil, err
	}
	// Backfill Kind if the server omits it on type-specific endpoints.
	// For flags, normalize the Enabled boolean into Value so all display and
	// injection code can treat Value as the canonical string representation.
	kindName := strings.TrimSuffix(kindPath, "s")
	for i := range items {
		if items[i].Kind == "" {
			items[i].Kind = kindName
		}
		if kindPath == "flags" && items[i].Value == "" && items[i].IsEnabled != nil {
			items[i].Value = strconv.FormatBool(*items[i].IsEnabled)
		}
	}
	return items, nil
}

// ListAllResources returns secrets, configs, and flags for the given service by
// querying each type-specific endpoint and merging the results.
func (c *Client) ListAllResources(ctx context.Context, serviceID string) ([]Resource, error) {
	var all []Resource
	for _, kindPath := range []string{"secrets", "configs", "flags"} {
		items, err := c.ListResources(ctx, serviceID, kindPath)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
	}
	return all, nil
}

// GetService returns a single service by UUID or by name (requires project lookup).
// environment narrows a name lookup to one environment; a UUID is already
// unambiguous and ignores it.
func (c *Client) GetService(ctx context.Context, idOrName, projectID, environment string) (Service, error) {
	if _, err := uuid.Parse(idOrName); err == nil {
		url := fmt.Sprintf("%s/v1/admin/services/%s", c.base, idOrName)
		return doJSON[Service](c, ctx, http.MethodGet, url, nil, http.StatusOK)
	}
	// Name lookup: list all services and resolve.
	services, err := c.ListServices(ctx, projectID, environment)
	if err != nil {
		return Service{}, err
	}
	return ResolveArg(idOrName, services)
}

// TokenExchangeResult holds the response from a successful token exchange.
type TokenExchangeResult struct {
	Token               string
	ExpiresAt           time.Time
	AllowedEnvironments []string
}

// TokenExchange calls POST /v1/auth/token-exchange and returns a session credential.
// serviceEndpoint is the service's own base URL: the server identifies the
// target service from the request Host, so the configured API base resolves
// nothing. ttl is optional; nil lets the server use its default.
func (c *Client) TokenExchange(ctx context.Context, serviceEndpoint, serviceID string, ttl *int, oidcToken string) (TokenExchangeResult, error) {
	url, err := tokenExchangeURL(serviceEndpoint)
	if err != nil {
		return TokenExchangeResult{}, err
	}
	body := map[string]any{
		"provider":   "developer",
		"oidc_token": oidcToken,
		"service_id": serviceID,
	}
	if ttl != nil {
		body["ttl"] = *ttl
	}
	// Opts out of the canonical status path: token-exchange has a bespoke
	// provider-error taxonomy (mapTokenExchangeError) and a computed result.
	resp, err := c.sendWith(ctx, c.raw, http.MethodPost, url, body)
	if err != nil {
		return TokenExchangeResult{}, err
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		code, msg := mapTokenExchangeError(resp.StatusCode, b)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return TokenExchangeResult{}, clierror.AuthReason(code, msg)
		}
		return TokenExchangeResult{}, clierror.FailedReason(code, msg)
	}

	var raw struct {
		Token               string   `json:"session_token"`
		ExpiresIn           int      `json:"expires_in"`
		AllowedEnvironments []string `json:"allowed_environments"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return TokenExchangeResult{}, fmt.Errorf("decode token-exchange response: %w", err)
	}
	// A 200 without a token must fail here: written to the credentials file, it
	// looks valid to every expiry check while the SDK skips it.
	if raw.Token == "" {
		return TokenExchangeResult{}, fmt.Errorf("token exchange succeeded but returned no session_token")
	}
	return TokenExchangeResult{
		Token:               raw.Token,
		ExpiresAt:           time.Now().Add(time.Duration(raw.ExpiresIn) * time.Second),
		AllowedEnvironments: raw.AllowedEnvironments,
	}, nil
}

// tokenExchangeURL builds the exchange URL on the service's own host. There is
// deliberately no fallback to the API base: that host resolves no service and
// answers a bare "not found".
func tokenExchangeURL(serviceEndpoint string) (string, error) {
	if serviceEndpoint == "" {
		return "", fmt.Errorf("service has no endpoint - Developer WIF exchanges against the service's own host")
	}
	u, err := neturl.Parse(serviceEndpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("service endpoint %q is not an absolute URL", serviceEndpoint)
	}
	return strings.TrimSuffix(serviceEndpoint, "/") + "/v1/auth/token-exchange", nil
}

// mapTokenExchangeError turns the server's machine code into a message that
// names the cause, returning the code too so --format json can expose it. An
// unknown code keeps both the code and the status in the message.
func mapTokenExchangeError(status int, body []byte) (code, msg string) {
	var errResp struct {
		Error string `json:"error"`
	}
	// Same reasoning as mapForbiddenReason: a malformed body just falls
	// through to the default case below.
	json.Unmarshal(body, &errResp) //nolint:errcheck
	code = errResp.Error
	switch code {
	case "developer_wif_disabled":
		return code, "Developer WIF is disabled for this project - enable it in the project's Security add-on settings"
	case "developer_wif_role_insufficient":
		return code, "your project role is not in the Developer WIF role list - a project owner can add it in the Security add-on settings"
	case "developer_wif_not_authorized":
		return code, "you are not a member of this service's project"
	case "frontend_cannot_use_wif":
		return code, "frontend services cannot use Developer WIF"
	case errCodeMobileCannotUseWIF:
		return code, "mobile services cannot use Workload Identity Federation (WIF)"
	case "service_endpoint_required":
		return code, "this request reached the wrong host - Developer WIF exchanges against the service's own endpoint"
	case "wif_token_exchange_failed":
		return code, "your Nexus session was rejected - run 'westyx login' and try again"
	case "not found":
		return code, "no service answers at this endpoint - check the endpoint in 'westyx service list'"
	}
	if code != "" {
		return code, fmt.Sprintf("token exchange failed: %s (HTTP %d)", code, status)
	}
	return "", fmt.Sprintf("token exchange failed with HTTP %d: %s", status, strings.TrimSpace(string(body)))
}

// ResolveArg resolves an ID-or-name argument against a slice of Nameable items.
// If arg is a valid UUID it matches by ID; otherwise case-insensitive name match.
// Returns ErrUsage on zero or multiple matches.
func ResolveArg[T Nameable](arg string, items []T) (T, error) {
	var zero T
	if _, err := uuid.Parse(arg); err == nil {
		for _, item := range items {
			if item.GetID() == arg {
				return item, nil
			}
		}
		return zero, clierror.ErrUsage(fmt.Sprintf("no item with ID %q", arg))
	}

	// Name match (case-insensitive)
	lower := strings.ToLower(arg)
	var matches []T
	for _, item := range items {
		if strings.ToLower(item.GetName()) == lower {
			matches = append(matches, item)
		}
	}
	switch len(matches) {
	case 0:
		return zero, clierror.ErrUsage(fmt.Sprintf("no item matching %q - run list to see options", arg))
	case 1:
		return matches[0], nil
	default:
		var ids []string
		for _, m := range matches {
			ids = append(ids, m.GetID())
		}
		return zero, clierror.ErrUsage(fmt.Sprintf("multiple items match %q (%s) - use the UUID to disambiguate",
			arg, strings.Join(ids, ", ")))
	}
}
