package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/config"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

func seedProfile(t *testing.T, dir, name, email, tenantName, endpoint string) {
	t.Helper()
	store, err := config.OpenAtProfile(dir, name)
	require.NoError(t, err)
	require.NoError(t, store.Save(&config.Config{
		Auth: config.AuthConfig{UserEmail: email, AccessToken: "tok-" + name, RefreshToken: "ref-" + name},
		Context: config.ContextConfig{
			Tenant: config.NamedRef{ID: "t-" + name, Name: tenantName},
		},
		Endpoint: endpoint,
	}))
}

func TestProfileList_Formats(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "westyx")
	seedProfile(t, dir, "default", "alice@example.com", "Acme", "")
	seedProfile(t, dir, "work", "bob@corp.io", "Corp", "https://corp.westyx.dev")

	var tableOut bytes.Buffer
	require.NoError(t, RunProfileList(dir, &tableOut, "table"))
	assert.Contains(t, tableOut.String(), "ACTIVE")
	assert.Contains(t, tableOut.String(), "*")
	assert.Contains(t, tableOut.String(), "default")
	assert.Contains(t, tableOut.String(), "work")

	var jsonOut bytes.Buffer
	require.NoError(t, RunProfileList(dir, &jsonOut, "json"))
	var items []config.ProfileSummary
	require.NoError(t, json.Unmarshal(jsonOut.Bytes(), &items))
	require.Len(t, items, 2)
	assert.Equal(t, "default", items[0].Name)
	assert.True(t, items[0].Active)
	assert.Equal(t, "work", items[1].Name)
	assert.False(t, items[1].Active)

	var plainOut bytes.Buffer
	require.NoError(t, RunProfileList(dir, &plainOut, "plain"))
	assert.Contains(t, plainOut.String(), "*\tdefault\talice@example.com\tAcme")
}

func TestProfileUseAndDelete_CleansProfileDevCreds(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "westyx")
	seedProfile(t, dir, "default", "alice@example.com", "Acme", "")
	seedProfile(t, dir, "work", "bob@corp.io", "Corp", "")
	require.NoError(t, devcreds.Save(dir, []devcreds.Entry{
		{ServiceID: "s1", ServiceName: "api", Endpoint: "https://a.westyx.dev", Token: "t1", ExpiresAt: time.Now().Add(time.Hour), Profile: "default"},
		{ServiceID: "s2", ServiceName: "api", Endpoint: "https://b.westyx.dev", Token: "t2", ExpiresAt: time.Now().Add(time.Hour), Profile: "work"},
	}))

	var out bytes.Buffer
	require.NoError(t, RunProfileUse(dir, "work", &out, false))
	store, _ := config.OpenAt(dir)
	active, _ := store.ActiveProfile()
	assert.Equal(t, "work", active)

	err := RunProfileUse(dir, "missing", &out, false)
	require.Error(t, err)
	assert.Equal(t, 2, clierror.ExitCode(err))

	err = RunProfileUse(dir, "bad name", &out, false)
	require.Error(t, err)
	assert.Equal(t, 2, clierror.ExitCode(err))

	var revoked string
	revoke := func(_ context.Context, tok string) error { revoked = tok; return nil }
	out.Reset()
	require.NoError(t, RunProfileDeleteWithRevoke(context.Background(), dir, "work", &out, false, revoke))
	assert.Equal(t, "ref-work", revoked)
	assert.Contains(t, out.String(), `Active profile is now "default"`)
	active, _ = store.ActiveProfile()
	assert.Equal(t, "default", active)

	remaining, err := devcreds.Load(dir)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	assert.Equal(t, "default", remaining[0].Profile)
}

func TestResolveProfile_PrecedenceAndValidation(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().String("profile", "", "")

	t.Setenv("WESTYX_PROFILE", "from-env")
	got, err := resolveProfile(cmd)
	require.NoError(t, err)
	assert.Equal(t, "from-env", got)

	require.NoError(t, cmd.Flags().Set("profile", "from-flag"))
	got, err = resolveProfile(cmd)
	require.NoError(t, err)
	assert.Equal(t, "from-flag", got)

	require.NoError(t, cmd.Flags().Set("profile", "invalid profile!"))
	_, err = resolveProfile(cmd)
	require.Error(t, err)
	assertErrUsageCmd(t, err)
}
