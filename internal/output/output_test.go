package output_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/output"
)

// helpers

func tenants() []api.Tenant {
	return []api.Tenant{
		{ID: "id-1", Name: "Acme Digital", Role: "owner"},
		{ID: "id-2", Name: "Startup Inc", Role: "member"},
	}
}

func projects() []api.Project {
	return []api.Project{
		{ID: "pid-1", Name: "backend-api", Tier: "s"},
		{ID: "pid-2", Name: "data-pipeline", Tier: "xs"},
	}
}

// --- Tenants ---

func TestTenants_TableActiveMarkerOnMatchingRow(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tROLE\tACTIVE", output.WrapTenants(tenants()), "table", "id-1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	// lines[0] is header, lines[1] is id-1 (active), lines[2] is id-2
	if !strings.Contains(lines[1], "*") {
		t.Errorf("expected active marker on row 1, got: %q", lines[1])
	}
	if strings.Contains(lines[2], "*") {
		t.Errorf("expected no active marker on row 2, got: %q", lines[2])
	}
}

func TestTenants_TableNoActiveMarkerWhenNoMatch(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tROLE\tACTIVE", output.WrapTenants(tenants()), "table", "no-such-id"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(b.String(), "*") {
		t.Errorf("expected no active marker, got:\n%s", b.String())
	}
}

func TestTenants_JSONRoundTrips(t *testing.T) {
	want := tenants()
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tROLE\tACTIVE", output.WrapTenants(want), "json", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []api.Tenant
	if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, b.String())
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("item %d: got %+v, want %+v", i, got[i], w)
		}
	}
}

func TestTenants_PlainOneNamePerLine(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tROLE\tACTIVE", output.WrapTenants(tenants()), "plain", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	want := []string{"Acme Digital", "Startup Inc"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d\noutput: %q", len(lines), len(want), b.String())
	}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d: got %q, want %q", i, lines[i], w)
		}
	}
}

func TestTenants_UnknownFormatReturnsErrUsage(t *testing.T) {
	var b strings.Builder
	err := output.Print(&b, "ID\tNAME\tROLE\tACTIVE", output.WrapTenants(tenants()), "xml", "")
	if err == nil {
		t.Fatal("expected error for unknown format, got nil")
	}
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) {
		t.Fatalf("expected *CLIError, got %T: %v", err, err)
	}
	if cliErr.Code != 2 {
		t.Errorf("code = %d, want 2", cliErr.Code)
	}
}

// --- Projects ---

func TestProjects_TableHasTierNotRole(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tTIER\tACTIVE", output.WrapProjects(projects()), "table", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := b.String()
	for _, header := range []string{"ID", "NAME", "TIER", "ACTIVE"} {
		if !strings.Contains(out, header) {
			t.Errorf("table missing header %q\noutput:\n%s", header, out)
		}
	}
	if strings.Contains(out, "ROLE") {
		t.Errorf("projects table should not contain ROLE column\noutput:\n%s", out)
	}
}

func TestProjects_PlainOneNamePerLine(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tTIER\tACTIVE", output.WrapProjects(projects()), "plain", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	want := []string{"backend-api", "data-pipeline"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d\noutput: %q", len(lines), len(want), b.String())
	}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d: got %q, want %q", i, lines[i], w)
		}
	}
}

func TestTenants_TableHasCorrectHeaders(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tROLE\tACTIVE", output.WrapTenants(tenants()), "table", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := b.String()
	for _, header := range []string{"ID", "NAME", "ROLE", "ACTIVE"} {
		if !strings.Contains(out, header) {
			t.Errorf("table missing header %q\noutput:\n%s", header, out)
		}
	}
}

func TestPrintValue_UnknownFormatErrUsage(t *testing.T) {
	var b strings.Builder
	err := output.PrintValue(&b, "yaml", api.Resource{Key: "k", Value: "v"}, false)
	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) || cliErr.Code != 2 {
		t.Fatalf("expected usage error (exit 2), got %v", err)
	}
}

// --- Snapshots ---

func TestAutoDeleteLabel_NilIsKeep(t *testing.T) {
	if got := output.AutoDeleteLabel(nil); got != "keep" {
		t.Errorf("got %q, want %q", got, "keep")
	}
}

func TestAutoDeleteLabel_PastDeadlineIsDue(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	if got := output.AutoDeleteLabel(&past); got != "due" {
		t.Errorf("got %q, want %q", got, "due")
	}
}

func TestAutoDeleteLabel_RoundsToNearestDay(t *testing.T) {
	in6days := time.Now().Add(6*24*time.Hour + 2*time.Hour) // rounds down to 6
	if got := output.AutoDeleteLabel(&in6days); got != "in 6 days" {
		t.Errorf("got %q, want %q", got, "in 6 days")
	}
}

func TestAutoDeleteLabel_SubDayFloorsAtOne(t *testing.T) {
	in3hours := time.Now().Add(3 * time.Hour)
	if got := output.AutoDeleteLabel(&in3hours); got != "in 1 days" {
		t.Errorf("got %q, want %q", got, "in 1 days")
	}
}

