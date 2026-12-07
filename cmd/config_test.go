package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
)

func TestRunResourceDelete_Config(t *testing.T) {
	t.Parallel()
	services := []api.Service{{ID: "svc-1", Name: "api", Env: "staging"}}

	cases := []struct {
		name      string
		format    string
		in        string
		yes       bool
		deleteErr error
		wantCalls int
		wantExit  int
		wantOut   string
		wantErr   string
	}{
		{
			name:     "non-TTY without --yes refuses",
			format:   "table",
			wantExit: 2,
		},
		{
			name:      "TTY confirm deletes and prints table message",
			format:    "table",
			in:        "y\n",
			wantCalls: 1,
			wantOut:   `✓ config "APP_PORT" deleted from api.`,
		},
		{
			name:      "TTY decline cancels without API call",
			format:    "table",
			in:        "n\n",
			wantCalls: 0,
			wantOut:   "cancelled",
		},
		{
			name:      "--yes with plain output",
			format:    "plain",
			yes:       true,
			wantCalls: 1,
			wantOut:   "APP_PORT\n",
		},
		{
			name:      "--yes with json output",
			format:    "json",
			yes:       true,
			wantCalls: 1,
			wantOut:   `"kind":"config"`,
		},
		{
			name:      "409 conflict surfaced clearly",
			format:    "table",
			yes:       true,
			deleteErr: &api.ErrDependencyConflict{Kind: "config", Key: "APP_PORT", Detail: "dependency_exists"},
			wantCalls: 1,
			wantErr:   "still referenced by an active config",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := require.New(t)
			is := assert.New(t)

			f := &fakeResourceAPI{services: services, deleteErr: tc.deleteErr}
			var out, errBuf bytes.Buffer
			env := testEnv(&out)
			env.Err = &errBuf
			env.Format = tc.format
			if tc.in != "" {
				env.In = strings.NewReader(tc.in)
			}

			err := RunResourceDelete(context.Background(), env, f, configKind, ResourceDeleteArgs{
				Key:         "APP_PORT",
				Service:     "api",
				Environment: "staging",
				Yes:         tc.yes,
			})
			is.Len(f.configDeletes, tc.wantCalls)
			if tc.wantExit != 0 {
				assertExit(t, err, tc.wantExit)
				return
			}
			if tc.wantErr != "" {
				req.Error(err)
				is.Contains(err.Error(), tc.wantErr)
				return
			}
			req.NoError(err)
			if tc.format == "json" {
				var decoded map[string]any
				req.NoError(json.Unmarshal(out.Bytes(), &decoded))
				is.Equal(true, decoded["deleted"])
			}
			is.Contains(out.String(), tc.wantOut)
		})
	}
}
