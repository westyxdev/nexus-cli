package api

import (
	"context"
	"fmt"
	"net/http"
	neturl "net/url"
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