func snapshots() []api.Snapshot {
	created := time.Date(2026, 6, 5, 14, 23, 0, 0, time.UTC)
	autoDelete := created.Add(7 * 24 * time.Hour)
	return []api.Snapshot{
		{ID: "snap_01jx", Name: "before-deploy", Env: "prod", CreatedAt: created, AutoDeleteAt: &autoDelete, ServiceCount: 3},
		{ID: "snap_01jw", Env: "staging", CreatedAt: created, ServiceCount: 5},
	}
}

func TestSnapshots_TableUnnamedShowsDash(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tENV\tCREATED\tAUTO-DELETE\tSERVICES", output.WrapSnapshots(snapshots()), "table", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if !strings.Contains(lines[2], "-") {
		t.Errorf("expected unnamed snapshot to show '-' for name, got: %q", lines[2])
	}
	if !strings.Contains(lines[2], "keep") {
		t.Errorf("expected pinned snapshot to show 'keep', got: %q", lines[2])
	}
}

func TestSnapshots_JSONRoundTrips(t *testing.T) {
	want := snapshots()
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tENV\tCREATED\tAUTO-DELETE\tSERVICES", output.WrapSnapshots(want), "json", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []api.Snapshot
	if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, b.String())
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	if got[0].ID != want[0].ID || got[0].ServiceCount != want[0].ServiceCount {
		t.Errorf("item 0: got %+v, want %+v", got[0], want[0])
	}
}

// --- Services ---

func services() []api.Service {
	return []api.Service{
		{ID: "svc-1", Name: "payments", Kind: "backend", Env: "prod", Endpoint: "https://payments.westyx.dev"},
		{ID: "svc-2", Name: "acme-umbrella", Kind: "backend", Env: "prod", IsUmbrella: true},
	}
}

func TestServices_TableShowsEndpointAndUmbrellaMarker(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tKIND\tENV\tENDPOINT\tUMBRELLA", output.WrapServices(services()), "table", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if !strings.Contains(lines[1], "https://payments.westyx.dev") {
		t.Errorf("expected endpoint in row 1, got: %q", lines[1])
	}
	if !strings.Contains(lines[2], "✓") {
		t.Errorf("expected umbrella marker in row 2, got: %q", lines[2])
	}
	row2Cells := strings.Fields(lines[2])
	if row2Cells[len(row2Cells)-2] != "-" {
		t.Errorf("expected '-' for acme-umbrella's empty endpoint, got cells: %v", row2Cells)
	}
}

func TestServices_JSONRoundTrips(t *testing.T) {
	want := services()
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tKIND\tENV\tENDPOINT\tUMBRELLA", output.WrapServices(want), "json", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []api.Service
	if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, b.String())
	}
	if len(got) != len(want) || got[1].IsUmbrella != true {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestServices_PlainOneNamePerLine(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tKIND\tENV\tENDPOINT\tUMBRELLA", output.WrapServices(services()), "plain", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	want := []string{"payments", "acme-umbrella"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d\noutput: %q", len(lines), len(want), b.String())
	}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d: got %q, want %q", i, lines[i], w)
		}
	}
}

func TestServices_GetReusesListRowType_SingleRow(t *testing.T) {
	svc := services()[0]
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tKIND\tENV\tENDPOINT\tUMBRELLA", output.WrapServices([]api.Service{svc}), "table", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 2 { // header + 1 row
		t.Fatalf("got %d lines, want 2 (header + 1 row): %q", len(lines), b.String())
	}
}

// --- Environments ---

func TestEnvironments_TableActiveMarkerOnMatchingRow(t *testing.T) {
	var b strings.Builder
	names := []string{"develop", "test", "staging", "prod"}
	if err := output.Print(&b, "NAME\tACTIVE", output.WrapEnvironments("m", names), "table", "prod"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if strings.Contains(lines[1], "*") {
		t.Errorf("expected no marker on develop, got: %q", lines[1])
	}
	if !strings.Contains(lines[4], "*") {
		t.Errorf("expected active marker on prod, got: %q", lines[4])
	}
}

func TestEnvironments_NoActiveMarkerWhenUnset(t *testing.T) {
	var b strings.Builder
	names := []string{"develop", "prod"}
	if err := output.Print(&b, "NAME\tACTIVE", output.WrapEnvironments("m", names), "table", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(b.String(), "*") {
		t.Errorf("expected no active marker, got:\n%s", b.String())
	}
}

func TestEnvironments_JSONIncludesTier(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "NAME\tACTIVE", output.WrapEnvironments("m", []string{"develop", "prod"}), "json", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []output.EnvironmentRow
	if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, b.String())
	}
	if len(got) != 2 || got[0].Tier != "m" || got[1].Tier != "m" {
		t.Errorf("got %+v, want tier %q on every row", got, "m")
	}
}

