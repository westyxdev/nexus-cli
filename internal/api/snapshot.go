package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Snapshot is a point-in-time capture of all services in a project environment.
type Snapshot struct {
	ID           string     `json:"id"`
	ProjectID    string     `json:"project_id"`
	Env          string     `json:"env"`
	Name         string     `json:"name,omitempty"`
	CreatedBy    string     `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	AutoDeleteAt *time.Time `json:"auto_delete_at,omitempty"`
	ServiceCount int        `json:"service_count"`
}

// SnapshotDiff is the response from GET .../snapshots/:id/diff.
type SnapshotDiff struct {
	SnapshotID        string            `json:"snapshot_id"`
	SnapshotEnv       string            `json:"snapshot_env"`
	SnapshotCreatedAt time.Time         `json:"snapshot_created_at"`
	Services          []SnapshotSvcDiff `json:"services"`
}

// SnapshotSvcDiff describes the changes for one service within a snapshot diff.
// Status is "exists" | "deleted_since" | "added_since".
type SnapshotSvcDiff struct {
	ServiceID   string          `json:"service_id"`
	ServiceName string          `json:"service_name"`
	Status      string          `json:"status"`
	Changes     SnapshotChanges `json:"changes"`
}

// SnapshotChanges holds the per-type change lists for one service.
type SnapshotChanges struct {
	Secrets []SnapshotSecretDiff `json:"secrets"`
	Configs []SnapshotConfigDiff `json:"configs"`
	Flags   []SnapshotFlagDiff   `json:"flags"`
}

// SnapshotSecretDiff reports whether a secret changed - values are never shown.
type SnapshotSecretDiff struct {
	Key     string `json:"key"`
	Changed bool   `json:"changed"`
}

// SnapshotConfigDiff shows a config's snapshot and current values.
type SnapshotConfigDiff struct {
	Key           string `json:"key"`
	SnapshotValue string `json:"snapshot_value"`
	CurrentValue  string `json:"current_value"`
}

// SnapshotFlagDiff shows a flag's snapshot and current enabled state.
type SnapshotFlagDiff struct {
	Key             string `json:"key"`
	SnapshotEnabled bool   `json:"snapshot_enabled"`
	CurrentEnabled  bool   `json:"current_enabled"`
}

// CreateSnapshotRequest is the body for POST .../snapshots. AutoDeleteDays and
// Pin together select one of three wire states: neither set -> the
// auto_delete_days field is omitted (server default, 7 days); Pin -> the field
// is sent as JSON null (never auto-deleted); AutoDeleteDays set -> the field is
// sent as that number. Pin takes precedence if both are set.
type CreateSnapshotRequest struct {
	Env            string
	Name           string
	AutoDeleteDays *int
	Pin            bool
}

// MarshalJSON encodes the three auto_delete_days wire states described above.
func (r CreateSnapshotRequest) MarshalJSON() ([]byte, error) {
	type wire struct {
		Env            string          `json:"env"`
		Name           string          `json:"name,omitempty"`
		AutoDeleteDays json.RawMessage `json:"auto_delete_days,omitempty"`
	}
	w := wire{Env: r.Env, Name: r.Name}
	switch {
	case r.Pin:
		w.AutoDeleteDays = json.RawMessage("null")
	case r.AutoDeleteDays != nil:
		b, err := json.Marshal(*r.AutoDeleteDays)
		if err != nil {
			return nil, err
		}
		w.AutoDeleteDays = b
	}
	return json.Marshal(w)
}

// RestoreSnapshotRequest is the body for POST .../snapshots/:id/restore.
// ServiceIDs empty means "restore every service in the snapshot".
type RestoreSnapshotRequest struct {
	ServiceIDs        []string `json:"service_ids,omitempty"`
	SaveBeforeRestore bool     `json:"save_before_restore"`
}

// snapshotError reads a snapshot-domain error body and returns its message
// verbatim - the CLI never re-derives tier/cap/validation logic, the backend
// owns it (spec: "surfaces the error message from the API without
// duplicating tier-limit logic").
func snapshotError(resp *http.Response) error {
	body, _ := io.ReadAll(resp.Body)
	var er struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	json.Unmarshal(body, &er) //nolint:errcheck
	if er.Error == "snapshots_not_available" {
		if er.Message != "" {
			return errors.New(er.Message)
		}
		return errors.New("snapshots are not available on this tier - enable the Snapshots add-on (Small+) or upgrade to Large tier")
	}
	if er.Error != "" {
		return errors.New(er.Error)
	}
	return fmt.Errorf("%s %s: server returned %d: %s",
		resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, string(body))
}

// ListSnapshots returns all snapshots for a project.
func (c *Client) ListSnapshots(ctx context.Context, projectID string) ([]Snapshot, error) {
	url := fmt.Sprintf("%s/v1/admin/projects/%s/snapshots", c.base, projectID)
	return doJSONList[Snapshot](c, ctx, url)
}

// CreateSnapshot creates a snapshot of a project environment's current state.
// It is synchronous - the backend completes the capture before responding.
func (c *Client) CreateSnapshot(ctx context.Context, projectID string, req CreateSnapshotRequest) (Snapshot, error) {
	url := fmt.Sprintf("%s/v1/admin/projects/%s/snapshots", c.base, projectID)
	resp, err := c.send(ctx, http.MethodPost, url, req)
	if err != nil {
		return Snapshot{}, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusCreated {
		return Snapshot{}, snapshotError(resp)
	}
	var snap Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return Snapshot{}, fmt.Errorf("decode %s: %w", resp.Request.URL.Path, err)
	}
	return snap, nil
}

// DeleteSnapshot deletes a snapshot.
func (c *Client) DeleteSnapshot(ctx context.Context, projectID, snapshotID string) error {
	url := fmt.Sprintf("%s/v1/admin/projects/%s/snapshots/%s", c.base, projectID, snapshotID)
	resp, err := c.send(ctx, http.MethodDelete, url, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusNoContent {
		return snapshotError(resp)
	}
	return nil
}

// DiffSnapshot compares a snapshot against the current live state.
func (c *Client) DiffSnapshot(ctx context.Context, projectID, snapshotID string) (SnapshotDiff, error) {
	url := fmt.Sprintf("%s/v1/admin/projects/%s/snapshots/%s/diff", c.base, projectID, snapshotID)
	resp, err := c.send(ctx, http.MethodGet, url, nil)
	if err != nil {
		return SnapshotDiff{}, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return SnapshotDiff{}, snapshotError(resp)
	}
	var diff SnapshotDiff
	if err := json.NewDecoder(resp.Body).Decode(&diff); err != nil {
		return SnapshotDiff{}, fmt.Errorf("decode %s: %w", resp.Request.URL.Path, err)
	}
	return diff, nil
}

// RestoreSnapshot restores a snapshot's captured state to its project
// environment. The backend applies it atomically - all services or none.
func (c *Client) RestoreSnapshot(ctx context.Context, projectID, snapshotID string, req RestoreSnapshotRequest) error {
	url := fmt.Sprintf("%s/v1/admin/projects/%s/snapshots/%s/restore", c.base, projectID, snapshotID)
	resp, err := c.send(ctx, http.MethodPost, url, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusNoContent {
		return snapshotError(resp)
	}
	return nil
}
