package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// TunnelTokenResponse is returned by POST /v1/admin/tunnel/token.
type TunnelTokenResponse struct {
	Token        string    `json:"token"`
	ExpiresAt    time.Time `json:"expires_at"`
	AllowedSlugs []string  `json:"allowed_slugs,omitempty"`
}

// MintTunnelToken mints a short-lived (5-minute) Ed25519 hub ticket for data-plane
// wxnet connections via POST /v1/admin/tunnel/token.
func (c *Client) MintTunnelToken(ctx context.Context) (token string, expiresAt time.Time, err error) {
	url := fmt.Sprintf("%s/v1/admin/tunnel/token", strings.TrimRight(c.base, "/"))
	resp, err := c.send(ctx, http.MethodPost, url, nil)
	if err != nil {
		return "", time.Time{}, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, statusError(resp)
	}
	var out TunnelTokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", time.Time{}, fmt.Errorf("decode tunnel token response: %w", err)
	}
	if strings.TrimSpace(out.Token) == "" {
		return "", time.Time{}, errors.New("tunnel token response missing token")
	}
	return out.Token, out.ExpiresAt, nil
}
