package output

import (
	"bytes"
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
