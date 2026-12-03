package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/api"
)

// --- CreateSnapshotRequest wire encoding ---

func TestCreateSnapshotRequest_OmitsAutoDeleteDaysWhenUnset(t *testing.T) {
	b, err := json.Marshal(api.CreateSnapshotRequest{Env: "prod"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := m["auto_delete_days"]; ok {
		t.Errorf("expected auto_delete_days to be omitted, got %s", b)
	}
}

func TestCreateSnapshotRequest_PinSendsExplicitNull(t *testing.T) {
	b, err := json.Marshal(api.CreateSnapshotRequest{Env: "prod", Pin: true})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	raw, ok := m["auto_delete_days"]
	if !ok || string(raw) != "null" {
		t.Errorf("expected auto_delete_days: null, got %s", b)
	}
}

func TestCreateSnapshotRequest_DaysSendsNumber(t *testing.T) {
	days := 14
	b, err := json.Marshal(api.CreateSnapshotRequest{Env: "prod", AutoDeleteDays: &days})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if string(m["auto_delete_days"]) != "14" {
		t.Errorf("expected auto_delete_days: 14, got %s", b)
	}
}

// --- ListSnapshots ---

func TestListSnapshots_ReturnsSliceOn200(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/admin/projects/p1/snapshots" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{ //nolint:errcheck
			{"id": "snap-1", "env": "prod", "service_count": 3},
		})
	})
	snaps, err := client.ListSnapshots(context.Background(), "p1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snaps) != 1 || snaps[0].ID != "snap-1" || snaps[0].ServiceCount != 3 {
		t.Errorf("snaps = %+v", snaps)
	}
}

func TestListSnapshots_ErrAuthOn401(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := client.ListSnapshots(context.Background(), "p1")
	assertErrAuth(t, err)
}

// --- CreateSnapshot ---

func TestCreateSnapshot_ReturnsSnapshotOn201(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/admin/projects/p1/snapshots" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"id": "snap-1", "env": "prod", "name": "before-deploy", "service_count": 3,
		})
	})
	snap, err := client.CreateSnapshot(context.Background(), "p1", api.CreateSnapshotRequest{Env: "prod", Name: "before-deploy"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if snap.ID != "snap-1" || snap.Name != "before-deploy" {
		t.Errorf("snap = %+v", snap)
	}
}

func TestCreateSnapshot_CapExceeded_SurfacesServerMessage(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]string{"error": "snapshot_cap_exceeded: 5/5 snapshots used"}) //nolint:errcheck
	})
	_, err := client.CreateSnapshot(context.Background(), "p1", api.CreateSnapshotRequest{Env: "prod"})
	if err == nil || err.Error() != "snapshot_cap_exceeded: 5/5 snapshots used" {
		t.Errorf("got err = %v, want the raw server message", err)
	}
}

func TestCreateSnapshot_ValidationError_SurfacesServerMessage(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{ //nolint:errcheck
			"error": `auto_delete_days_exceeds_tier_max: tier "xs" allows at most 14 days, got 20`,
		})
	})
	days := 20
	_, err := client.CreateSnapshot(context.Background(), "p1", api.CreateSnapshotRequest{Env: "prod", AutoDeleteDays: &days})
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != `auto_delete_days_exceeds_tier_max: tier "xs" allows at most 14 days, got 20` {
		t.Errorf("got err = %v", err)
	}
}

// --- DeleteSnapshot ---

func TestDeleteSnapshot_SuccessOn204(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/v1/admin/projects/p1/snapshots/snap-1" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := client.DeleteSnapshot(context.Background(), "p1", "snap-1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeleteSnapshot_NotFound_SurfacesServerMessage(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"error": "snapshot_not_found"}) //nolint:errcheck
	})
	err := client.DeleteSnapshot(context.Background(), "p1", "snap-1")
	if err == nil || err.Error() != "snapshot_not_found" {
		t.Errorf("got err = %v", err)
	}
}

// --- DiffSnapshot ---

func TestDiffSnapshot_ReturnsDiffOn200(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/admin/projects/p1/snapshots/snap-1/diff" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"snapshot_id":  "snap-1",
			"snapshot_env": "prod",
			"services": []map[string]any{
				{
					"service_id": "svc-1", "service_name": "auth-service", "status": "exists",
					"changes": map[string]any{
						"secrets": []map[string]any{{"key": "JWT_SECRET", "changed": true}},
						"configs": []map[string]any{{"key": "SESSION_TTL", "snapshot_value": "300", "current_value": "600"}},
						"flags":   []map[string]any{},
					},
				},
			},
		})
	})
	diff, err := client.DiffSnapshot(context.Background(), "p1", "snap-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(diff.Services) != 1 || diff.Services[0].Status != "exists" {
		t.Fatalf("diff = %+v", diff)
	}
	if len(diff.Services[0].Changes.Secrets) != 1 || !diff.Services[0].Changes.Secrets[0].Changed {
		t.Errorf("secrets = %+v", diff.Services[0].Changes.Secrets)
	}
	if len(diff.Services[0].Changes.Configs) != 1 || diff.Services[0].Changes.Configs[0].CurrentValue != "600" {
		t.Errorf("configs = %+v", diff.Services[0].Changes.Configs)
	}
}

// --- RestoreSnapshot ---

func TestRestoreSnapshot_SuccessOn204(t *testing.T) {
	var gotBody []byte
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/admin/projects/p1/snapshots/snap-1/restore" {
			http.NotFound(w, r)
			return
		}
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	})
	req := api.RestoreSnapshotRequest{ServiceIDs: []string{"svc-1"}, SaveBeforeRestore: true}
	if err := client.RestoreSnapshot(context.Background(), "p1", "snap-1", req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var decoded api.RestoreSnapshotRequest
	if err := json.Unmarshal(gotBody, &decoded); err != nil {
		t.Fatalf("decode sent body: %v", err)
	}
	if len(decoded.ServiceIDs) != 1 || decoded.ServiceIDs[0] != "svc-1" || !decoded.SaveBeforeRestore {
		t.Errorf("sent body = %+v", decoded)
	}
}

func TestRestoreSnapshot_Failure_SurfacesServerMessage_NoPartialState(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(map[string]string{"error": "restore failed: service unavailable"}) //nolint:errcheck
	})
	err := client.RestoreSnapshot(context.Background(), "p1", "snap-1", api.RestoreSnapshotRequest{})
	if err == nil || err.Error() != "restore failed: service unavailable" {
		t.Errorf("got err = %v", err)
	}
}

func TestRestoreSnapshot_OmitsServiceIDsWhenEmpty(t *testing.T) {
	var gotBody []byte
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	})
	if err := client.RestoreSnapshot(context.Background(), "p1", "snap-1", api.RestoreSnapshotRequest{}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(gotBody, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := m["service_ids"]; ok {
		t.Errorf("expected service_ids to be omitted, got %s", gotBody)
	}
}

func TestCreateSnapshot_NotAvailableFriendlyError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"error":"snapshots_not_available"}`)) //nolint:errcheck
	}))
	defer srv.Close()

	client := api.NewClient(srv.URL, srv.Client())
	_, err := client.CreateSnapshot(context.Background(), "proj-1", api.CreateSnapshotRequest{Env: "develop"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "Snapshots add-on (Small+) or upgrade to Large tier") {
		t.Errorf("expected friendly tier error, got: %v", err)
	}
}
