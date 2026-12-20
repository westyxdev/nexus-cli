package output

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
)

func TestResourceRow_NotSetSecret(t *testing.T) {
	row := ResourceRow{Resource: api.Resource{Kind: "secret", Key: "DB_PASSWORD", NotSet: true, Environment: "develop"}, ServiceName: "api", Masked: true}
	assert.Equal(t, []string{"api", "develop", "DB_PASSWORD", NotSet}, row.Cells(false))

	set := ResourceRow{Resource: api.Resource{Kind: "secret", Key: "API_TOKEN", Value: "x"}, ServiceName: "api", Masked: true}
	assert.Equal(t, Mask, set.Cells(false)[3])
}

func TestPrintValue_NotSetSecret(t *testing.T) {
	tests := []struct{ name, format, want string }{
		{"table", "table", "(not set)"},
		{"json", "json", `"not_set":true`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			require.NoError(t, PrintValue(&buf, tt.format, api.Resource{Kind: "secret", Key: "DB_PASSWORD", NotSet: true}, true))
			assert.Contains(t, buf.String(), tt.want)
			assert.NotContains(t, buf.String(), Mask)
		})
	}
}

func TestTrustPolicyRow_JWKSMode(t *testing.T) {
	tests := []struct {
		name     string
		policy   api.TrustPolicy
		wantMode string
	}{
		{
			name:     "default oidc discovery",
			policy:   api.TrustPolicy{ID: "tp-1", Provider: "kubernetes", Subject: "sub", IssuerURL: "https://issuer", Audience: "westyx-nexus"},
			wantMode: "oidc_discovery",
		},
		{
			name:     "explicit null static_jwks treated as unset",
			policy:   api.TrustPolicy{ID: "tp-2", Provider: "kubernetes", StaticJWKS: json.RawMessage(" null ")},
			wantMode: "oidc_discovery",
		},
		{
			name:     "custom jwks_url",
			policy:   api.TrustPolicy{ID: "tp-3", Provider: "kubernetes", JWKSURL: "https://jwks.example.com/keys"},
			wantMode: "jwks_url",
		},
		{
			name:     "static_jwks",
			policy:   api.TrustPolicy{ID: "tp-4", Provider: "kubernetes", StaticJWKS: json.RawMessage(`{"keys":[{"kty":"RSA","kid":"k1"}]}`)},
			wantMode: "static_jwks",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := WrapTrustPolicies([]api.TrustPolicy{tt.policy})
			require.Len(t, rows, 1)
			cells := rows[0].Cells(false)
			require.Len(t, cells, 7)
			assert.Equal(t, tt.wantMode, cells[5])
		})
	}
}
