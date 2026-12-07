package api

import (
	"context"
	"fmt"
	"net/http"
	neturl "net/url"
	"time"
)

// APIKey is an active project API key's metadata (hashes are never returned).
type APIKey struct {
	ID         string     `json:"id"`
	ServiceID  string     `json:"service_id,omitempty"`
	ProjectID  string     `json:"project_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	KeyPrefix  string     `json:"key_prefix,omitempty"`
	Capability string     `json:"capability,omitempty"`
	Scope      string     `json:"scope,omitempty"`
	KeyScope   string     `json:"key_scope,omitempty"`
	Env        *string    `json:"env,omitempty"`
	DevEnvID   *string    `json:"dev_env_id,omitempty"`
	CreatedBy  string     `json:"created_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// CreateAPIKeyRequest is the body for POST /v1/admin/projects/{id}/keys.
type CreateAPIKeyRequest struct {
	Scope      string `json:"scope,omitempty"`
	Capability string `json:"capability,omitempty"`
	KeyScope   string `json:"key_scope,omitempty"`
	ServiceID  string `json:"service_id,omitempty"`
	Env        string `json:"env,omitempty"`
	Name       string `json:"name,omitempty"`
}

// APIKeyCreated is the 201 response from POST /v1/admin/projects/{id}/keys.
type APIKeyCreated struct {
	RawKey     string     `json:"raw_key"`
	ID         string     `json:"id"`
	Capability string     `json:"capability"`
	Scope      string     `json:"scope"`
	KeyScope   string     `json:"key_scope"`
	Name       string     `json:"name"`
	KeyPrefix  string     `json:"key_prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

// ListAPIKeys returns active API keys visible to the caller for projectID.
func (c *Client) ListAPIKeys(ctx context.Context, projectID string) ([]APIKey, error) {
	endpoint := fmt.Sprintf("%s/v1/admin/projects/%s/keys", c.base, neturl.PathEscape(projectID))
	return doJSONList[APIKey](c, ctx, endpoint)
}

// CreateAPIKey mints a new API key under projectID and returns the one-time raw key.
func (c *Client) CreateAPIKey(ctx context.Context, projectID string, req CreateAPIKeyRequest) (APIKeyCreated, error) {
	endpoint := fmt.Sprintf("%s/v1/admin/projects/%s/keys", c.base, neturl.PathEscape(projectID))
	return doJSON[APIKeyCreated](c, ctx, http.MethodPost, endpoint, req, http.StatusCreated)
}

// RevokeAPIKey revokes keyID under projectID.
func (c *Client) RevokeAPIKey(ctx context.Context, projectID, keyID string) error {
	endpoint := fmt.Sprintf("%s/v1/admin/projects/%s/keys/%s",
		c.base, neturl.PathEscape(projectID), neturl.PathEscape(keyID))
	resp, err := c.send(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return &ErrNotFound{Key: keyID}
	default:
		return statusError(resp)
	}
}
