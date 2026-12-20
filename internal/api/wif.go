package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"strings"
)

// ErrMissingActiveAPIKey is returned when finalizing to api_key fails with HTTP 412 missing_active_api_key.
var ErrMissingActiveAPIKey = errors.New("service has no active backend API key")

// TrustPolicyScope identifies whether a trust policy belongs to a service or a project.
type TrustPolicyScope string

const (
	TrustPolicyScopeService TrustPolicyScope = "service"
	TrustPolicyScopeProject TrustPolicyScope = "project"
)

// TrustPolicy is a WIF trust policy returned by the admin trust-policies endpoints.
type TrustPolicy struct {
	ID               string          `json:"id"`
	Scope            string          `json:"scope"`
	ParentID         string          `json:"parent_id"`
	Provider         string          `json:"provider"`
	IssuerURL        string          `json:"issuer_url"`
	Audience         string          `json:"audience"`
	Subject          string          `json:"subject"`
	ClaimsConstraint map[string]any  `json:"claims_constraint,omitempty"`
	PermissionScope  string          `json:"permission_scope,omitempty"`
	EnvironmentScope string          `json:"environment_scope,omitempty"`
	Description      string          `json:"description,omitempty"`
	JWKSURL          string          `json:"jwks_url,omitempty"`
	StaticJWKS       json.RawMessage `json:"static_jwks,omitempty"`
	CreatedAt        string          `json:"created_at"`
	UpdatedAt        string          `json:"updated_at"`
}

