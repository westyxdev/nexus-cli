package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/api"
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
			"max_environments": 25,
			"environments": []map[string]any{
				{
					"slug":         "qa-1",
					"display_name": "QA Cluster 1",
					"env_class":    "non_prod",
					"sensitivity":  "non_prod",
					"level":        4,
					"enabled":      true,
				},
				{
					"slug":         "prod-eu",
					"display_name": "Production EU",
					"env_class":    "prod_grade",
					"sensitivity":  "prod_grade",
					"level":        1,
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
	if envs.MaxEnvironments != 25 {
		t.Errorf("MaxEnvironments = %d, want 25", envs.MaxEnvironments)
	}
	if len(envs.Environments) != 2 {
		t.Fatalf("len(Environments) = %d, want 2", len(envs.Environments))
	}
	if envs.Environments[1].Slug != "prod-eu" || envs.Environments[1].DisplayName != "Production EU" ||
		envs.Environments[1].EnvClass != "prod_grade" || envs.Environments[1].Sensitivity != "prod_grade" ||
		envs.Environments[1].Level != 1 || !envs.Environments[1].Enabled {
		t.Errorf("Environments[1] = %+v", envs.Environments[1])
	}
}

func TestListEnvironments_DecodesUnlimitedQuota(t *testing.T) {
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"project_id":           "p1",
			"tier":                 "xl",
			"max_environments":     -1,
			"allowed_environments": []string{"prod"},
		})
	})

	envs, err := client.ListEnvironments(context.Background(), "p1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if envs.MaxEnvironments != -1 {
		t.Errorf("MaxEnvironments = %d, want -1", envs.MaxEnvironments)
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

func TestCreateEnvironment_PostsPayloadAndDecodes201(t *testing.T) {
	var gotBody api.CreateEnvironmentRequest
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/admin/projects/p1/environments" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(api.ProjectEnvironment{ //nolint:errcheck
			Slug:        gotBody.Slug,
			DisplayName: gotBody.DisplayName,
			EnvClass:    gotBody.EnvClass,
			Level:       gotBody.Level,
			Enabled:     true,
		})
	})

	created, err := client.CreateEnvironment(context.Background(), "p1", api.CreateEnvironmentRequest{
		Slug:        "staging-eu",
		DisplayName: "Staging EU",
		EnvClass:    "prod_grade",
		Level:       2,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotBody.Slug != "staging-eu" || gotBody.EnvClass != "prod_grade" || gotBody.Level != 2 {
		t.Errorf("sent body = %+v", gotBody)
	}
	if created.Slug != "staging-eu" || created.Level != 2 {
		t.Errorf("created = %+v", created)
	}
}

func TestUpdateEnvironment_PatchesPayloadAndDecodes200(t *testing.T) {
	var gotBody map[string]any
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/v1/admin/projects/p1/environments/qa-1" {
			http.NotFound(w, r)
			return
		}
		json.NewDecoder(r.Body).Decode(&gotBody) //nolint:errcheck
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(api.ProjectEnvironment{ //nolint:errcheck
			Slug:        "qa-1",
			DisplayName: "QA Primary",
			EnvClass:    "prod_grade",
			Level:       2,
			Enabled:     true,
		})
	})

	class := "prod_grade"
	level := 2
	updated, err := client.UpdateEnvironment(context.Background(), "p1", "qa-1", api.UpdateEnvironmentRequest{
		EnvClass: &class,
		Level:    &level,
		Confirm:  "qa-1",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotBody["env_class"] != "prod_grade" || gotBody["confirm"] != "qa-1" {
		t.Errorf("sent body = %+v", gotBody)
	}
	if updated.EnvClass != "prod_grade" || updated.Level != 2 {
		t.Errorf("updated = %+v", updated)
	}
}

func TestDeleteRestorePurgeEnvironment(t *testing.T) {
	var calls []string
	var deleteBody api.ConfirmEnvironmentRequest
	var purgeBody api.ConfirmEnvironmentRequest
	client := stubNexus(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/admin/projects/p1/environments/qa-1/delete":
			json.NewDecoder(r.Body).Decode(&deleteBody) //nolint:errcheck
			w.WriteHeader(http.StatusOK)
		case "POST /v1/admin/projects/p1/environments/qa-1/restore":
			w.WriteHeader(http.StatusOK)
		case "POST /v1/admin/projects/p1/environments/qa-1/purge":
			json.NewDecoder(r.Body).Decode(&purgeBody) //nolint:errcheck
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})

	if err := client.DeleteEnvironment(context.Background(), "p1", "qa-1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deleteBody.Confirm != "qa-1" {
		t.Errorf("delete confirm = %q, want qa-1", deleteBody.Confirm)
	}
	if err := client.RestoreEnvironment(context.Background(), "p1", "qa-1"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if err := client.PurgeEnvironment(context.Background(), "p1", "qa-1", "qa-1"); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if purgeBody.Confirm != "qa-1" {
		t.Errorf("purge confirm = %q, want qa-1", purgeBody.Confirm)
	}
	if len(calls) != 3 {
		t.Errorf("calls = %v, want 3", calls)
	}
}
