package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
)

type fakeServiceUmbrellaAPI struct {
	services   []api.Service
	byID       map[string]api.Service
	linkCalls  []struct{ svcID, umbID string }
	unlinkCall []struct{ svcID, umbID string }
	linkErr    error
	unlinkErr  error
}

func (f *fakeServiceUmbrellaAPI) ListServices(_ context.Context, _, environment string) ([]api.Service, error) {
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

func (f *fakeServiceUmbrellaAPI) GetService(_ context.Context, idOrName, _, environment string) (api.Service, error) {
	if svc, ok := f.byID[idOrName]; ok {
		return svc, nil
	}
	listed, _ := f.ListServices(context.Background(), "", environment)
	return api.ResolveArg(idOrName, listed)
}

func (f *fakeServiceUmbrellaAPI) LinkUmbrella(_ context.Context, serviceID, umbrellaID string) error {
	f.linkCalls = append(f.linkCalls, struct{ svcID, umbID string }{serviceID, umbrellaID})
	return f.linkErr
}

func (f *fakeServiceUmbrellaAPI) UnlinkUmbrella(_ context.Context, serviceID, umbrellaID string) error {
	f.unlinkCall = append(f.unlinkCall, struct{ svcID, umbID string }{serviceID, umbrellaID})
	return f.unlinkErr
}

func TestRunServiceUmbrellaList(t *testing.T) {
	t.Parallel()

	svcID := "11111111-1111-1111-1111-111111111111"
	umbOwnID := "22222222-2222-2222-2222-222222222222"
	umbCrossID := "33333333-3333-3333-3333-333333333333"

	apiMock := &fakeServiceUmbrellaAPI{
		services: []api.Service{
			{ID: svcID, Name: "payments", Kind: "backend", Env: "prod"},
			{ID: umbOwnID, Name: "be-common", Kind: "backend", Env: "prod", IsUmbrella: true},
			{ID: umbCrossID, Name: "cross-flags", Kind: "shared", Env: "prod", IsUmbrella: true},
		},
		byID: map[string]api.Service{
			svcID: {
				ID: svcID, Name: "payments", Kind: "backend", Env: "prod",
				UmbrellaIDs: []string{umbOwnID, umbCrossID},
			},
		},
	}

	t.Run("table format lists resolved umbrellas", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "table"

		require.NoError(t, RunServiceUmbrellaList(context.Background(), env, apiMock, "payments", "prod"))
		s := out.String()
		assert.Contains(t, s, "ID")
		assert.Contains(t, s, "NAME")
		assert.Contains(t, s, "KIND")
		assert.Contains(t, s, "ENV")
		assert.Contains(t, s, "be-common")
		assert.Contains(t, s, "cross-flags")
		assert.Contains(t, s, "shared")
	})

	t.Run("json format encodes umbrella array", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"

		require.NoError(t, RunServiceUmbrellaList(context.Background(), env, apiMock, svcID, ""))
		var got []api.Service
		require.NoError(t, json.Unmarshal(out.Bytes(), &got))
		require.Len(t, got, 2)
		assert.Equal(t, "be-common", got[0].Name)
		assert.Equal(t, "cross-flags", got[1].Name)
	})

	t.Run("plain format outputs umbrella names", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "plain"

		require.NoError(t, RunServiceUmbrellaList(context.Background(), env, apiMock, "payments", "prod"))
		assert.Equal(t, "be-common\ncross-flags\n", out.String())
	})

	t.Run("missing umbrella ID falls back to ID and warns on stderr", func(t *testing.T) {
		t.Parallel()
		missingID := "44444444-4444-4444-4444-444444444444"
		partialAPI := &fakeServiceUmbrellaAPI{
			services: apiMock.services,
			byID: map[string]api.Service{
				svcID: {
					ID: svcID, Name: "payments", Kind: "backend", Env: "prod",
					UmbrellaIDs: []string{umbOwnID, missingID},
				},
			},
		}
		var out, errBuf bytes.Buffer
		env := testEnv(&out)
		env.Err = &errBuf
		env.Format = "table"

		require.NoError(t, RunServiceUmbrellaList(context.Background(), env, partialAPI, svcID, ""))
		assert.Contains(t, out.String(), "be-common")
		assert.Contains(t, out.String(), missingID)
		assert.Contains(t, errBuf.String(), "warning: could not resolve umbrella "+missingID)
	})
}

