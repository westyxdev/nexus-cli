package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

// fakeServicePullAPI adds GetService to the fakePullAPI for surgical merge tests.
type fakeServicePullAPI struct {
	fakePullAPI
	service api.Service
}

func (f *fakeServicePullAPI) GetService(_ context.Context, _, _, _ string) (api.Service, error) {
	return f.service, nil
}

func TestRunDevPull_ServiceFlag_WritesSingleServiceWxWhenFileAbsent(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")

	fakeAPI := &fakeServicePullAPI{
		service: api.Service{ID: "s-1", Name: "payments", Kind: "backend"},
		fakePullAPI: fakePullAPI{
			resources: map[string][]api.Resource{
				"s-1": {{Kind: "config", Key: "db_host", Value: "localhost", ServiceID: "s-1"}},
			},
		},
	}

	var out bytes.Buffer
	env := testEnv(&out)

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, false, "payments")
	require.NoError(t, err)

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), `service "payments"`)
	assert.Contains(t, string(data), `config "db_host"`)
}

func TestRunDevPull_ServiceFlag_MergesIntoExistingFile(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")

	// Write existing file with auth + payments.
	existing := wxfile.File{
		Workspace: wxfile.Workspace{Tenant: "tenant-1", Project: "project-1"},
		Defaults:  wxfile.Defaults{OnConflict: "keep"},
		Services: []wxfile.Service{
			{Name: "auth", ID: "s-auth", Type: "backend"},
			{Name: "payments", ID: "s-old-pay", Type: "backend"},
		},
		Resources: []wxfile.Resource{
			{Kind: wxfile.Config, Key: "jwt_issuer", Service: "auth", Value: "old"},
			{Kind: wxfile.Secret, Key: "old_secret", Service: "payments", Value: "old"},
		},
	}
	fh, _ := os.Create(outPath)
	wxfile.Write(fh, existing) //nolint:errcheck
	fh.Close()                 //nolint:errcheck

	fakeAPI := &fakeServicePullAPI{
		service: api.Service{ID: "s-new-pay", Name: "payments", Kind: "backend"},
		fakePullAPI: fakePullAPI{
			resources: map[string][]api.Resource{
				"s-new-pay": {{Kind: "config", Key: "new_key", Value: "new", ServiceID: "s-new-pay"}},
			},
		},
	}

	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("Y\n") // TTY user accepts

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, false, "payments")
	require.NoError(t, err)

	data, _ := os.ReadFile(outPath)
	content := string(data)

	// Auth service and its resource preserved.
	assert.Contains(t, content, `service "auth"`)
	assert.Contains(t, content, `config "jwt_issuer"`)

	// Payments replaced.
	assert.Contains(t, content, `config "new_key"`)
	assert.NotContains(t, content, `secret "old_secret"`)

	// Summary uses per-service wording.
	assert.Contains(t, out.String(), "Replaced blocks for")
}

func TestRunDevPull_ServiceFlag_WorkspaceMismatch_Exits2(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")

	// File bound to a different workspace.
	existing := wxfile.File{
		Workspace: wxfile.Workspace{Tenant: "other-tenant", Project: "other-project"},
	}
	fh, _ := os.Create(outPath)
	wxfile.Write(fh, existing) //nolint:errcheck
	fh.Close()                 //nolint:errcheck

	fakeAPI := &fakeServicePullAPI{
		service: api.Service{ID: "s-1", Name: "api", Kind: "backend"},
	}

	var out bytes.Buffer
	env := testEnv(&out)
	env.TenantID = "tenant-1"
	env.ProjectID = "project-1"

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, false, "api")
	require.Error(t, err)
	assertErrUsageCmd(t, err)
	assert.Contains(t, err.Error(), "workspace mismatch")
}

func TestRunDevPull_ServiceFlag_ExistingFile_NoYes_NonTTY_Exits2(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")

	existing := wxfile.File{
		Workspace: wxfile.Workspace{Tenant: "tenant-1", Project: "project-1"},
	}
	fh, _ := os.Create(outPath)
	wxfile.Write(fh, existing) //nolint:errcheck
	fh.Close()                 //nolint:errcheck

	fakeAPI := &fakeServicePullAPI{
		service: api.Service{ID: "s-1", Name: "api", Kind: "backend"},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil // non-TTY

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, false, "api")
	require.Error(t, err)
	assertErrUsageCmd(t, err)
}

func TestRunDevPull_ServiceFlag_YesFlag_SkipsPrompt(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")

	existing := wxfile.File{
		Workspace: wxfile.Workspace{Tenant: "tenant-1", Project: "project-1"},
	}
	fh, _ := os.Create(outPath)
	wxfile.Write(fh, existing) //nolint:errcheck
	fh.Close()                 //nolint:errcheck

	fakeAPI := &fakeServicePullAPI{
		service: api.Service{ID: "s-1", Name: "api", Kind: "backend"},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil // non-TTY

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, true, "api")
	require.NoError(t, err)
}
