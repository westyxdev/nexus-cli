package wxfile_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

const validWx = `workspace {
  tenant  = "tenant-uuid"
  project = "project-uuid"
}

defaults {
  on_conflict = "keep"
}

service "shared" {
  id   = ""
  type = "umbrella"
}

config "db_host" {
  service = "shared"
  value   = "db.example.com"
}

service "payments" {
  id   = "pay-uuid"
  type = "backend"
}

secret "stripe_key" {
  service     = "payments"
  value       = "sk_live_abc"
  on_conflict = "overwrite"
}

flag "new_checkout" {
  service = "payments"
  value   = true
}
`

// --- Parse ---

func TestParse_ValidFile(t *testing.T) {
	f, err := wxfile.Parse(strings.NewReader(validWx))
	require.NoError(t, err)

	assert.Equal(t, "tenant-uuid", f.Workspace.Tenant)
	assert.Equal(t, "project-uuid", f.Workspace.Project)
	assert.Equal(t, "keep", f.Defaults.OnConflict)

	require.Len(t, f.Services, 2)
	assert.Equal(t, "shared", f.Services[0].Name)
	assert.Equal(t, "", f.Services[0].ID)
	assert.Equal(t, "umbrella", f.Services[0].Type)
	assert.Equal(t, "payments", f.Services[1].Name)
	assert.Equal(t, "pay-uuid", f.Services[1].ID)

	require.Len(t, f.Resources, 3)
	assert.Equal(t, wxfile.Config, f.Resources[0].Kind)
	assert.Equal(t, "db_host", f.Resources[0].Key)
	assert.Equal(t, "db.example.com", f.Resources[0].Value)

	assert.Equal(t, wxfile.Secret, f.Resources[1].Kind)
	assert.Equal(t, "stripe_key", f.Resources[1].Key)
	assert.Equal(t, "sk_live_abc", f.Resources[1].Value)
	assert.Equal(t, "overwrite", f.Resources[1].OnConflict)

	assert.Equal(t, wxfile.Flag, f.Resources[2].Kind)
	assert.Equal(t, "new_checkout", f.Resources[2].Key)
	assert.Equal(t, "true", f.Resources[2].Value)
}

func TestParse_UnknownBlockType(t *testing.T) {
	input := `run {
  command = "go run main.go"
}
`
	_, err := wxfile.Parse(strings.NewReader(input))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown block")
}

func TestParse_UnquotedStringValue(t *testing.T) {
	input := `service "svc" {
  id   = ""
  type = backend
}
`
	_, err := wxfile.Parse(strings.NewReader(input))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unquoted")
}

func TestParse_DuplicateWorkspaceBlock(t *testing.T) {
	input := `workspace {
  tenant = "a"
}

workspace {
  tenant = "b"
}
`
	_, err := wxfile.Parse(strings.NewReader(input))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate workspace")
}

func TestParse_MissingClosingBrace(t *testing.T) {
	input := `workspace {
  tenant = "a"
`
	_, err := wxfile.Parse(strings.NewReader(input))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing closing brace")
}

func TestParse_UnknownOnConflictInDefaults(t *testing.T) {
	input := `defaults {
  on_conflict = "skipp"
}
`
	_, err := wxfile.Parse(strings.NewReader(input))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "on_conflict")
	assert.Contains(t, err.Error(), "skipp")
}

func TestParse_UnknownOnConflictInResource(t *testing.T) {
	input := `config "key" {
  service     = "svc"
  value       = "v"
  on_conflict = "overwrte"
}
`
	_, err := wxfile.Parse(strings.NewReader(input))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "on_conflict")
	assert.Contains(t, err.Error(), "overwrte")
}

// --- Write ---

func TestWrite_RoundTrip(t *testing.T) {
	f, err := wxfile.Parse(strings.NewReader(validWx))
	require.NoError(t, err)

	var buf1 strings.Builder
	require.NoError(t, wxfile.Write(&buf1, f))
	out1 := buf1.String()

	f2, err := wxfile.Parse(strings.NewReader(out1))
	require.NoError(t, err)

	var buf2 strings.Builder
	require.NoError(t, wxfile.Write(&buf2, f2))
	out2 := buf2.String()

	assert.Equal(t, out1, out2, "Write output must be stable across two passes")
}

func TestWrite_CanonicalBlockOrder(t *testing.T) {
	// Service with resources should appear in order: workspace, defaults, service+resources
	f := wxfile.File{
		Workspace: wxfile.Workspace{Tenant: "t", Project: "p"},
		Defaults:  wxfile.Defaults{OnConflict: "keep"},
		Services: []wxfile.Service{
			{Name: "svc", ID: "uuid", Type: "backend"},
		},
		Resources: []wxfile.Resource{
			{Kind: wxfile.Secret, Key: "pw", Service: "svc", Value: "s3cret"},
		},
	}
	var buf strings.Builder
	require.NoError(t, wxfile.Write(&buf, f))
	out := buf.String()

	wsIdx := strings.Index(out, "workspace {")
	defIdx := strings.Index(out, "defaults {")
	svcIdx := strings.Index(out, `service "svc"`)
	resIdx := strings.Index(out, `secret "pw"`)

	assert.Less(t, wsIdx, defIdx, "workspace before defaults")
	assert.Less(t, defIdx, svcIdx, "defaults before service")
	assert.Less(t, svcIdx, resIdx, "service before its resource")
}

