package output_test

import (
	"strings"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/output"
)

func TestBuildSnapshotDiffRows_DropsUnchangedSecrets(t *testing.T) {
	d := api.SnapshotDiff{Services: []api.SnapshotSvcDiff{{
		ServiceID: "svc-1", ServiceName: "auth-service", Status: "exists",
		Changes: api.SnapshotChanges{
			Secrets: []api.SnapshotSecretDiff{
				{Key: "JWT_SECRET", Changed: true},
				{Key: "DB_PASSWORD", Changed: false},
			},
		},
	}}}
	rows := output.BuildSnapshotDiffRows(d)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1: %+v", len(rows), rows)
	}
	if rows[0].Key != "JWT_SECRET" || rows[0].Snapshot != "changed" || rows[0].Current != "-" {
		t.Errorf("row = %+v", rows[0])
	}
}

func TestBuildSnapshotDiffRows_ConfigsAndFlagsPassThrough(t *testing.T) {
	d := api.SnapshotDiff{Services: []api.SnapshotSvcDiff{{
		ServiceName: "auth-service", Status: "exists",
		Changes: api.SnapshotChanges{
			Configs: []api.SnapshotConfigDiff{{Key: "SESSION_TTL", SnapshotValue: "300", CurrentValue: "600"}},
			Flags:   []api.SnapshotFlagDiff{{Key: "new-checkout", SnapshotEnabled: false, CurrentEnabled: true}},
		},
	}}}
	rows := output.BuildSnapshotDiffRows(d)
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2: %+v", len(rows), rows)
	}
	if rows[0].Kind != "config" || rows[0].Snapshot != "300" || rows[0].Current != "600" {
		t.Errorf("config row = %+v", rows[0])
	}
	if rows[1].Kind != "flag" || rows[1].Snapshot != "false" || rows[1].Current != "true" {
		t.Errorf("flag row = %+v", rows[1])
	}
}

func TestBuildSnapshotDiffRows_NonExistingServiceIsOneSummaryRow(t *testing.T) {
	d := api.SnapshotDiff{Services: []api.SnapshotSvcDiff{
		{ServiceName: "old-worker", Status: "deleted_since"},
		{ServiceName: "new-cache", Status: "added_since"},
	}}
	rows := output.BuildSnapshotDiffRows(d)
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2: %+v", len(rows), rows)
	}
	if rows[0].Snapshot != "deleted_since" || rows[0].Kind != "-" {
		t.Errorf("row 0 = %+v", rows[0])
	}
	if rows[1].Snapshot != "added_since" {
		t.Errorf("row 1 = %+v", rows[1])
	}
}

func TestBuildSnapshotDiffRows_TableRendersHeaders(t *testing.T) {
	d := api.SnapshotDiff{Services: []api.SnapshotSvcDiff{{
		ServiceName: "auth-service", Status: "exists",
		Changes: api.SnapshotChanges{
			Secrets: []api.SnapshotSecretDiff{{Key: "JWT_SECRET", Changed: true}},
		},
	}}}
	var b strings.Builder
	if err := output.Print(&b, "SERVICE\tKIND\tKEY\tSNAPSHOT\tCURRENT", output.BuildSnapshotDiffRows(d), "table", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := b.String()
	for _, want := range []string{"SERVICE", "KIND", "KEY", "SNAPSHOT", "CURRENT", "auth-service", "JWT_SECRET", "changed"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\noutput:\n%s", want, out)
		}
	}
}
