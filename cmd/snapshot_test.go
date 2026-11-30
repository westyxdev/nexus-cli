package cmd

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
)

type fakeSnapshotAPI struct {
	snapshots  []api.Snapshot
	created    api.Snapshot
	createErr  error
	deleteErr  error
	diff       api.SnapshotDiff
	diffErr    error
	restoreErr error

	// call recorders for assertions.
	createCalls  []api.CreateSnapshotRequest
	deleteCalls  []string
	diffCalls    []string
	restoreCalls []api.RestoreSnapshotRequest
}

func (f *fakeSnapshotAPI) ListSnapshots(_ context.Context, _ string) ([]api.Snapshot, error) {
	return f.snapshots, nil
}

func (f *fakeSnapshotAPI) CreateSnapshot(_ context.Context, _ string, req api.CreateSnapshotRequest) (api.Snapshot, error) {
	f.createCalls = append(f.createCalls, req)
	if f.createErr != nil {
		return api.Snapshot{}, f.createErr
	}
	return f.created, nil
}

func (f *fakeSnapshotAPI) DeleteSnapshot(_ context.Context, _, id string) error {
	f.deleteCalls = append(f.deleteCalls, id)
	return f.deleteErr
}

func (f *fakeSnapshotAPI) DiffSnapshot(_ context.Context, _, id string) (api.SnapshotDiff, error) {
	f.diffCalls = append(f.diffCalls, id)
	if f.diffErr != nil {
		return api.SnapshotDiff{}, f.diffErr
	}
	return f.diff, nil
}

func (f *fakeSnapshotAPI) RestoreSnapshot(_ context.Context, _, _ string, req api.RestoreSnapshotRequest) error {
	f.restoreCalls = append(f.restoreCalls, req)
	return f.restoreErr
}

// --- RunSnapshotList ---

func TestRunSnapshotList_NoProjectExits2(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""

	err := RunSnapshotList(context.Background(), env, f, "")
	assertExit(t, err, 2)
}