// HasStaticJWKS reports whether StaticJWKS contains a non-null JSON value.
func (p TrustPolicy) HasStaticJWKS() bool {
	trimmed := bytes.TrimSpace(p.StaticJWKS)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// JWKSMode returns the effective JWKS verification mode for the trust policy.
func (p TrustPolicy) JWKSMode() string {
	switch {
	case p.JWKSURL != "":
		return "jwks_url"
	case p.HasStaticJWKS():
		return "static_jwks"
	default:
		return "oidc_discovery"
	}
}

// TrustPolicyRequest is the payload for creating or patching a trust policy.
type TrustPolicyRequest struct {
	Provider         string           `json:"provider,omitempty"`
	IssuerURL        string           `json:"issuer_url,omitempty"`
	Audience         string           `json:"audience,omitempty"`
	Subject          string           `json:"subject,omitempty"`
	ClaimsConstraint *map[string]any  `json:"claims_constraint,omitempty"`
	PermissionScope  string           `json:"permission_scope,omitempty"`
	EnvironmentScope string           `json:"environment_scope,omitempty"`
	Description      *string          `json:"description,omitempty"`
	JWKSURL          *string          `json:"jwks_url,omitempty"`
	StaticJWKS       *json.RawMessage `json:"static_jwks,omitempty"`
}

// AuthMigrationFinalizeRequest carries optional flags for auth-migration complete and cancel.
type AuthMigrationFinalizeRequest struct {
	CleanupServiceTrustPolicies bool `json:"cleanup_service_trust_policies,omitempty"`
	AcknowledgeMissingAPIKey    bool `json:"acknowledge_missing_api_key,omitempty"`
}

// AuthMigrationStatus is the response from GET /v1/admin/services/{id}/auth-migration.
type AuthMigrationStatus struct {
	AuthMode      string `json:"auth_mode"`
	Source        string `json:"source,omitempty"`
	Target        string `json:"target,omitempty"`
	StartedAt     string `json:"started_at,omitempty"`
	DeadlineAt    string `json:"deadline_at,omitempty"`
	ExtensionUsed bool   `json:"extension_used,omitempty"`
	DaysRemaining int    `json:"days_remaining,omitempty"`
}

func (c *Client) trustPoliciesURL(scope TrustPolicyScope, parentID string) (string, error) {
	escaped := neturl.PathEscape(parentID)
	switch scope {
	case TrustPolicyScopeService:
		return fmt.Sprintf("%s/v1/admin/services/%s/trust-policies", c.base, escaped), nil
	case TrustPolicyScopeProject:
		return fmt.Sprintf("%s/v1/admin/projects/%s/trust-policies", c.base, escaped), nil
	default:
		return "", fmt.Errorf("invalid trust policy scope %q", scope)
	}
}

func (c *Client) doNoContent(ctx context.Context, method, endpoint string, body any) error {
	resp, err := c.send(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusNoContent {
		return statusError(resp)
	}
	return nil
}

// ListTrustPolicies returns trust policies for a service or project.
func (c *Client) ListTrustPolicies(ctx context.Context, scope TrustPolicyScope, parentID string) ([]TrustPolicy, error) {
	u, err := c.trustPoliciesURL(scope, parentID)
	if err != nil {
		return nil, err
	}
	return doJSONList[TrustPolicy](c, ctx, u)
}

// GetTrustPolicy fetches a single trust policy by ID.
func (c *Client) GetTrustPolicy(ctx context.Context, scope TrustPolicyScope, parentID, policyID string) (TrustPolicy, error) {
	u, err := c.trustPoliciesURL(scope, parentID)
	if err != nil {
		return TrustPolicy{}, err
	}
	return doJSON[TrustPolicy](c, ctx, http.MethodGet, u+"/"+neturl.PathEscape(policyID), nil, http.StatusOK)
}

// CreateTrustPolicy creates a trust policy under a service or project.
func (c *Client) CreateTrustPolicy(ctx context.Context, scope TrustPolicyScope, parentID string, req TrustPolicyRequest) (TrustPolicy, error) {
	u, err := c.trustPoliciesURL(scope, parentID)
	if err != nil {
		return TrustPolicy{}, err
	}
	return doJSON[TrustPolicy](c, ctx, http.MethodPost, u, req, http.StatusCreated)
}

// UpdateTrustPolicy patches an existing trust policy.
func (c *Client) UpdateTrustPolicy(ctx context.Context, scope TrustPolicyScope, parentID, policyID string, req TrustPolicyRequest) (TrustPolicy, error) {
	u, err := c.trustPoliciesURL(scope, parentID)
	if err != nil {
		return TrustPolicy{}, err
	}
	return doJSON[TrustPolicy](c, ctx, http.MethodPatch, u+"/"+neturl.PathEscape(policyID), req, http.StatusOK)
}

// DeleteTrustPolicy removes a trust policy by ID.
func (c *Client) DeleteTrustPolicy(ctx context.Context, scope TrustPolicyScope, parentID, policyID string) error {
	u, err := c.trustPoliciesURL(scope, parentID)
	if err != nil {
		return err
	}
	return c.doNoContent(ctx, http.MethodDelete, u+"/"+neturl.PathEscape(policyID), nil)
}

// GetAuthMigration returns the current authentication mode and migration status of a service.
func (c *Client) GetAuthMigration(ctx context.Context, serviceID string) (AuthMigrationStatus, error) {
	u := fmt.Sprintf("%s/v1/admin/services/%s/auth-migration", c.base, neturl.PathEscape(serviceID))
	return doJSON[AuthMigrationStatus](c, ctx, http.MethodGet, u, nil, http.StatusOK)
}

// StartAuthMigration begins a dual-mode migration to target ("wif" or "api_key").
func (c *Client) StartAuthMigration(ctx context.Context, serviceID, target string) error {
	u := fmt.Sprintf("%s/v1/admin/services/%s/auth-migration/start", c.base, neturl.PathEscape(serviceID))
	return c.doNoContent(ctx, http.MethodPost, u, map[string]string{"target": target})
}

func (c *Client) doAuthMigrationFinalize(ctx context.Context, endpoint string, opts AuthMigrationFinalizeRequest) error {
	var payload any
	if opts.CleanupServiceTrustPolicies || opts.AcknowledgeMissingAPIKey {
		payload = opts
	}
	resp, err := c.send(ctx, http.MethodPost, endpoint, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusPreconditionFailed {
		var body struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &body) == nil && body.Error == "missing_active_api_key" {
			return fmt.Errorf("%w: %s", ErrMissingActiveAPIKey, strings.TrimSpace(string(b)))
		}
	}
	return fmt.Errorf("%s %s: server returned %d: %s",
		resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, string(b))
}

// CompleteAuthMigration finalizes an active migration and switches the service exclusively to the target mode.
func (c *Client) CompleteAuthMigration(ctx context.Context, serviceID string, opts AuthMigrationFinalizeRequest) error {
	u := fmt.Sprintf("%s/v1/admin/services/%s/auth-migration/complete", c.base, neturl.PathEscape(serviceID))
	return c.doAuthMigrationFinalize(ctx, u, opts)
}

// CancelAuthMigration aborts an active migration and reverts the service to its source mode.
func (c *Client) CancelAuthMigration(ctx context.Context, serviceID string, opts AuthMigrationFinalizeRequest) error {
	u := fmt.Sprintf("%s/v1/admin/services/%s/auth-migration/cancel", c.base, neturl.PathEscape(serviceID))
	return c.doAuthMigrationFinalize(ctx, u, opts)
}

// ExtendAuthMigration extends an active migration deadline by additionalDays.
func (c *Client) ExtendAuthMigration(ctx context.Context, serviceID string, additionalDays int) error {
	u := fmt.Sprintf("%s/v1/admin/services/%s/auth-migration/extend", c.base, neturl.PathEscape(serviceID))
	return c.doNoContent(ctx, http.MethodPost, u, map[string]int{"additional_days": additionalDays})
}
