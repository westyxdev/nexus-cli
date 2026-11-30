package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestListEnvironments_ReturnsTierAndAllowedOn200(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/admin/projects/p1/environments" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"project_id":           "p1",
			"tier":                 "m",
			"allowed_environments": []string{"develop", "test", "staging", "prod"},
		})
	})

	envs, err := client.ListEnvironments(context.Background(), "p1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if envs.Tier != "m" || len(envs.AllowedEnvironments) != 4 {
		t.Errorf("envs = %+v", envs)
	}
	if envs.AllowedEnvironments[3] != "prod" {
		t.Errorf("last env = %q, want prod", envs.AllowedEnvironments[3])
	}
}

func TestListEnvironments_ErrAuthOn401(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := client.ListEnvironments(context.Background(), "p1")
	assertErrAuth(t, err)
}

func TestListEnvironments_NotFoundOn404(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"error": "project not found"}) //nolint:errcheck
	})
	_, err := client.ListEnvironments(context.Background(), "p1")
	if err == nil {
		t.Fatal("expected error")
	}
}
