package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpsertFlag_ExistingServiceFlag_UsesToggleEndpoint(t *testing.T) {
	var postCount, patchCount int
	var gotPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/admin/services/svc-1/flags":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"key":"ui.ab_banner","is_enabled":true,"source":"service"}]`))
		case r.Method == http.MethodPatch:
			patchCount++
			gotPath = r.URL.Path
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost:
			postCount++
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, srv.Client())
	created, err := c.UpsertFlag(context.Background(), "svc-1", "ui.ab_banner", false)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 1, patchCount)
	assert.Equal(t, 0, postCount, "must not POST/overwrite existing service flag metadata")
	assert.Equal(t, "/v1/admin/services/svc-1/flags/ui.ab_banner/toggle", gotPath)
}

func TestUpsertFlag_ExistingServiceFlag_SameState_IsNoOp(t *testing.T) {
	var postCount, patchCount int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"key":"ui.ab_banner","is_enabled":true,"source":"service"}]`))
		case http.MethodPatch:
			patchCount++
			w.WriteHeader(http.StatusOK)
		case http.MethodPost:
			postCount++
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, srv.Client())
	created, err := c.UpsertFlag(context.Background(), "svc-1", "ui.ab_banner", true)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, 0, patchCount)
	assert.Equal(t, 0, postCount)
}

func TestUpsertFlag_UmbrellaInheritedFlag_CreatesServiceOverrideViaPost(t *testing.T) {
	var postCount, patchCount int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"key":"cross.maint","is_enabled":false,"source":"umbrella:Cross Umbrella"}]`))
		case http.MethodPatch:
			patchCount++
			w.WriteHeader(http.StatusOK)
		case http.MethodPost:
			postCount++
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, srv.Client())
	created, err := c.UpsertFlag(context.Background(), "svc-1", "cross.maint", true)
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, 0, patchCount)
	assert.Equal(t, 1, postCount)
}
