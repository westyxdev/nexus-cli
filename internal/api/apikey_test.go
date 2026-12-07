package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/api"
)

func TestListAPIKeys(t *testing.T) {
	t.Parallel()

	t.Run("decodes keys array and omits hashes", func(t *testing.T) {
		t.Parallel()
		client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/admin/projects/proj-1/keys" {
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"keys":[{"id":"k-1","name":"ci-read","key_prefix":"wxs_abc1","capability":"backend","scope":"service","key_scope":"read","service_id":"svc-1","created_at":"2026-12-01T10:00:00Z","expires_at":null}]}`))
		})

		keys, err := client.ListAPIKeys(context.Background(), "proj-1")
		if err != nil {
			t.Fatalf("ListAPIKeys failed: %v", err)
		}
		if len(keys) != 1 || keys[0].ID != "k-1" || keys[0].KeyScope != "read" || keys[0].KeyPrefix != "wxs_abc1" {
			t.Fatalf("unexpected keys: %+v", keys)
		}
	})

	t.Run("401 returns ErrAuth", func(t *testing.T) {
		t.Parallel()
		client := stubNexus(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
		_, err := client.ListAPIKeys(context.Background(), "proj-1")
		assertErrAuth(t, err)
	})
}

func TestCreateAPIKey(t *testing.T) {
	t.Parallel()

	t.Run("sends request and decodes 201 raw_key", func(t *testing.T) {
		t.Parallel()
		client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/v1/admin/projects/proj-1/keys" {
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			}
			var got api.CreateAPIKeyRequest
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if got.Scope != "service" || got.Capability != "backend" || got.KeyScope != "write" || got.ServiceID != "svc-1" || got.Name != "deploy" {
				t.Fatalf("unexpected request body: %+v", got)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"raw_key":"wxs_secret_plaintext","id":"k-2","capability":"backend","scope":"service","key_scope":"write","name":"deploy","key_prefix":"wxs_secr","created_at":"2026-12-07T10:00:00Z","expires_at":null}`))
		})

		created, err := client.CreateAPIKey(context.Background(), "proj-1", api.CreateAPIKeyRequest{
			Scope:      "service",
			Capability: "backend",
			KeyScope:   "write",
			ServiceID:  "svc-1",
			Name:       "deploy",
		})
		if err != nil {
			t.Fatalf("CreateAPIKey failed: %v", err)
		}
		if created.RawKey != "wxs_secret_plaintext" || created.ID != "k-2" || created.KeyScope != "write" {
			t.Fatalf("unexpected created response: %+v", created)
		}
	})

	t.Run("409 duplicate name surfaces server error", func(t *testing.T) {
		t.Parallel()
		client := stubNexus(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"key_name_taken"}`))
		})
		_, err := client.CreateAPIKey(context.Background(), "proj-1", api.CreateAPIKeyRequest{Scope: "project", Name: "dup"})
		if err == nil || !strings.Contains(err.Error(), "key_name_taken") {
			t.Fatalf("expected key_name_taken error, got %v", err)
		}
	})

	t.Run("403 returns ErrAuth", func(t *testing.T) {
		t.Parallel()
		client := stubNexus(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"insufficient_role_for_scope"}`))
		})
		_, err := client.CreateAPIKey(context.Background(), "proj-1", api.CreateAPIKeyRequest{Scope: "project"})
		assertErrAuth(t, err)
	})
}

func TestRevokeAPIKey(t *testing.T) {
	t.Parallel()

	t.Run("200 OK succeeds", func(t *testing.T) {
		t.Parallel()
		client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodDelete || r.URL.Path != "/v1/admin/projects/proj-1/keys/k-1" {
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"revoked"}`))
		})
		if err := client.RevokeAPIKey(context.Background(), "proj-1", "k-1"); err != nil {
			t.Fatalf("RevokeAPIKey failed: %v", err)
		}
	})

	t.Run("404 returns ErrNotFound", func(t *testing.T) {
		t.Parallel()
		client := stubNexus(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"key_not_found"}`))
		})
		err := client.RevokeAPIKey(context.Background(), "proj-1", "k-missing")
		var nf *api.ErrNotFound
		if !errors.As(err, &nf) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})
}