// --- Merge ---

func TestMerge_ReplacesTargetService(t *testing.T) {
	ws := wxfile.Workspace{Tenant: "t-1", Project: "p-1"}
	existing := wxfile.File{
		Workspace: ws,
		Defaults:  wxfile.Defaults{OnConflict: "keep"},
		Services: []wxfile.Service{
			{Name: "payments", ID: "svc-old", Type: "backend"},
			{Name: "auth", ID: "svc-auth", Type: "backend"},
		},
		Resources: []wxfile.Resource{
			{Kind: wxfile.Secret, Key: "old_key", Service: "payments", Value: "old"},
			{Kind: wxfile.Config, Key: "jwt_secret", Service: "auth", Value: "abc"},
		},
	}
	newSvc := wxfile.Service{Name: "payments", ID: "svc-new", Type: "backend"}
	newRes := []wxfile.Resource{
		{Kind: wxfile.Config, Key: "new_key", Service: "payments", Value: "new"},
	}

	merged, err := wxfile.Merge(existing, ws, newSvc, newRes)
	require.NoError(t, err)

	// payments is replaced
	require.Len(t, merged.Services, 2)
	var payments, auth wxfile.Service
	for _, s := range merged.Services {
		if s.Name == "payments" {
			payments = s
		} else {
			auth = s
		}
	}
	assert.Equal(t, "svc-new", payments.ID)
	assert.Equal(t, "svc-auth", auth.ID)

	// old payments resource gone, new one present, auth resource preserved
	var keys []string
	for _, r := range merged.Resources {
		keys = append(keys, r.Key)
	}
	assert.Contains(t, keys, "new_key")
	assert.Contains(t, keys, "jwt_secret")
	assert.NotContains(t, keys, "old_key")
}

func TestMerge_WorkspaceMismatch_ReturnsError(t *testing.T) {
	existing := wxfile.File{
		Workspace: wxfile.Workspace{Tenant: "other-tenant", Project: "other-project"},
	}
	newSvc := wxfile.Service{Name: "api", ID: "s-1", Type: "backend"}
	wantedWS := wxfile.Workspace{Tenant: "t-1", Project: "p-1"}
	_, err := wxfile.Merge(existing, wantedWS, newSvc, nil)
	require.Error(t, err)
	var mm *wxfile.ErrWorkspaceMismatch
	require.ErrorAs(t, err, &mm)
}

func TestMerge_NewServiceNotInFile_Appends(t *testing.T) {
	ws := wxfile.Workspace{Tenant: "t-1", Project: "p-1"}
	existing := wxfile.File{
		Workspace: ws,
		Services:  []wxfile.Service{{Name: "auth", ID: "s-a", Type: "backend"}},
		Resources: []wxfile.Resource{{Kind: wxfile.Config, Key: "ck", Service: "auth", Value: "v"}},
	}
	newSvc := wxfile.Service{Name: "payments", ID: "s-p", Type: "backend"}
	newRes := []wxfile.Resource{{Kind: wxfile.Secret, Key: "stripe", Service: "payments", Value: "sk"}}

	merged, err := wxfile.Merge(existing, ws, newSvc, newRes)
	require.NoError(t, err)
	assert.Len(t, merged.Services, 2)
	assert.Len(t, merged.Resources, 2)
}

func TestMerge_PreservesOtherOnConflict(t *testing.T) {
	ws := wxfile.Workspace{Tenant: "t-1", Project: "p-1"}
	existing := wxfile.File{
		Workspace: ws,
		Services:  []wxfile.Service{{Name: "auth", ID: "s-a", Type: "backend"}},
		Resources: []wxfile.Resource{
			{Kind: wxfile.Config, Key: "ck", Service: "auth", Value: "v", OnConflict: "overwrite"},
		},
	}
	newSvc := wxfile.Service{Name: "payments", ID: "s-p", Type: "backend"}

	merged, err := wxfile.Merge(existing, ws, newSvc, nil)
	require.NoError(t, err)

	for _, r := range merged.Resources {
		if r.Key == "ck" {
			assert.Equal(t, "overwrite", r.OnConflict)
		}
	}
}

// Merge sets workspace to (existing) and requires caller to provide matching context.
// We pass a dedicated workspace to Merge via the Workspace field in the existing File.

func TestWrite_FlagValueBareToken(t *testing.T) {
	f := wxfile.File{
		Services: []wxfile.Service{{Name: "svc", ID: "", Type: "backend"}},
		Resources: []wxfile.Resource{
			{Kind: wxfile.Flag, Key: "feat", Service: "svc", Value: "true"},
		},
	}
	var buf strings.Builder
	require.NoError(t, wxfile.Write(&buf, f))
	out := buf.String()
	assert.Contains(t, out, "value   = true", "flag value must be bare token, not quoted")
}
