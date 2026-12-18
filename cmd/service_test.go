package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
)

type fakeServiceAPI struct {
	services []api.Service
	get      api.Service
	getErr   error
	listErr  error

	created   api.ServiceCreated
	createErr error
	deleteErr error

	// call recorders for assertions.
	listEnvCalls []string
	getCalls     []struct{ idOrName, env string }
	createReqs   []api.NewServiceRequest
	deletedIDs   []string
}

// ListServices mirrors the real server's env filtering (server-side, not
// client-side - service list has no local filterSnapshotsByEnv equivalent).
func (f *fakeServiceAPI) ListServices(_ context.Context, _, environment string) ([]api.Service, error) {
	f.listEnvCalls = append(f.listEnvCalls, environment)
	if f.listErr != nil {
		return nil, f.listErr
	}
	if environment == "" {
		return f.services, nil
	}
	var out []api.Service
	for _, s := range f.services {
		if s.Env == environment {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeServiceAPI) GetService(_ context.Context, idOrName, _, environment string) (api.Service, error) {
	f.getCalls = append(f.getCalls, struct{ idOrName, env string }{idOrName, environment})
	if f.getErr != nil {
		return api.Service{}, f.getErr
	}
	return f.get, nil
}

func (f *fakeServiceAPI) CreateService(_ context.Context, req api.NewServiceRequest) (api.ServiceCreated, error) {
	f.createReqs = append(f.createReqs, req)
	if f.createErr != nil {
		return api.ServiceCreated{}, f.createErr
	}
	return f.created, nil
}

func (f *fakeServiceAPI) DeleteService(_ context.Context, serviceID string) error {
	f.deletedIDs = append(f.deletedIDs, serviceID)
	return f.deleteErr
}

// --- RunServiceList ---

func TestRunServiceList_NoProjectExits2(t *testing.T) {
	f := &fakeServiceAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""

	err := RunServiceList(context.Background(), env, f, "")
	assertExit(t, err, 2)
}

func TestRunServiceList_PlainListsNames(t *testing.T) {
	f := &fakeServiceAPI{services: []api.Service{
		{ID: "svc-1", Name: "payments", Env: "prod"},
		{ID: "svc-2", Name: "public-site", Env: "prod"},
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	require.NoError(t, RunServiceList(context.Background(), env, f, ""))
	assert.Contains(t, out.String(), "payments")
	assert.Contains(t, out.String(), "public-site")
}

func TestRunServiceList_PassesEnvFilterToAPI(t *testing.T) {
	f := &fakeServiceAPI{services: []api.Service{
		{ID: "svc-1", Name: "payments", Env: "prod"},
		{ID: "svc-2", Name: "payments", Env: "staging"},
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "plain"

	require.NoError(t, RunServiceList(context.Background(), env, f, "staging"))
	require.Len(t, f.listEnvCalls, 1)
	assert.Equal(t, "staging", f.listEnvCalls[0])
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	assert.Len(t, lines, 1)
}

func TestRunServiceList_TableShowsHeaders(t *testing.T) {
	f := &fakeServiceAPI{services: []api.Service{{ID: "svc-1", Name: "payments", Kind: "backend", Env: "prod"}}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"

	require.NoError(t, RunServiceList(context.Background(), env, f, ""))
	s := out.String()
	for _, want := range []string{"ID", "NAME", "KIND", "ENV", "ENDPOINT", "UMBRELLA", "payments"} {
		assert.Contains(t, s, want)
	}
}

func TestRunServiceList_ErrorPassesThrough(t *testing.T) {
	f := &fakeServiceAPI{listErr: errors.New("server unavailable")}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunServiceList(context.Background(), env, f, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "server unavailable")
}

// --- RunServiceGet ---

func TestRunServiceGet_NoProjectExits2(t *testing.T) {
	f := &fakeServiceAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""

	err := RunServiceGet(context.Background(), env, f, "payments", "")
	assertExit(t, err, 2)
}

func TestRunServiceGet_PrintsSingleRow(t *testing.T) {
	f := &fakeServiceAPI{get: api.Service{
		ID: "svc-1", Name: "payments", Kind: "backend", Env: "prod", Endpoint: "https://payments.westyx.dev",
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"

	require.NoError(t, RunServiceGet(context.Background(), env, f, "payments", ""))
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 2) // header + 1 row
	assert.Contains(t, lines[1], "payments")
	assert.Contains(t, lines[1], "https://payments.westyx.dev")
}

func TestRunServiceGet_PassesIDAndEnvThrough(t *testing.T) {
	f := &fakeServiceAPI{get: api.Service{ID: "svc-1", Name: "payments"}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "table"

	require.NoError(t, RunServiceGet(context.Background(), env, f, "payments", "staging"))
	require.Len(t, f.getCalls, 1)
	assert.Equal(t, "payments", f.getCalls[0].idOrName)
	assert.Equal(t, "staging", f.getCalls[0].env)
}

func TestRunServiceGet_ErrorPassesThrough(t *testing.T) {
	f := &fakeServiceAPI{getErr: errors.New("service \"payments\" exists in multiple services")}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunServiceGet(context.Background(), env, f, "payments", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "multiple")
}

// --- RunServiceCreate ---

func newServiceCreateReq() api.NewServiceRequest {
	return api.NewServiceRequest{Name: "payments", Env: "prod"}
}

func TestRunServiceCreate_NoProjectExits2(t *testing.T) {
	f := &fakeServiceAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""

	assertExit(t, RunServiceCreate(context.Background(), env, f, newServiceCreateReq()), 2)
}

func TestRunServiceCreate_NoNameExits2(t *testing.T) {
	f := &fakeServiceAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	req := newServiceCreateReq()
	req.Name = ""
	assertExit(t, RunServiceCreate(context.Background(), env, f, req), 2)
	assert.Empty(t, f.createReqs, "no request is sent when --name is missing")
}

func TestRunServiceCreate_NoEnvExits2(t *testing.T) {
	f := &fakeServiceAPI{}
	var out bytes.Buffer
	env := testEnv(&out)

	req := newServiceCreateReq()
	req.Env = ""
	assertExit(t, RunServiceCreate(context.Background(), env, f, req), 2)
	assert.Empty(t, f.createReqs, "no request is sent when --env is unresolved")
}

func TestRunServiceCreate_SendsRequestAndPrintsSummary(t *testing.T) {
	f := &fakeServiceAPI{created: api.ServiceCreated{
		ID: "svc-1", Name: "payments", Kind: "backend", Env: "prod",
	}}
	var out bytes.Buffer
	env := testEnv(&out)

	req := newServiceCreateReq()
	req.Description = "billing API"
	req.AuthMode = "wif"
	require.NoError(t, RunServiceCreate(context.Background(), env, f, req))

	require.Len(t, f.createReqs, 1)
	sent := f.createReqs[0]
	assert.Equal(t, "project-1", sent.ProjectID, "the active project is filled in from the environment")
	assert.Equal(t, "payments", sent.Name)
	assert.Equal(t, "prod", sent.Env)
	assert.Equal(t, "billing API", sent.Description)
	assert.Equal(t, "wif", sent.AuthMode)

	printed := out.String()
	assert.Contains(t, printed, "✓ Service created: svc-1 \"payments\"")
	assert.Contains(t, printed, "Kind:      backend")
	assert.Contains(t, printed, "Env:       prod")
	assert.Contains(t, printed, "Umbrella:  no")
}

func TestRunServiceCreate_UmbrellaPrintsYes(t *testing.T) {
	f := &fakeServiceAPI{created: api.ServiceCreated{
		ID: "svc-2", Name: "shared", Kind: "backend", Env: "prod", IsUmbrella: true,
	}}
	var out bytes.Buffer
	env := testEnv(&out)

	req := newServiceCreateReq()
	req.IsUmbrella = true
	require.NoError(t, RunServiceCreate(context.Background(), env, f, req))
	assert.Contains(t, out.String(), "Umbrella:  yes")
}

func TestRunServiceCreate_QuietPrintsNothing(t *testing.T) {
	f := &fakeServiceAPI{created: api.ServiceCreated{ID: "svc-1", Name: "payments"}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Quiet = true

	require.NoError(t, RunServiceCreate(context.Background(), env, f, newServiceCreateReq()))
	assert.Empty(t, out.String())
}

// The server owns tier limits and WIF prerequisites; its message must reach
// the user unchanged rather than being re-derived client-side.
func TestRunServiceCreate_ServerErrorSurfacedVerbatim(t *testing.T) {
	f := &fakeServiceAPI{createErr: errors.New(
		`POST /v1/admin/services: server returned 412: {"error":"trust_policies_required"}`)}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunServiceCreate(context.Background(), env, f, newServiceCreateReq())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "trust_policies_required")
	assert.Contains(t, err.Error(), "412")
}

// --- RunServiceDelete ---

func TestRunServiceDelete_NoProjectExits2(t *testing.T) {
	f := &fakeServiceAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.ProjectID = ""

	assertExit(t, RunServiceDelete(context.Background(), env, f, "payments", "", true), 2)
}

func TestRunServiceDelete_ResolvesNameThenDeletesByID(t *testing.T) {
	f := &fakeServiceAPI{get: api.Service{ID: "svc-1", Name: "payments"}}
	var out bytes.Buffer
	env := testEnv(&out)

	require.NoError(t, RunServiceDelete(context.Background(), env, f, "payments", "prod", true))
	require.Len(t, f.getCalls, 1)
	assert.Equal(t, "payments", f.getCalls[0].idOrName)
	assert.Equal(t, "prod", f.getCalls[0].env)
	assert.Equal(t, []string{"svc-1"}, f.deletedIDs, "the resolved UUID is what gets deleted")
	assert.Contains(t, out.String(), "✓ Service payments deleted.")
}

func TestRunServiceDelete_ResolutionErrorStopsBeforeDeleting(t *testing.T) {
	f := &fakeServiceAPI{getErr: errors.New(`service "payments" exists in multiple environments`)}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunServiceDelete(context.Background(), env, f, "payments", "", true)
	require.Error(t, err)
	assert.Empty(t, f.deletedIDs)
}

// Without a TTY and without --yes the gate refuses rather than deleting.
func TestRunServiceDelete_NoTTYWithoutYesRefuses(t *testing.T) {
	f := &fakeServiceAPI{get: api.Service{ID: "svc-1", Name: "payments"}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil

	assertExit(t, RunServiceDelete(context.Background(), env, f, "payments", "", false), 2)
	assert.Empty(t, f.deletedIDs)
}

func TestRunServiceDelete_DeclinedAtPromptDeletesNothing(t *testing.T) {
	f := &fakeServiceAPI{get: api.Service{ID: "svc-1", Name: "payments"}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("n\n")

	require.NoError(t, RunServiceDelete(context.Background(), env, f, "payments", "", false))
	assert.Empty(t, f.deletedIDs)
	assert.Contains(t, out.String(), "cancelled")
}

func TestRunServiceDelete_ConfirmedAtPromptDeletes(t *testing.T) {
	f := &fakeServiceAPI{get: api.Service{ID: "svc-1", Name: "payments"}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("y\n")

	require.NoError(t, RunServiceDelete(context.Background(), env, f, "payments", "", false))
	assert.Equal(t, []string{"svc-1"}, f.deletedIDs)
}

// The umbrella-with-linked-services refusal is the server's; its message
// reaches the user unchanged.
func TestRunServiceDelete_ServerErrorSurfacedVerbatim(t *testing.T) {
	f := &fakeServiceAPI{
		get:       api.Service{ID: "umb-1", Name: "shared"},
		deleteErr: errors.New(`DELETE /v1/admin/services/umb-1: server returned 409: {"error":"umbrella service still has linked services: 2 service(s) still linked - unlink them first"}`),
	}
	var out bytes.Buffer
	env := testEnv(&out)

	err := RunServiceDelete(context.Background(), env, f, "shared", "", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "still linked")
	assert.Contains(t, err.Error(), "409")
}

func TestRunServiceDelete_QuietPrintsNothing(t *testing.T) {
	f := &fakeServiceAPI{get: api.Service{ID: "svc-1", Name: "payments"}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Quiet = true

	require.NoError(t, RunServiceDelete(context.Background(), env, f, "payments", "", true))
	assert.Empty(t, out.String())
}

func TestRunServiceGet_JSONReturnsSingleObject(t *testing.T) {
	f := &fakeServiceAPI{get: api.Service{
		ID: "svc-1", Name: "payments", Kind: "backend", Env: "prod", Slug: "swift-wave-123",
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "json"

	require.NoError(t, RunServiceGet(context.Background(), env, f, "svc-1", ""))
	var got api.Service
	require.NoError(t, json.Unmarshal(out.Bytes(), &got), "service get -f json must return a single JSON object")
	assert.Equal(t, "svc-1", got.ID)
	assert.Equal(t, "payments", got.Name)
}

func TestRunServiceCreate_JSONReturnsCreatedObject(t *testing.T) {
	f := &fakeServiceAPI{created: api.ServiceCreated{
		ID: "svc-2", Name: "cross", Kind: "shared", Env: "develop", IsUmbrella: true,
	}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "json"

	req := newServiceCreateReq()
	req.Name = "cross"
	req.Kind = "shared"
	req.IsUmbrella = true
	require.NoError(t, RunServiceCreate(context.Background(), env, f, req))

	var got api.ServiceCreated
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	assert.Equal(t, "svc-2", got.ID)
	assert.Equal(t, "shared", got.Kind)
	assert.True(t, got.IsUmbrella)
}

func TestRunServiceDelete_JSONReturnsDeletedObject(t *testing.T) {
	f := &fakeServiceAPI{get: api.Service{ID: "svc-1", Name: "payments", Env: "prod"}}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "json"

	require.NoError(t, RunServiceDelete(context.Background(), env, f, "payments", "prod", true))
	var got struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Env     string `json:"env"`
		Deleted bool   `json:"deleted"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	assert.Equal(t, "svc-1", got.ID)
	assert.Equal(t, "payments", got.Name)
	assert.Equal(t, "prod", got.Env)
	assert.True(t, got.Deleted)
}

func TestServiceCreateKindFlagHelpMentionsSharedAndMobile(t *testing.T) {
	flag := serviceCreateCmd.Flags().Lookup("kind")
	require.NotNil(t, flag)
	assert.Contains(t, flag.Usage, "shared")
	assert.Contains(t, flag.Usage, "mobile")
}

func TestRunServiceDelete_InteractiveJSONKeepsStdoutClean(t *testing.T) {
	f := &fakeServiceAPI{get: api.Service{ID: "svc-1", Name: "payments", Env: "prod"}}
	var out, errBuf bytes.Buffer
	env := testEnv(&out)
	env.Err = &errBuf
	env.Format = "json"
	env.In = strings.NewReader("y\n")

	require.NoError(t, RunServiceDelete(context.Background(), env, f, "payments", "prod", false))
	var got struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Deleted bool   `json:"deleted"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &got), "stdout must be valid JSON without prompt text")
	assert.Equal(t, "svc-1", got.ID)
	assert.True(t, got.Deleted)
	assert.Contains(t, errBuf.String(), "Delete service payments")
}

func TestRunServiceCreateAndDelete_UnknownFormatExits2BeforeAPI(t *testing.T) {
	f := &fakeServiceAPI{}
	var out bytes.Buffer
	env := testEnv(&out)
	env.Format = "yaml"

	assertExit(t, RunServiceCreate(context.Background(), env, f, newServiceCreateReq()), 2)
	assert.Empty(t, f.createReqs)

	assertExit(t, RunServiceDelete(context.Background(), env, f, "payments", "", true), 2)
	assert.Empty(t, f.getCalls)
	assert.Empty(t, f.deletedIDs)
}

func TestRunServiceCreate_Mobile(t *testing.T) {
	t.Run("table output", func(t *testing.T) {
		f := &fakeServiceAPI{created: api.ServiceCreated{
			ID: "svc-mob-1", Name: "ios-app", Kind: "mobile", Env: "prod",
		}}
		var out bytes.Buffer
		env := testEnv(&out)

		req := api.NewServiceRequest{Name: "ios-app", Env: "prod", Kind: "mobile"}
		require.NoError(t, RunServiceCreate(context.Background(), env, f, req))

		require.Len(t, f.createReqs, 1)
		assert.Equal(t, "mobile", f.createReqs[0].Kind)
		assert.Contains(t, out.String(), "Kind:      mobile")
	})

	t.Run("json output", func(t *testing.T) {
		f := &fakeServiceAPI{created: api.ServiceCreated{
			ID: "svc-mob-1", Name: "ios-app", Kind: "mobile", Env: "prod",
		}}
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"

		req := api.NewServiceRequest{Name: "ios-app", Env: "prod", Kind: "mobile"}
		require.NoError(t, RunServiceCreate(context.Background(), env, f, req))
		assert.Contains(t, out.String(), `"kind":"mobile"`)
	})
}

func TestRunServiceListAndGet_Mobile(t *testing.T) {
	svc := api.Service{
		ID: "svc-mob-1", Name: "ios-app", Kind: "mobile", Env: "prod", Endpoint: "https://ios.westyx.dev",
	}
	f := &fakeServiceAPI{
		services: []api.Service{svc},
		get:      svc,
	}

	t.Run("list table and json", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "table"
		require.NoError(t, RunServiceList(context.Background(), env, f, ""))
		assert.Contains(t, out.String(), "mobile")
		assert.Contains(t, out.String(), "ios-app")

		out.Reset()
		env.Format = "json"
		require.NoError(t, RunServiceList(context.Background(), env, f, ""))
		assert.Contains(t, out.String(), `"kind":"mobile"`)
	})

	t.Run("get table and json", func(t *testing.T) {
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "table"
		require.NoError(t, RunServiceGet(context.Background(), env, f, "ios-app", ""))
		assert.Contains(t, out.String(), "mobile")
		assert.Contains(t, out.String(), "ios-app")

		out.Reset()
		env.Format = "json"
		require.NoError(t, RunServiceGet(context.Background(), env, f, "ios-app", ""))
		assert.Contains(t, out.String(), `"kind":"mobile"`)
	})
}
