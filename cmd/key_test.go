package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
)

type fakeKeyAPI struct {
	keys       []api.APIKey
	services   []api.Service
	created    api.APIKeyCreated
	listErr    error
	createErr  error
	revokeErr  error
	createReqs []api.CreateAPIKeyRequest
	revokedIDs []string
}

func (f *fakeKeyAPI) ListAPIKeys(_ context.Context, _ string) ([]api.APIKey, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.keys, nil
}

func (f *fakeKeyAPI) CreateAPIKey(_ context.Context, _ string, req api.CreateAPIKeyRequest) (api.APIKeyCreated, error) {
	f.createReqs = append(f.createReqs, req)
	if f.createErr != nil {
		return api.APIKeyCreated{}, f.createErr
	}
	if f.created.ID == "" {
		return api.APIKeyCreated{
			RawKey:     "wxs_live_secret_token",
			ID:         "key-new",
			Capability: req.Capability,
			Scope:      req.Scope,
			KeyScope:   req.KeyScope,
			Name:       req.Name,
			KeyPrefix:  "wxs_live",
			CreatedAt:  time.Now(),
		}, nil
	}
	return f.created, nil
}

func (f *fakeKeyAPI) RevokeAPIKey(_ context.Context, _, keyID string) error {
	f.revokedIDs = append(f.revokedIDs, keyID)
	return f.revokeErr
}

func (f *fakeKeyAPI) ListServices(_ context.Context, _, environment string) ([]api.Service, error) {
	if environment == "" {
		return f.services, nil
	}
	var out []api.Service
	for _, s := range f.services {
		if s.Env == environment {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeKeyAPI) GetService(_ context.Context, idOrName, _, environment string) (api.Service, error) {
	listed, _ := f.ListServices(context.Background(), "", environment)
	return api.ResolveArg(idOrName, listed)
}

func TestRunKeyList(t *testing.T) {
	t.Parallel()
	envName := "prod"
	exp := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)

	f := &fakeKeyAPI{
		services: []api.Service{{ID: "svc-1", Name: "payments", Env: "prod"}},
		keys: []api.APIKey{
			{
				ID: "key-1", Name: "payments-read", KeyPrefix: "wxs_1111",
				Capability: "backend", Scope: "service", KeyScope: "read",
				ServiceID: "svc-1", ExpiresAt: &exp,
			},
			{
				ID: "key-2", Name: "prod-env", KeyPrefix: "wxp_2222",
				Capability: "frontend", Scope: "env", KeyScope: "write",
				Env: &envName,
			},
		},
	}

	t.Run("table format renders columns and resolved service name", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "table"

		require.NoError(t, RunKeyList(context.Background(), env, f))
		s := out.String()
		for _, want := range []string{"ID", "NAME", "PREFIX", "CAPABILITY", "SCOPE", "KEY_SCOPE", "ENV/SERVICE", "EXPIRES_AT", "payments", "prod", "never", "wxs_1111"} {
			assert.Contains(t, s, want)
		}
	})

	t.Run("json and plain formats", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"
		require.NoError(t, RunKeyList(context.Background(), env, f))

		var decoded []api.APIKey
		require.NoError(t, json.Unmarshal(out.Bytes(), &decoded))
		require.Len(t, decoded, 2)

		out.Reset()
		env.Format = "plain"
		require.NoError(t, RunKeyList(context.Background(), env, f))
		assert.Equal(t, "key-1\nkey-2\n", out.String())
	})
}

