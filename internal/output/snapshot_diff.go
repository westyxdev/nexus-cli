package output

import (
	"strconv"

	"github.com/westyxdev/nexus-cli/internal/api"
)

// SnapshotDiffRow is one line of a flattened snapshot diff: either a single
// changed key (Kind = "secret"/"config"/"flag") or, for a service whose
// Status is not "exists", a summary row (Kind/Key/Current = "-", Snapshot =
// the status).
type SnapshotDiffRow struct {
	Service  string `json:"service"`
	Kind     string `json:"kind"`
	Key      string `json:"key"`
	Snapshot string `json:"snapshot"`
	Current  string `json:"current"`
}

func (r SnapshotDiffRow) RowID() string { return r.Service + "/" + r.Kind + "/" + r.Key }
func (r SnapshotDiffRow) Plain() string {
	return r.Service + " " + r.Kind + " " + r.Key + ": " + r.Snapshot + " -> " + r.Current
}
func (r SnapshotDiffRow) Cells(_ bool) []string {
	return []string{r.Service, r.Kind, r.Key, r.Snapshot, r.Current}
}

// BuildSnapshotDiffRows flattens a diff into displayable rows. Secrets carry
// their full key set from the server (Changed may be false) so unchanged
// ones are dropped here; configs and flags already arrive pre-filtered to
// changed/added keys only. A service whose Status isn't "exists" (deleted or
// added since the snapshot) gets one summary row instead of per-key rows,
// since there is nothing meaningful to diff key-by-key.
func BuildSnapshotDiffRows(d api.SnapshotDiff) []SnapshotDiffRow {
	var rows []SnapshotDiffRow
	for _, svc := range d.Services {
		if svc.Status != "exists" {
			rows = append(rows, SnapshotDiffRow{
				Service: svc.ServiceName, Kind: "-", Key: "-", Snapshot: svc.Status, Current: "-",
			})
			continue
		}
		for _, s := range svc.Changes.Secrets {
			if !s.Changed {
				continue
			}
			rows = append(rows, SnapshotDiffRow{
				Service: svc.ServiceName, Kind: "secret", Key: s.Key, Snapshot: "changed", Current: "-",
			})
		}
		for _, c := range svc.Changes.Configs {
			rows = append(rows, SnapshotDiffRow{
				Service: svc.ServiceName, Kind: "config", Key: c.Key,
				Snapshot: c.SnapshotValue, Current: c.CurrentValue,
			})
		}
		for _, f := range svc.Changes.Flags {
			rows = append(rows, SnapshotDiffRow{
				Service: svc.ServiceName, Kind: "flag", Key: f.Key,
				Snapshot: strconv.FormatBool(f.SnapshotEnabled), Current: strconv.FormatBool(f.CurrentEnabled),
			})
		}
	}
	return rows
}
