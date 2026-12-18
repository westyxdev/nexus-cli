package cmd

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

func seedCreds(t *testing.T, dir string, names ...string) {
	t.Helper()
	var entries []devcreds.Entry
	for i, name := range names {
		entries = append(entries, devcreds.Entry{
			ServiceID:   "svc-" + name,
			ServiceName: name,
			Endpoint:    "https://" + name + ".westyx.dev",
			Token:       "tok",
			ExpiresAt:   time.Now().Add(time.Hour),
			TenantID:    "t-" + string(rune('0'+i)),
			ProjectID:   "p-1",
		})
	}
	require.NoError(t, devcreds.Save(dir, entries))
}

func TestRunDevTeardown_NoFlags_Exits2(t *testing.T) {
	var out bytes.Buffer
	env := testEnv(&out)
	err := RunDevTeardown(context.Background(), env, t.TempDir(), "", false, false, nil)
	require.Error(t, err)
	assertErrUsageCmd(t, err)
}

func TestRunDevTeardown_ServiceAndAll_Exits2(t *testing.T) {
	var out bytes.Buffer
	env := testEnv(&out)
	err := RunDevTeardown(context.Background(), env, t.TempDir(), "api", true, false, nil)
	require.Error(t, err)
	assertErrUsageCmd(t, err)
}

func TestRunDevTeardown_ServiceByID_Removes(t *testing.T) {
	dir := t.TempDir()
	seedCreds(t, dir, "api", "payments")

	var out bytes.Buffer
	env := testEnv(&out)
	err := RunDevTeardown(context.Background(), env, dir, "svc-api", false, false, nil)
	require.NoError(t, err)

	entries, _ := devcreds.Load(dir)
	require.Len(t, entries, 1)
	assert.Equal(t, "payments", entries[0].ServiceName)
}

func TestRunDevTeardown_ServiceByName_Removes(t *testing.T) {
	dir := t.TempDir()
	seedCreds(t, dir, "api", "payments")

	var out bytes.Buffer
	env := testEnv(&out)
	err := RunDevTeardown(context.Background(), env, dir, "payments", false, false, nil)
	require.NoError(t, err)

	entries, _ := devcreds.Load(dir)
	require.Len(t, entries, 1)
	assert.Equal(t, "api", entries[0].ServiceName)
}

func TestRunDevTeardown_ServiceNotFound_IdempotentExit0(t *testing.T) {
	dir := t.TempDir()
	seedCreds(t, dir, "api")

	var out bytes.Buffer
	env := testEnv(&out)
	err := RunDevTeardown(context.Background(), env, dir, "nonexistent", false, false, nil)
	require.NoError(t, err)
	assert.Contains(t, out.String(), "nothing to remove")
}

func TestRunDevTeardown_All_NoTTY_NoYes_Exits2(t *testing.T) {
	dir := t.TempDir()
	seedCreds(t, dir, "api")

	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil
	err := RunDevTeardown(context.Background(), env, dir, "", true, false, nil)
	require.Error(t, err)
	assertErrUsageCmd(t, err)
}

func TestRunDevTeardown_All_TTY_Declines_Cancels(t *testing.T) {
	dir := t.TempDir()
	seedCreds(t, dir, "api")

	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("n\n")
	err := RunDevTeardown(context.Background(), env, dir, "", true, false, nil)
	require.NoError(t, err)
	assert.Contains(t, out.String(), "cancelled")

	entries, _ := devcreds.Load(dir)
	assert.Len(t, entries, 1)
}

func TestRunDevTeardown_All_TTY_Accepts_RemovesAll(t *testing.T) {
	dir := t.TempDir()
	seedCreds(t, dir, "api", "payments")

	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("y\n")
	err := RunDevTeardown(context.Background(), env, dir, "", true, false, nil)
	require.NoError(t, err)

	entries, _ := devcreds.Load(dir)
	assert.Empty(t, entries)
}

func TestRunDevTeardown_All_YesFlag_RemovesWithoutPrompt(t *testing.T) {
	dir := t.TempDir()
	seedCreds(t, dir, "api", "payments")

	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil // non-TTY
	err := RunDevTeardown(context.Background(), env, dir, "", true, true, nil)
	require.NoError(t, err)

	entries, _ := devcreds.Load(dir)
	assert.Empty(t, entries)
}

func TestRunDevTeardown_ScopedToActiveProfile(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, devcreds.Save(dir, []devcreds.Entry{
		{ServiceID: "s1", ServiceName: "api", Endpoint: "https://a.westyx.dev", Token: "t1", Profile: "default"},
		{ServiceID: "s2", ServiceName: "api", Endpoint: "https://b.westyx.dev", Token: "t2", Profile: "work"},
	}))

	var out bytes.Buffer
	env := testEnv(&out)
	env.Profile = "work"
	require.NoError(t, RunDevTeardown(context.Background(), env, dir, "api", false, false, nil))

	entries, err := devcreds.Load(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "default", entries[0].Profile)

	// --all in default removes default while leaving anything else (seed work again).
	require.NoError(t, devcreds.Save(dir, []devcreds.Entry{
		{ServiceID: "s1", ServiceName: "api", Endpoint: "https://a.westyx.dev", Token: "t1", Profile: "default"},
		{ServiceID: "s2", ServiceName: "api", Endpoint: "https://b.westyx.dev", Token: "t2", Profile: "work"},
	}))
	env.Profile = "default"
	require.NoError(t, RunDevTeardown(context.Background(), env, dir, "", true, true, nil))
	entries, err = devcreds.Load(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "work", entries[0].Profile)
}