func TestRunKeyCreate(t *testing.T) {
	t.Parallel()
	services := []api.Service{
		{ID: "svc-be", Name: "payments", Kind: "backend", Env: "prod"},
		{ID: "svc-fe", Name: "webapp", Kind: "frontend", Env: "prod"},
		{ID: "svc-mob", Name: "ios-app", Kind: "mobile", Env: "prod"},
		{ID: "svc-sh", Name: "cross", Kind: "shared", Env: "prod", IsUmbrella: true},
	}

	cases := []struct {
		name           string
		format         string
		opts           KeyCreateOpts
		wantExit       int
		wantErr        string
		wantCap        string
		wantKeyScope   string
		wantServiceID  string
		wantEnv        string
		wantRawPrinted bool
	}{
		{
			name:     "missing scope exits 2",
			format:   "table",
			opts:     KeyCreateOpts{},
			wantExit: 2,
		},
		{
			name:     "service scope without --service exits 2",
			format:   "table",
			opts:     KeyCreateOpts{Scope: "service"},
			wantExit: 2,
		},
		{
			name:     "env scope without --env exits 2",
			format:   "table",
			opts:     KeyCreateOpts{Scope: "env"},
			wantExit: 2,
		},
		{
			name:     "env scope with --service exits 2",
			format:   "table",
			opts:     KeyCreateOpts{Scope: "env", Env: "prod", Service: "payments"},
			wantExit: 2,
		},
		{
			name:     "project scope with explicit --env exits 2",
			format:   "table",
			opts:     KeyCreateOpts{Scope: "project", Env: "prod", EnvExplicit: true},
			wantExit: 2,
		},
		{
			name:     "invalid --key-scope exits 2",
			format:   "table",
			opts:     KeyCreateOpts{Scope: "project", KeyScope: "admin"},
			wantExit: 2,
		},
		{
			name:     "shared service without explicit capability exits 2",
			format:   "table",
			opts:     KeyCreateOpts{Scope: "service", Service: "cross", Env: "prod"},
			wantExit: 2,
		},
		{
			name:           "service scope infers frontend capability and defaults key-scope to read",
			format:         "table",
			opts:           KeyCreateOpts{Scope: "service", Service: "webapp", Env: "prod", Name: "web-key"},
			wantCap:        "frontend",
			wantKeyScope:   "read",
			wantServiceID:  "svc-fe",
			wantRawPrinted: true,
		},
		{
			name:           "service scope infers frontend capability for mobile service",
			format:         "table",
			opts:           KeyCreateOpts{Scope: "service", Service: "ios-app", Env: "prod", Name: "ios-key"},
			wantCap:        "frontend",
			wantKeyScope:   "read",
			wantServiceID:  "svc-mob",
			wantRawPrinted: true,
		},
		{
			name:           "service scope allows explicit frontend capability for mobile service",
			format:         "table",
			opts:           KeyCreateOpts{Scope: "service", Service: "ios-app", Env: "prod", Capability: "frontend", Name: "ios-explicit"},
			wantCap:        "frontend",
			wantKeyScope:   "read",
			wantServiceID:  "svc-mob",
			wantRawPrinted: true,
		},
		{
			name:     "service scope rejects explicit backend capability for mobile service",
			format:   "table",
			opts:     KeyCreateOpts{Scope: "service", Service: "ios-app", Env: "prod", Capability: "backend", Name: "ios-bad"},
			wantExit: 2,
		},
		{
			name:           "service scope respects explicit capability and write key-scope with plain output",
			format:         "plain",
			opts:           KeyCreateOpts{Scope: "service", Service: "payments", Env: "prod", Capability: "backend", KeyScope: "write", Name: "ci-write"},
			wantCap:        "backend",
			wantKeyScope:   "write",
			wantServiceID:  "svc-be",
			wantRawPrinted: true,
		},
		{
			name:           "env scope defaults capability to backend and outputs json",
			format:         "json",
			opts:           KeyCreateOpts{Scope: "env", Env: "staging", Name: "staging-ro"},
			wantCap:        "backend",
			wantKeyScope:   "read",
			wantEnv:        "staging",
			wantRawPrinted: true,
		},
		{
			name:           "project scope ignores inherited default env",
			format:         "table",
			opts:           KeyCreateOpts{Scope: "project", Env: "prod", EnvExplicit: false, Name: "proj-ro"},
			wantCap:        "backend",
			wantKeyScope:   "read",
			wantRawPrinted: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := require.New(t)
			is := assert.New(t)

			f := &fakeKeyAPI{services: services}
			var out bytes.Buffer
			env := testEnv(&out)
			env.Format = tc.format

			err := RunKeyCreate(context.Background(), env, f, tc.opts)
			if tc.wantExit != 0 {
				assertExit(t, err, tc.wantExit)
				is.Empty(f.createReqs)
				return
			}
			if tc.wantErr != "" {
				req.Error(err)
				is.Contains(err.Error(), tc.wantErr)
				return
			}
			req.NoError(err)
			req.Len(f.createReqs, 1)
			sent := f.createReqs[0]
			is.Equal(tc.wantCap, sent.Capability)
			is.Equal(tc.wantKeyScope, sent.KeyScope)
			is.Equal(tc.wantServiceID, sent.ServiceID)
			is.Equal(tc.wantEnv, sent.Env)
			assertKeyCreateOutput(t, tc.format, out.String(), tc.wantRawPrinted)
		})
	}
}

func assertKeyCreateOutput(t *testing.T, format, raw string, wantRawPrinted bool) {
	t.Helper()
	req := require.New(t)
	is := assert.New(t)
	switch format {
	case "plain":
		is.Equal("wxs_live_secret_token\n", raw)
	case "json":
		var created api.APIKeyCreated
		req.NoError(json.Unmarshal([]byte(raw), &created))
		is.Equal("wxs_live_secret_token", created.RawKey)
	default:
		if wantRawPrinted {
			is.Contains(raw, "wxs_live_secret_token")
			is.Contains(raw, "will not be shown again")
		}
	}
}