func TestRunServiceUmbrellaLink(t *testing.T) {
	t.Parallel()

	services := []api.Service{
		{ID: "svc-1", Name: "payments", Kind: "backend", Env: "prod"},
		{ID: "svc-2", Name: "orders", Kind: "backend", Env: "prod"},
		{ID: "umb-1", Name: "be-common", Kind: "backend", Env: "prod", IsUmbrella: true},
		{ID: "umb-2", Name: "cross-flags", Kind: "shared", Env: "prod", IsUmbrella: true},
	}

	t.Run("links own-kind umbrella and shared cross umbrella", func(t *testing.T) {
		t.Parallel()
		f := &fakeServiceUmbrellaAPI{services: services}
		var out bytes.Buffer
		env := testEnv(&out)

		require.NoError(t, RunServiceUmbrellaLink(context.Background(), env, f, "payments", "be-common", "prod"))
		require.NoError(t, RunServiceUmbrellaLink(context.Background(), env, f, "be-common", "cross-flags", "prod"))
		require.Len(t, f.linkCalls, 2)
		assert.Equal(t, "svc-1", f.linkCalls[0].svcID)
		assert.Equal(t, "umb-1", f.linkCalls[0].umbID)
		assert.Equal(t, "umb-1", f.linkCalls[1].svcID)
		assert.Equal(t, "umb-2", f.linkCalls[1].umbID)
		assert.Contains(t, out.String(), "✓ Linked service payments to umbrella be-common (backend).")
	})

	t.Run("UUID service resolves umbrella in service env despite different envFilter", func(t *testing.T) {
		t.Parallel()
		prodSvcUUID := "11111111-1111-1111-1111-111111111111"
		f := &fakeServiceUmbrellaAPI{
			services: []api.Service{
				{ID: "umb-prod", Name: "shared", Kind: "backend", Env: "prod", IsUmbrella: true},
				{ID: "umb-stg", Name: "shared", Kind: "backend", Env: "staging", IsUmbrella: true},
			},
			byID: map[string]api.Service{
				prodSvcUUID: {ID: prodSvcUUID, Name: "payments", Kind: "backend", Env: "prod"},
			},
		}
		var out bytes.Buffer
		env := testEnv(&out)

		require.NoError(t, RunServiceUmbrellaLink(context.Background(), env, f, prodSvcUUID, "shared", "staging"))
		require.Len(t, f.linkCalls, 1)
		assert.Equal(t, "umb-prod", f.linkCalls[0].umbID)

		require.NoError(t, RunServiceUmbrellaUnlink(context.Background(), env, f, prodSvcUUID, "shared", "staging", true))
		require.Len(t, f.unlinkCall, 1)
		assert.Equal(t, "umb-prod", f.unlinkCall[0].umbID)
	})

	t.Run("rejects non-umbrella target", func(t *testing.T) {
		t.Parallel()
		f := &fakeServiceUmbrellaAPI{services: services}
		var out bytes.Buffer
		env := testEnv(&out)

		err := RunServiceUmbrellaLink(context.Background(), env, f, "payments", "orders", "prod")
		assertExit(t, err, 2)
		assert.Contains(t, err.Error(), "not an umbrella service")
		assert.Empty(t, f.linkCalls)
	})

	t.Run("json and plain formats", func(t *testing.T) {
		t.Parallel()
		f := &fakeServiceUmbrellaAPI{services: services}
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"

		require.NoError(t, RunServiceUmbrellaLink(context.Background(), env, f, "payments", "cross-flags", "prod"))
		var got map[string]any
		require.NoError(t, json.Unmarshal(out.Bytes(), &got))
		assert.Equal(t, true, got["linked"])
		assert.Equal(t, "umb-2", got["umbrella_id"])

		out.Reset()
		env.Format = "plain"
		require.NoError(t, RunServiceUmbrellaLink(context.Background(), env, f, "payments", "cross-flags", "prod"))
		assert.Equal(t, "umb-2\n", out.String())
	})

	t.Run("links regular service directly to shared cross umbrella", func(t *testing.T) {
		t.Parallel()
		withMobile := append(append([]api.Service(nil), services...), api.Service{ID: "svc-mobile", Name: "ios-app", Kind: "mobile", Env: "prod"})
		f := &fakeServiceUmbrellaAPI{services: withMobile}
		var out bytes.Buffer
		env := testEnv(&out)

		require.NoError(t, RunServiceUmbrellaLink(context.Background(), env, f, "payments", "cross-flags", "prod"))
		require.NoError(t, RunServiceUmbrellaLink(context.Background(), env, f, "ios-app", "cross-flags", "prod"))
		require.Len(t, f.linkCalls, 2)
		assert.Equal(t, "svc-1", f.linkCalls[0].svcID)
		assert.Equal(t, "umb-2", f.linkCalls[0].umbID)
		assert.Equal(t, "svc-mobile", f.linkCalls[1].svcID)
		assert.Equal(t, "umb-2", f.linkCalls[1].umbID)
		assert.Contains(t, out.String(), "✓ Linked service payments to umbrella cross-flags (shared).")
		assert.Contains(t, out.String(), "✓ Linked service ios-app to umbrella cross-flags (shared).")
	})

	t.Run("help text documents direct shared cross umbrella linking", func(t *testing.T) {
		t.Parallel()
		assert.Contains(t, serviceUmbrellaLinkCmd.Long, "backend, frontend, mobile")
		assert.Contains(t, serviceUmbrellaLinkCmd.Long, "directly to a shared cross umbrella")
		assert.Contains(t, serviceUmbrellaLinkCmd.Example, "westyx service umbrella link backend platform-flags")
	})

	t.Run("surfaces server 409 error", func(t *testing.T) {
		t.Parallel()
		f := &fakeServiceUmbrellaAPI{
			services: services,
			linkErr:  errors.New(`POST /v1/admin/services/svc-1/umbrellas: server returned 409: {"error":"kind_mismatch"}`),
		}
		var out bytes.Buffer
		env := testEnv(&out)

		err := RunServiceUmbrellaLink(context.Background(), env, f, "payments", "be-common", "prod")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "kind_mismatch")
	})
}

