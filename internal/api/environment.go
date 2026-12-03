package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"

	"github.com/westyxdev/nexus-cli/internal/clierror"
)

// ProjectEnvironment describes one project-scoped shared environment returned
// by GET .../projects/:id/environments.
type ProjectEnvironment struct {
	ID             string `json:"id,omitempty"`
	ProjectID      string `json:"project_id,omitempty"`
	Slug           string `json:"slug"`
	DisplayName    string `json:"display_name"`
	EnvClass       string `json:"env_class"`
	Sensitivity    string `json:"sensitivity,omitempty"`
	Level          int    `json:"level"`
	IsImportSource bool   `json:"is_import_source"`
	Enabled        bool   `json:"enabled"`
}

// ProjectEnvironments is the response from GET .../projects/:id/environments:
// the project's tier, environment quota, shared environment metadata, and
// allowed environment slugs.
type ProjectEnvironments struct {
	ProjectID           string               `json:"project_id"`
	Tier                string               `json:"tier"`
	MaxEnvironments     int                  `json:"max_environments,omitempty"`
	Environments        []ProjectEnvironment `json:"environments,omitempty"`
	AllowedEnvironments []string             `json:"allowed_environments"`
}

// CreateEnvironmentRequest is the body for POST .../projects/:id/environments.
type CreateEnvironmentRequest struct {
	Slug           string `json:"slug"`
	DisplayName    string `json:"display_name"`
	EnvClass       string `json:"env_class"`
	Level          int    `json:"level"`
	IsImportSource bool   `json:"is_import_source,omitempty"`
}

// UpdateEnvironmentRequest is the body for PATCH .../projects/:id/environments/:env.
type UpdateEnvironmentRequest struct {
	DisplayName    *string `json:"display_name,omitempty"`
	EnvClass       *string `json:"env_class,omitempty"`
	Level          *int    `json:"level,omitempty"`
	IsImportSource *bool   `json:"is_import_source,omitempty"`
	Confirm        string  `json:"confirm,omitempty"`
}

// ConfirmEnvironmentRequest is the body for POST .../environments/:env/delete
// and POST .../environments/:env/purge.
type ConfirmEnvironmentRequest struct {
	Confirm string `json:"confirm"`
}

func projectEnvBaseURL(base, projectID string) string {
	return fmt.Sprintf("%s/v1/admin/projects/%s/environments", base, neturl.PathEscape(projectID))
}

func projectEnvItemURL(base, projectID, slug string) string {
	return fmt.Sprintf("%s/%s", projectEnvBaseURL(base, projectID), neturl.PathEscape(slug))
}

// ListEnvironments returns the environments configured for a project.
func (c *Client) ListEnvironments(ctx context.Context, projectID string) (ProjectEnvironments, error) {
	return doJSON[ProjectEnvironments](c, ctx, http.MethodGet, projectEnvBaseURL(c.base, projectID), nil, http.StatusOK)
}

// CreateEnvironment creates a new project-scoped environment.
func (c *Client) CreateEnvironment(ctx context.Context, projectID string, req CreateEnvironmentRequest) (ProjectEnvironment, error) {
	return doJSON[ProjectEnvironment](c, ctx, http.MethodPost, projectEnvBaseURL(c.base, projectID), req, http.StatusCreated)
}

// UpdateEnvironment updates an existing project-scoped environment.
func (c *Client) UpdateEnvironment(ctx context.Context, projectID, slug string, req UpdateEnvironmentRequest) (ProjectEnvironment, error) {
	return doJSON[ProjectEnvironment](c, ctx, http.MethodPatch, projectEnvItemURL(c.base, projectID, slug), req, http.StatusOK)
}

// DeleteEnvironment soft-deletes a project environment.
func (c *Client) DeleteEnvironment(ctx context.Context, projectID, slug string) error {
	return c.doNoBodyStatus(ctx, http.MethodPost, projectEnvItemURL(c.base, projectID, slug)+"/delete", ConfirmEnvironmentRequest{Confirm: slug})
}

// RestoreEnvironment restores a soft-deleted project environment.
func (c *Client) RestoreEnvironment(ctx context.Context, projectID, slug string) error {
	return c.doNoBodyStatus(ctx, http.MethodPost, projectEnvItemURL(c.base, projectID, slug)+"/restore", nil)
}

// PurgeEnvironment permanently deletes a soft-deleted project environment and its snapshots.
func (c *Client) PurgeEnvironment(ctx context.Context, projectID, slug, confirm string) error {
	return c.doNoBodyStatus(ctx, http.MethodPost, projectEnvItemURL(c.base, projectID, slug)+"/purge", ConfirmEnvironmentRequest{Confirm: confirm})
}

func (c *Client) doNoBodyStatus(ctx context.Context, method, url string, body any) error {
	resp, err := c.send(ctx, method, url, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return statusError(resp)
	}
	return nil
}

// PersonalEnv is the response from GET /v1/admin/projects/:id/personal-environments/me.
type PersonalEnv struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	EnvName   string `json:"env_name"`
}

// ErrNoPersonalEnv indicates the caller does not have a personal environment in the project.
var ErrNoPersonalEnv = errors.New("no personal environment")

// GetMyPersonalEnv returns the caller's personal environment for projectID, or ErrNoPersonalEnv on 403/404.
func (c *Client) GetMyPersonalEnv(ctx context.Context, projectID string) (PersonalEnv, error) {
	url := fmt.Sprintf("%s/v1/admin/projects/%s/personal-environments/me", c.base, neturl.PathEscape(projectID))
	resp, err := c.sendWith(ctx, c.raw, http.MethodGet, url, nil)
	if err != nil {
		return PersonalEnv{}, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode == http.StatusUnauthorized {
		return PersonalEnv{}, clierror.ErrAuth("unauthenticated - run 'westyx login' first")
	}
	if resp.StatusCode == http.StatusNotFound {
		return PersonalEnv{}, ErrNoPersonalEnv
	}
	if resp.StatusCode == http.StatusForbidden {
		body, _ := io.ReadAll(resp.Body)
		var er struct {
			Error string `json:"error"`
		}
		json.Unmarshal(body, &er) //nolint:errcheck
		if er.Error == "" || er.Error == "forbidden" || er.Error == "role_insufficient" {
			return PersonalEnv{}, ErrNoPersonalEnv
		}
		return PersonalEnv{}, clierror.ErrAuth(mapForbiddenReason(body))
	}
	if resp.StatusCode != http.StatusOK {
		return PersonalEnv{}, statusError(resp)
	}
	var out PersonalEnv
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return PersonalEnv{}, fmt.Errorf("decode %s: %w", resp.Request.URL.Path, err)
	}
	if out.EnvName == "" {
		return PersonalEnv{}, ErrNoPersonalEnv
	}
	return out, nil
}
