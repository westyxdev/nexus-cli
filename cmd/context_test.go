package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/config"
)

func cmdWithEnvFlag(t *testing.T, value string) *cobra.Command {
	t.Helper()
	c := &cobra.Command{Use: "test"}
	c.Flags().String("env", "", "")
	if value != "" {
		require.NoError(t, c.Flags().Set("env", value))
	}
	return c
}

func writeWorkspaceConfig(t *testing.T, dir, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".westyx"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".westyx", "config"), []byte(content), 0600))
}

// --- resolveEnvironment ---

func TestResolveEnvironment_FlagWins(t *testing.T) {
	c := cmdWithEnvFlag(t, "staging")
	env, source := resolveEnvironment(c, nil, "")
	assert.Equal(t, "staging", env)
	assert.Equal(t, envSourceFlag, source)
}

func TestResolveEnvironment_EnvVarWinsOverWorkspace(t *testing.T) {
	t.Setenv("WESTYX_ENV", "test")
	dir := t.TempDir()
	writeWorkspaceConfig(t, dir, "workspace {\n  environment = \"prod\"\n}\n")

	c := cmdWithEnvFlag(t, "")
	env, source := resolveEnvironment(c, nil, dir)
	assert.Equal(t, "test", env)
	assert.Equal(t, envSourceEnvVar, source)
}

func TestResolveEnvironment_WorkspaceWinsOverGlobal(t *testing.T) {
	dir := t.TempDir()
	writeWorkspaceConfig(t, dir, "workspace {\n  environment = \"prod\"\n}\n")
	store, err := config.OpenAt(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, store.Save(&config.Config{Context: config.ContextConfig{Environment: "staging"}}))

	c := cmdWithEnvFlag(t, "")
	env, source := resolveEnvironment(c, store, dir)
	assert.Equal(t, "prod", env)
	assert.Equal(t, envSourceWorkspace, source)
}

func TestResolveEnvironment_GlobalConfigFallback(t *testing.T) {
	store, err := config.OpenAt(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, store.Save(&config.Config{Context: config.ContextConfig{Environment: "staging"}}))

	c := cmdWithEnvFlag(t, "")
	env, source := resolveEnvironment(c, store, "")
	assert.Equal(t, "staging", env)
	assert.Equal(t, envSourceGlobal, source)
}

func TestResolveEnvironment_GlobalSkippedWithWestyxToken(t *testing.T) {
	t.Setenv("WESTYX_TOKEN", "tok")
	store, err := config.OpenAt(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, store.Save(&config.Config{Context: config.ContextConfig{Environment: "staging"}}))

	c := cmdWithEnvFlag(t, "")
	env, source := resolveEnvironment(c, store, "")
	assert.Equal(t, "", env)
	assert.Equal(t, envSourceNone, source)
}

func TestResolveEnvironment_NoneResolved(t *testing.T) {
	c := cmdWithEnvFlag(t, "")
	env, source := resolveEnvironment(c, nil, "")
	assert.Equal(t, "", env)
	assert.Equal(t, envSourceNone, source)
}

// --- noticeIfDefaultEnvironment ---

func TestNoticeIfDefaultEnvironment_FiresOnWorkspaceSource(t *testing.T) {
	var errBuf bytes.Buffer
	noticeIfDefaultEnvironment(&Env{Environment: "prod", EnvironmentSource: envSourceWorkspace, Err: &errBuf})
	assert.Contains(t, errBuf.String(), "prod")
	assert.Contains(t, errBuf.String(), "environment set all")
}

func TestNoticeIfDefaultEnvironment_FiresOnGlobalSource(t *testing.T) {
	var errBuf bytes.Buffer
	noticeIfDefaultEnvironment(&Env{Environment: "prod", EnvironmentSource: envSourceGlobal, Err: &errBuf})
	assert.Contains(t, errBuf.String(), "prod")
}

func TestNoticeIfDefaultEnvironment_SilentOnFlagSource(t *testing.T) {
	var errBuf bytes.Buffer
	noticeIfDefaultEnvironment(&Env{Environment: "prod", EnvironmentSource: envSourceFlag, Err: &errBuf})
	assert.Empty(t, errBuf.String())
}