func TestRunServiceUmbrellaUnlink(t *testing.T) {
	t.Parallel()

	services := []api.Service{
		{ID: "svc-1", Name: "payments", Kind: "backend", Env: "prod"},
		{ID: "umb-1", Name: "be-common", Kind: "backend", Env: "prod", IsUmbrella: true},
	}

	t.Run("refuses non-TTY without --yes", func(t *testing.T) {
		t.Parallel()
		f := &fakeServiceUmbrellaAPI{services: services}
		var out bytes.Buffer
		env := testEnv(&out)

		assertExit(t, RunServiceUmbrellaUnlink(context.Background(), env, f, "payments", "be-common", "prod", false), 2)
		assert.Empty(t, f.unlinkCall)
	})

	t.Run("TTY confirm and decline", func(t *testing.T) {
		t.Parallel()
		f := &fakeServiceUmbrellaAPI{services: services}
		var out bytes.Buffer
		env := testEnv(&out)
		env.In = strings.NewReader("n\n")

		require.NoError(t, RunServiceUmbrellaUnlink(context.Background(), env, f, "payments", "be-common", "prod", false))
		assert.Empty(t, f.unlinkCall)

		out.Reset()
		env.In = strings.NewReader("y\n")
		require.NoError(t, RunServiceUmbrellaUnlink(context.Background(), env, f, "payments", "be-common", "prod", false))
		require.Len(t, f.unlinkCall, 1)
		assert.Contains(t, out.String(), "✓ Unlinked umbrella be-common from service payments.")
	})

	t.Run("--yes with json and plain formats", func(t *testing.T) {
		t.Parallel()
		f := &fakeServiceUmbrellaAPI{services: services}
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"

		require.NoError(t, RunServiceUmbrellaUnlink(context.Background(), env, f, "payments", "be-common", "prod", true))
		var got map[string]any
		require.NoError(t, json.Unmarshal(out.Bytes(), &got))
		assert.Equal(t, true, got["unlinked"])

		out.Reset()
		env.Format = "plain"
		require.NoError(t, RunServiceUmbrellaUnlink(context.Background(), env, f, "payments", "be-common", "prod", true))
		assert.Equal(t, "umb-1\n", out.String())
	})
}