func TestRunSnapshotList_PlainListsIDs(t *testing.T) {
	f := &fakeSnapshotAPI{snapshots: []api.Snapshot{
		{ID: "snap-1", Env: "prod"},
		{ID: "snap-2", Env: "staging"},
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	require.NoError(t, RunSnapshotList(context.Background(), env, f, ""))
	assert.Contains(t, out.String(), "snap-1")
	assert.Contains(t, out.String(), "snap-2")
}

func TestRunSnapshotList_FiltersByEnv(t *testing.T) {
	f := &fakeSnapshotAPI{snapshots: []api.Snapshot{
		{ID: "snap-1", Env: "prod"},
		{ID: "snap-2", Env: "staging"},
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	require.NoError(t, RunSnapshotList(context.Background(), env, f, "staging"))
	assert.NotContains(t, out.String(), "snap-1")
	assert.Contains(t, out.String(), "snap-2")
}

func TestRunSnapshotList_TableShowsHeaders(t *testing.T) {
	f := &fakeSnapshotAPI{snapshots: []api.Snapshot{{ID: "snap-1", Env: "prod", ServiceCount: 3}}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"

	require.NoError(t, RunSnapshotList(context.Background(), env, f, ""))
	s := out.String()
	for _, want := range []string{"ID", "NAME", "ENV", "CREATED", "AUTO-DELETE", "SERVICES", "keep"} {
		assert.Contains(t, s, want)
	}
}

// --- RunSnapshotCreate ---

func TestRunSnapshotCreate_EmptyEnvExits2(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunSnapshotCreate(context.Background(), env, f, "", "", "")
	assertExit(t, err, 2)
	assert.Empty(t, f.createCalls)
}

func TestRunSnapshotCreate_NoProjectExits2(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""

	err := RunSnapshotCreate(context.Background(), env, f, "prod", "", "")
	assertExit(t, err, 2)
}

func TestRunSnapshotCreate_OmittedAutoDeleteDays_SendsNoDaysNoPin(t *testing.T) {
	f := &fakeSnapshotAPI{created: api.Snapshot{ID: "snap-1", Env: "prod"}}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotCreate(context.Background(), env, f, "prod", "before-deploy", ""))
	require.Len(t, f.createCalls, 1)
	assert.False(t, f.createCalls[0].Pin)
	assert.Nil(t, f.createCalls[0].AutoDeleteDays)
	assert.Equal(t, "before-deploy", f.createCalls[0].Name)
}

func TestRunSnapshotCreate_Never_SetsPin(t *testing.T) {
	f := &fakeSnapshotAPI{created: api.Snapshot{ID: "snap-1", Env: "prod"}}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotCreate(context.Background(), env, f, "prod", "", "never"))
	require.Len(t, f.createCalls, 1)
	assert.True(t, f.createCalls[0].Pin)
	assert.Nil(t, f.createCalls[0].AutoDeleteDays)
}

func TestRunSnapshotCreate_NeverCaseInsensitive(t *testing.T) {
	f := &fakeSnapshotAPI{created: api.Snapshot{ID: "snap-1", Env: "prod"}}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotCreate(context.Background(), env, f, "prod", "", "NEVER"))
	require.Len(t, f.createCalls, 1)
	assert.True(t, f.createCalls[0].Pin)
}

func TestRunSnapshotCreate_NumericDays(t *testing.T) {
	f := &fakeSnapshotAPI{created: api.Snapshot{ID: "snap-1", Env: "prod"}}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotCreate(context.Background(), env, f, "prod", "", "14"))
	require.Len(t, f.createCalls, 1)
	require.NotNil(t, f.createCalls[0].AutoDeleteDays)
	assert.Equal(t, 14, *f.createCalls[0].AutoDeleteDays)
	assert.False(t, f.createCalls[0].Pin)
}

func TestRunSnapshotCreate_InvalidDaysExits2(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunSnapshotCreate(context.Background(), env, f, "prod", "", "not-a-number")
	assertExit(t, err, 2)
	assert.Empty(t, f.createCalls)
}

func TestRunSnapshotCreate_ZeroOrNegativeDaysExits2(t *testing.T) {
	for _, v := range []string{"0", "-5"} {
		f := &fakeSnapshotAPI{}
		var out bytes.Buffer
		env := testEnv(&out)
		err := RunSnapshotCreate(context.Background(), env, f, "prod", "", v)
		assertExit(t, err, 2)
	}
}

func TestRunSnapshotCreate_PrintsSuccessSummary(t *testing.T) {
	autoDelete := time.Now().Add(7 * 24 * time.Hour)
	f := &fakeSnapshotAPI{created: api.Snapshot{
		ID: "snap-1", Name: "before-deploy", Env: "prod", ServiceCount: 3, AutoDeleteAt: &autoDelete,
	}}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotCreate(context.Background(), env, f, "prod", "before-deploy", ""))
	s := out.String()
	assert.Contains(t, s, "✓ Snapshot created: snap-1")
	assert.Contains(t, s, `"before-deploy"`)
	assert.Contains(t, s, "Environment:  prod")
	assert.Contains(t, s, "Services:     3")
	assert.Contains(t, s, "Auto-delete:  in 7 days")
}

func TestRunSnapshotCreate_QuietSuppressesSummary(t *testing.T) {
	f := &fakeSnapshotAPI{created: api.Snapshot{ID: "snap-1", Env: "prod"}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Quiet = true

	require.NoError(t, RunSnapshotCreate(context.Background(), env, f, "prod", "", ""))
	assert.Empty(t, out.String())
}

func TestRunSnapshotCreate_CapExceeded_SurfacesServerMessageWithMarker(t *testing.T) {
	f := &fakeSnapshotAPI{createErr: errors.New("snapshot_cap_exceeded: 5/5 snapshots used")}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunSnapshotCreate(context.Background(), env, f, "prod", "", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "✗")
	assert.Contains(t, err.Error(), "snapshot_cap_exceeded: 5/5 snapshots used")
}

// --- RunSnapshotDelete ---

func TestRunSnapshotDelete_NoProjectExits2(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""

	err := RunSnapshotDelete(context.Background(), env, f, "snap-1", false)
	assertExit(t, err, 2)
	assert.Empty(t, f.deleteCalls)
}

func TestRunSnapshotDelete_YesSkipsPromptAndDeletes(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotDelete(context.Background(), env, f, "snap-1", true))
	require.Len(t, f.deleteCalls, 1)
	assert.Equal(t, "snap-1", f.deleteCalls[0])
	assert.Contains(t, out.String(), "✓")
	assert.Contains(t, out.String(), "snap-1")
}

func TestRunSnapshotDelete_NoTTYWithoutYesExits2(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil // non-interactive

	err := RunSnapshotDelete(context.Background(), env, f, "snap-1", false)
	assertExit(t, err, 2)
	assert.Empty(t, f.deleteCalls)
}