func TestNoticeIfDefaultEnvironment_SilentOnEnvVarSource(t *testing.T) {
	var errBuf bytes.Buffer
	noticeIfDefaultEnvironment(&Env{Environment: "prod", EnvironmentSource: envSourceEnvVar, Err: &errBuf})
	assert.Empty(t, errBuf.String())
}

func TestNoticeIfDefaultEnvironment_SilentWhenQuiet(t *testing.T) {
	var errBuf bytes.Buffer
	noticeIfDefaultEnvironment(&Env{Environment: "prod", EnvironmentSource: envSourceWorkspace, Err: &errBuf, Quiet: true})
	assert.Empty(t, errBuf.String())
}

func TestNoticeIfDefaultEnvironment_SilentWhenEmpty(t *testing.T) {
	var errBuf bytes.Buffer
	noticeIfDefaultEnvironment(&Env{Environment: "", EnvironmentSource: envSourceGlobal, Err: &errBuf})
	assert.Empty(t, errBuf.String())
}

// --- noticeIfDefaultEnvironmentForArg ---

func TestNoticeForArg_SuppressedForUUID(t *testing.T) {
	var errBuf bytes.Buffer
	noticeIfDefaultEnvironmentForArg(
		&Env{Environment: "develop", EnvironmentSource: envSourceGlobal, Err: &errBuf},
		"4cb63045-dd7f-4bf7-abe9-1a01c22b7438")
	if errBuf.String() != "" {
		t.Errorf("a UUID lookup ignores the environment, so the notice is false: %q", errBuf.String())
	}
}

func TestNoticeForArg_PrintedForName(t *testing.T) {
	var errBuf bytes.Buffer
	noticeIfDefaultEnvironmentForArg(
		&Env{Environment: "develop", EnvironmentSource: envSourceGlobal, Err: &errBuf},
		"website")
	if !strings.Contains(errBuf.String(), `using default environment "develop"`) {
		t.Errorf("a name lookup is narrowed by the environment, so it must say so: %q", errBuf.String())
	}
}

func TestNoticeForArg_PrintedForEmptyArg(t *testing.T) {
	var errBuf bytes.Buffer
	noticeIfDefaultEnvironmentForArg(
		&Env{Environment: "develop", EnvironmentSource: envSourceGlobal, Err: &errBuf}, "")
	if !strings.Contains(errBuf.String(), `using default environment "develop"`) {
		t.Errorf("no service named means every service in the environment, so the filter does apply: %q", errBuf.String())
	}
}

func TestResolveContext_ProjectFlagAndEnv(t *testing.T) {
	c := &cobra.Command{Use: "test"}
	c.Flags().String("tenant", "", "")
	c.Flags().String("project", "", "")
	require.NoError(t, c.Flags().Set("tenant", "t-1"))
	require.NoError(t, c.Flags().Set("project", "p-flag"))

	tenant, proj := resolveContext(c, nil, "")
	assert.Equal(t, "t-1", tenant)
	assert.Equal(t, "p-flag", proj)

	// --project alone overrides workspace project while keeping workspace tenant
	dir := t.TempDir()
	writeWorkspaceConfig(t, dir, "workspace {\n  tenant = \"t-ws\"\n  project = \"p-ws\"\n}\n")
	c2 := &cobra.Command{Use: "test"}
	c2.Flags().String("tenant", "", "")
	c2.Flags().String("project", "", "")
	require.NoError(t, c2.Flags().Set("project", "p-override"))
	tenant, proj = resolveContext(c2, nil, dir)
	assert.Equal(t, "t-ws", tenant)
	assert.Equal(t, "p-override", proj)

	// WESTYX_PROJECT overrides workspace project even when WESTYX_TENANT is unset
	t.Setenv("WESTYX_PROJECT", "p-env")
	c3 := &cobra.Command{Use: "test"}
	c3.Flags().String("tenant", "", "")
	c3.Flags().String("project", "", "")
	tenant, proj = resolveContext(c3, nil, dir)
	assert.Equal(t, "t-ws", tenant)
	assert.Equal(t, "p-env", proj)
}