func TestRunKeyCreate_QuietOutputsRawKey(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"table", "plain", "json"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			f := &fakeKeyAPI{}
			var out bytes.Buffer
			env := testEnv(&out)
			env.Format = format
			env.Quiet = true

			require.NoError(t, RunKeyCreate(context.Background(), env, f, KeyCreateOpts{
				Scope: "project",
				Name:  "ci-quiet",
			}))
			assert.Contains(t, out.String(), "wxs_live_secret_token")
			if format == "table" {
				assert.Equal(t, "wxs_live_secret_token\n", out.String())
			}
		})
	}
}

func TestRunKeyRevoke(t *testing.T) {
	t.Parallel()
	id1 := "11111111-1111-1111-1111-111111111111"
	id2 := "22222222-2222-2222-2222-222222222222"
	id3 := "33333333-3333-3333-3333-333333333333"
	keys := []api.APIKey{
		{ID: id1, Name: "ci-deploy", KeyPrefix: "wxs_aaaa"},
		{ID: id2, Name: "ci-reader", KeyPrefix: "wxs_bbbb"},
		{ID: id3, Name: "", KeyPrefix: "wxs_cccc"},
	}

	t.Run("refuses non-TTY without --yes", func(t *testing.T) {
		t.Parallel()
		f := &fakeKeyAPI{keys: keys}
		var out bytes.Buffer
		env := testEnv(&out)

		assertExit(t, RunKeyRevoke(context.Background(), env, f, id1, false), 2)
		assert.Empty(t, f.revokedIDs)
	})

	t.Run("rejects partial name prefix even when unique", func(t *testing.T) {
		t.Parallel()
		f := &fakeKeyAPI{keys: []api.APIKey{{ID: id1, Name: "ci-prod", KeyPrefix: "wxs_aaaa"}}}
		var out bytes.Buffer
		env := testEnv(&out)

		err := RunKeyRevoke(context.Background(), env, f, "ci", true)
		assertExit(t, err, 2)
		assert.Contains(t, err.Error(), "no API key matching")
		assert.Empty(t, f.revokedIDs)
	})

	t.Run("ambiguous key_prefix exits 2", func(t *testing.T) {
		t.Parallel()
		f := &fakeKeyAPI{keys: keys}
		var out bytes.Buffer
		env := testEnv(&out)

		err := RunKeyRevoke(context.Background(), env, f, "wxs_", true)
		assertExit(t, err, 2)
		assert.Contains(t, err.Error(), "multiple API keys match")
		assert.Empty(t, f.revokedIDs)
	})

	t.Run("unambiguous key_prefix revokes on TTY confirm", func(t *testing.T) {
		t.Parallel()
		f := &fakeKeyAPI{keys: keys}
		var out bytes.Buffer
		env := testEnv(&out)
		env.In = strings.NewReader("y\n")

		require.NoError(t, RunKeyRevoke(context.Background(), env, f, "wxs_bbbb", false))
		assert.Equal(t, []string{id2}, f.revokedIDs)
		assert.Contains(t, out.String(), `✓ API key "ci-reader" (wxs_bbbb) revoked.`)
	})

	t.Run("empty name falls back to key ID cleanly", func(t *testing.T) {
		t.Parallel()
		f := &fakeKeyAPI{keys: keys}
		var out bytes.Buffer
		env := testEnv(&out)
		env.In = strings.NewReader("y\n")

		require.NoError(t, RunKeyRevoke(context.Background(), env, f, "wxs_cccc", false))
		assert.Equal(t, []string{id3}, f.revokedIDs)
		assert.Contains(t, out.String(), "Revoke API key 33333333-3333-3333-3333-333333333333 (wxs_cccc)?")
		assert.Contains(t, out.String(), "✓ API key 33333333-3333-3333-3333-333333333333 (wxs_cccc) revoked.")
	})

	t.Run("exact name with --yes and json output", func(t *testing.T) {
		t.Parallel()
		f := &fakeKeyAPI{keys: keys}
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"

		require.NoError(t, RunKeyRevoke(context.Background(), env, f, "ci-deploy", true))
		assert.Equal(t, []string{id1}, f.revokedIDs)
		var got map[string]any
		require.NoError(t, json.Unmarshal(out.Bytes(), &got))
		assert.Equal(t, true, got["revoked"])
		assert.Equal(t, id1, got["id"])
	})
}