func TestRunSnapshotDelete_DeclinedPromptDoesNotDelete(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("n\n")

	require.NoError(t, RunSnapshotDelete(context.Background(), env, f, "snap-1", false))
	assert.Empty(t, f.deleteCalls)
	assert.Contains(t, out.String(), "cancelled")
}

func TestRunSnapshotDelete_ConfirmedPromptDeletes(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("y\n")

	require.NoError(t, RunSnapshotDelete(context.Background(), env, f, "snap-1", false))
	require.Len(t, f.deleteCalls, 1)
}

func TestRunSnapshotDelete_ErrorSurfacesWithMarker(t *testing.T) {
	f := &fakeSnapshotAPI{deleteErr: errors.New("snapshot_not_found")}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunSnapshotDelete(context.Background(), env, f, "snap-1", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "✗")
	assert.Contains(t, err.Error(), "snapshot_not_found")
}

func TestRunSnapshotDelete_QuietSuppressesSuccessLine(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Quiet = true

	require.NoError(t, RunSnapshotDelete(context.Background(), env, f, "snap-1", true))
	assert.Empty(t, out.String())
}

// --- RunSnapshotDiff ---

func TestRunSnapshotDiff_NoProjectExits2(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""

	err := RunSnapshotDiff(context.Background(), env, f, "snap-1")
	assertExit(t, err, 2)
}

func TestRunSnapshotDiff_TableRendersChanges(t *testing.T) {
	f := &fakeSnapshotAPI{diff: api.SnapshotDiff{
		SnapshotID: "snap-1",
		Services: []api.SnapshotSvcDiff{{
			ServiceID: "svc-1", ServiceName: "auth-service", Status: "exists",
			Changes: api.SnapshotChanges{
				Secrets: []api.SnapshotSecretDiff{{Key: "JWT_SECRET", Changed: true}},
				Configs: []api.SnapshotConfigDiff{{Key: "SESSION_TTL", SnapshotValue: "300", CurrentValue: "600"}},
			},
		}},
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"

	require.NoError(t, RunSnapshotDiff(context.Background(), env, f, "snap-1"))
	s := out.String()
	for _, want := range []string{"SERVICE", "KIND", "KEY", "SNAPSHOT", "CURRENT", "auth-service", "JWT_SECRET", "changed", "SESSION_TTL", "300", "600"} {
		assert.Contains(t, s, want)
	}
	require.Len(t, f.diffCalls, 1)
	assert.Equal(t, "snap-1", f.diffCalls[0])
}

func TestRunSnapshotDiff_ErrorSurfacesWithMarker(t *testing.T) {
	f := &fakeSnapshotAPI{diffErr: errors.New("snapshot_not_found")}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunSnapshotDiff(context.Background(), env, f, "snap-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "✗")
	assert.Contains(t, err.Error(), "snapshot_not_found")
}

// --- RunSnapshotRestore ---

func threeServiceDiff() api.SnapshotDiff {
	return api.SnapshotDiff{
		SnapshotID: "snap-1", SnapshotEnv: "prod",
		Services: []api.SnapshotSvcDiff{
			{ServiceID: "svc-1", ServiceName: "auth-service", Status: "exists"},
			{ServiceID: "svc-2", ServiceName: "payments", Status: "exists"},
			{ServiceID: "svc-3", ServiceName: "notifications", Status: "exists"},
			{ServiceID: "svc-4", ServiceName: "new-cache", Status: "added_since"},
		},
	}
}

func TestRunSnapshotRestore_NoProjectExits2(t *testing.T) {
	f := &fakeSnapshotAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""

	err := RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, false)
	assertExit(t, err, 2)
}

func TestRunSnapshotRestore_YesRestoresAllServicesNoSummary(t *testing.T) {
	f := &fakeSnapshotAPI{diff: threeServiceDiff()}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, true))
	require.Len(t, f.restoreCalls, 1)
	assert.Empty(t, f.restoreCalls[0].ServiceIDs)            // nil = restore everything
	assert.NotContains(t, out.String(), "SNAPSHOT\tCURRENT") // no diff summary with --yes
	s := out.String()
	assert.Contains(t, s, "Restoring snapshot snap-1")
	assert.Contains(t, s, "auth-service, payments, notifications (3 of 3)")
	assert.Contains(t, s, "✓ Restored successfully.")
	assert.NotContains(t, s, "new-cache") // added_since excluded
}

