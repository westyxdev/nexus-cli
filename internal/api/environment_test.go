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

func TestListEnvironments_DecodesEnvironmentsAndQuota(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"project_id":       "p1",
			"tier":             "xl",
			"max_environments": -1,
			"environments": []map[string]any{
				{
					"slug":         "qa-1",
					"display_name": "QA Cluster 1",
					"env_class":    "qa",
					"sensitivity":  "non_prod",
					"level":        2,
					"enabled":      true,
				},
				{
					"slug":         "prod-eu",
					"display_name": "Production EU",
					"env_class":    "prod",
					"sensitivity":  "prod_grade",
					"level":        4,
					"enabled":      true,
				},
			},
			"allowed_environments": []string{"qa-1", "prod-eu"},
		})
	})

	envs, err := client.ListEnvironments(context.Background(), "p1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if envs.MaxEnvironments != -1 {
		t.Errorf("MaxEnvironments = %d, want -1", envs.MaxEnvironments)
	}
	if len(envs.Environments) != 2 {
		t.Fatalf("len(Environments) = %d, want 2", len(envs.Environments))
	}
	if envs.Environments[1].Slug != "prod-eu" || envs.Environments[1].DisplayName != "Production EU" ||
		envs.Environments[1].EnvClass != "prod" || envs.Environments[1].Sensitivity != "prod_grade" ||
		envs.Environments[1].Level != 4 || !envs.Environments[1].Enabled {
		t.Errorf("Environments[1] = %+v", envs.Environments[1])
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
