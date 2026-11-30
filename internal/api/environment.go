package api

import (
	"context"
	"fmt"
	"net/http"
)

// ProjectEnvironments is the response from GET .../projects/:id/environments:
// the project's tier and the environment names allowed on it.
type ProjectEnvironments struct {
	ProjectID           string   `json:"project_id"`
	Tier                string   `json:"tier"`
	AllowedEnvironments []string `json:"allowed_environments"`
}

// ListEnvironments returns the environments allowed for a project's tier.
func (c *Client) ListEnvironments(ctx context.Context, projectID string) (ProjectEnvironments, error) {
	url := fmt.Sprintf("%s/v1/admin/projects/%s/environments", c.base, projectID)
	return doJSON[ProjectEnvironments](c, ctx, http.MethodGet, url, nil, http.StatusOK)
}