func TestRunSnapshotRestore_ServiceIDsRestrictsTargets(t *testing.T) {
	f := &fakeSnapshotAPI{diff: threeServiceDiff()}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotRestore(context.Background(), env, f, "snap-1", "svc-1, svc-3", false, true))
	require.Len(t, f.restoreCalls, 1)
	assert.Equal(t, []string{"svc-1", "svc-3"}, f.restoreCalls[0].ServiceIDs)
	s := out.String()
	assert.Contains(t, s, "auth-service, notifications (2 of 3)")
	assert.NotContains(t, s, "payments")
}

func TestRunSnapshotRestore_SaveBeforePassedThrough(t *testing.T) {
	f := &fakeSnapshotAPI{diff: threeServiceDiff()}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotRestore(context.Background(), env, f, "snap-1", "", true, true))
	require.Len(t, f.restoreCalls, 1)
	assert.True(t, f.restoreCalls[0].SaveBeforeRestore)
}

func TestRunSnapshotRestore_NoTTYWithoutYesExits2(t *testing.T) {
	f := &fakeSnapshotAPI{diff: threeServiceDiff()}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil

	err := RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, false)
	assertExit(t, err, 2)
	assert.Empty(t, f.restoreCalls)
}

func TestRunSnapshotRestore_PrintsDiffSummaryBeforePrompt(t *testing.T) {
	f := &fakeSnapshotAPI{diff: api.SnapshotDiff{
		SnapshotEnv: "prod",
		Services: []api.SnapshotSvcDiff{{
			ServiceID: "svc-1", ServiceName: "auth-service", Status: "exists",
			Changes: api.SnapshotChanges{Secrets: []api.SnapshotSecretDiff{{Key: "JWT_SECRET", Changed: true}}},
		}},
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("n\n")

	require.NoError(t, RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, false))
	s := out.String()
	assert.Contains(t, s, "SERVICE")
	assert.Contains(t, s, "JWT_SECRET")
	assert.Contains(t, s, "changed")
	assert.Contains(t, s, "cancelled")
	assert.Empty(t, f.restoreCalls)
}

func TestRunSnapshotRestore_DeclinedPromptDoesNotRestore(t *testing.T) {
	f := &fakeSnapshotAPI{diff: threeServiceDiff()}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("n\n")

	require.NoError(t, RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, false))
	assert.Empty(t, f.restoreCalls)
}

func TestRunSnapshotRestore_ConfirmedPromptRestores(t *testing.T) {
	f := &fakeSnapshotAPI{diff: threeServiceDiff()}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("y\n")

	require.NoError(t, RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, false))
	require.Len(t, f.restoreCalls, 1)
}

func TestRunSnapshotRestore_ErrorNoPartialState(t *testing.T) {
	f := &fakeSnapshotAPI{diff: threeServiceDiff(), restoreErr: errors.New("503 Service Unavailable")}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "✗ Restore failed")
	assert.Contains(t, err.Error(), "503 Service Unavailable")
	assert.Contains(t, err.Error(), "no changes were applied")
}

func TestRunSnapshotRestore_DiffErrorSurfacesWithMarker(t *testing.T) {
	f := &fakeSnapshotAPI{diffErr: errors.New("snapshot_not_found")}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "✗")
	assert.Empty(t, f.restoreCalls)
}

func TestRunSnapshotRestore_QuietSuppressesNarrative(t *testing.T) {
	f := &fakeSnapshotAPI{diff: threeServiceDiff()}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Quiet = true

	require.NoError(t, RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, true))
	assert.Empty(t, out.String())
	require.Len(t, f.restoreCalls, 1) // write still happened
}

func TestRunSnapshotRestore_HeaderIncludesNameWhenFound(t *testing.T) {
	f := &fakeSnapshotAPI{
		diff:      threeServiceDiff(),
		snapshots: []api.Snapshot{{ID: "snap-1", Name: "before-deploy"}},
	}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, true))
	assert.Contains(t, out.String(), `snap-1 (before-deploy) to prod`)
}

func TestRunSnapshotRestore_HeaderOmitsNameWhenUnnamed(t *testing.T) {
	f := &fakeSnapshotAPI{diff: threeServiceDiff()}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunSnapshotRestore(context.Background(), env, f, "snap-1", "", false, true))
	assert.Contains(t, out.String(), "snap-1 to prod")
	assert.NotContains(t, out.String(), "()")
}