func TestEnvironments_PlainOneNamePerLine(t *testing.T) {
	var b strings.Builder
	names := []string{"develop", "prod"}
	if err := output.Print(&b, "NAME\tACTIVE", output.WrapEnvironments("m", names), "plain", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	want := []string{"develop", "prod"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d\noutput: %q", len(lines), len(want), b.String())
	}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d: got %q, want %q", i, lines[i], w)
		}
	}
}

func projectEnvironments() []api.ProjectEnvironment {
	return []api.ProjectEnvironment{
		{Slug: "qa-1", DisplayName: "QA Cluster 1", EnvClass: "non_prod", Sensitivity: "non_prod", Level: 4, Enabled: true},
		{Slug: "prod-eu", DisplayName: "", EnvClass: "prod_grade", Sensitivity: "prod_grade", Level: 1, Enabled: true},
	}
}

func TestProjectEnvironments_TableShowsSlugNameLevelClassActive(t *testing.T) {
	var b strings.Builder
	rows := output.WrapProjectEnvironments("m", projectEnvironments(), []string{"qa-1", "prod-eu"})
	if err := output.Print(&b, "SLUG\tNAME\tLEVEL\tCLASS\tACTIVE", rows, "table", "prod-eu"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3:\n%s", len(lines), b.String())
	}
	for _, col := range []string{"SLUG", "NAME", "LEVEL", "CLASS", "ACTIVE"} {
		if !strings.Contains(lines[0], col) {
			t.Errorf("header missing %q: %q", col, lines[0])
		}
	}
	if !strings.Contains(lines[1], "qa-1") || !strings.Contains(lines[1], "QA Cluster 1") || !strings.Contains(lines[1], "non_prod") || strings.Contains(lines[1], "*") {
		t.Errorf("unexpected row 1: %q", lines[1])
	}
	if !strings.Contains(lines[2], "prod-eu") || !strings.Contains(lines[2], "-") || !strings.Contains(lines[2], "prod_grade") || !strings.Contains(lines[2], "*") {
		t.Errorf("unexpected row 2: %q", lines[2])
	}
}

func TestProjectEnvironments_JSONPreservesNameTierAndMetadata(t *testing.T) {
	var b strings.Builder
	rows := output.WrapProjectEnvironments("xl", projectEnvironments(), []string{"qa-1", "prod-eu"})
	if err := output.Print(&b, "SLUG\tNAME\tLEVEL\tCLASS\tACTIVE", rows, "json", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []output.ProjectEnvironmentRow
	if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, b.String())
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].Name != "qa-1" || got[0].Slug != "qa-1" || got[0].Tier != "xl" || got[0].Level != 4 || got[0].EnvClass != "non_prod" {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[1].Name != "prod-eu" || got[1].Sensitivity != "prod_grade" || !got[1].Enabled {
		t.Errorf("got[1] = %+v", got[1])
	}
}

func TestProjectEnvironments_PlainOneSlugPerLine(t *testing.T) {
	var b strings.Builder
	rows := output.WrapProjectEnvironments("m", projectEnvironments(), []string{"qa-1", "prod-eu"})
	if err := output.Print(&b, "SLUG\tNAME\tLEVEL\tCLASS\tACTIVE", rows, "plain", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	want := []string{"qa-1", "prod-eu"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d\noutput: %q", len(lines), len(want), b.String())
	}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d: got %q, want %q", i, lines[i], w)
		}
	}
}

func TestProjectEnvironments_FiltersDisabledAndAppendsPersonal(t *testing.T) {
	envs := []api.ProjectEnvironment{
		{Slug: "qa-1", DisplayName: "QA\t1\nInjected\x1b[31m", EnvClass: "non_prod", Sensitivity: "non_prod", Level: 4, Enabled: true},
		{Slug: "staging", DisplayName: "Staging", EnvClass: "prod_grade", Sensitivity: "prod_grade", Level: 2, Enabled: false},
	}
	rows := output.WrapProjectEnvironments("m", envs, []string{"qa-1", "dev-alice"})
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2: %+v", len(rows), rows)
	}
	var b strings.Builder
	if err := output.Print(&b, "SLUG\tNAME\tLEVEL\tCLASS\tACTIVE", rows, "table", "dev-alice"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := b.String()
	if strings.Contains(out, "staging") {
		t.Errorf("disabled environment should not appear:\n%s", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("escape sequence should be sanitized in table:\n%q", out)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("newline in display name must not forge rows, got %d lines:\n%s", len(lines), out)
	}
	if !strings.Contains(lines[2], "dev-alice") || !strings.Contains(lines[2], "*") {
		t.Errorf("expected personal environment dev-alice active on row 2: %q", lines[2])
	}
}

func TestSnapshots_PlainOneIDPerLine(t *testing.T) {
	var b strings.Builder
	if err := output.Print(&b, "ID\tNAME\tENV\tCREATED\tAUTO-DELETE\tSERVICES", output.WrapSnapshots(snapshots()), "plain", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	want := []string{"snap_01jx", "snap_01jw"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d\noutput: %q", len(lines), len(want), b.String())
	}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d: got %q, want %q", i, lines[i], w)
		}
	}
}
