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

func TestRunResourceDelete_Flag(t *testing.T) {
	t.Parallel()
	services := []api.Service{{ID: "svc-1", Name: "web", Env: "prod"}}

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
			name:      "TTY confirm deletes flag",
			format:    "table",
			in:        "y\n",
			wantCalls: 1,
			wantOut:   `✓ flag "checkout_v2" deleted from web.`,
		},
		{
			name:      "--yes with plain output",
			format:    "plain",
			yes:       true,
			wantCalls: 1,
			wantOut:   "checkout_v2\n",
		},
		{
			name:      "--yes with json output",
			format:    "json",
			yes:       true,
			wantCalls: 1,
			wantOut:   `"kind":"flag"`,
		},
		{
			name:      "409 dependency conflict",
			format:    "table",
			yes:       true,
			deleteErr: &api.ErrDependencyConflict{Kind: "flag", Key: "checkout_v2", Detail: "referenced by config CHECKOUT_MODE"},
			wantCalls: 1,
			wantErr:   "conflict (referenced by config CHECKOUT_MODE)",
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

			err := RunResourceDelete(context.Background(), env, f, flagKind, ResourceDeleteArgs{
				Key:         "checkout_v2",
				Service:     "web",
				Environment: "prod",
				Yes:         tc.yes,
			})
			is.Len(f.flagDeletes, tc.wantCalls)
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
