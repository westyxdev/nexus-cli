package api

import (
	"context"
	"fmt"
	"net/http"
)

// ProjectEnvironment describes one project-scoped shared environment returned
// by GET .../projects/:id/environments.
type ProjectEnvironment struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	EnvClass    string `json:"env_class"`
	Sensitivity string `json:"sensitivity"`
	Level       int    `json:"level"`
	Enabled     bool   `json:"enabled"`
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

// ListEnvironments returns the environments configured for a project.
func (c *Client) ListEnvironments(ctx context.Context, projectID string) (ProjectEnvironments, error) {
	url := fmt.Sprintf("%s/v1/admin/projects/%s/environments", c.base, projectID)
	return doJSON[ProjectEnvironments](c, ctx, http.MethodGet, url, nil, http.StatusOK)
}
