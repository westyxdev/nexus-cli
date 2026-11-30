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

func TestRunDevPull_ExistingFile_NoYes_NonTTY_Exits2(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")
	require.NoError(t, os.WriteFile(outPath, []byte("workspace {}"), 0600))

	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil // non-TTY

	err := RunDevPull(context.Background(), env, &fakePullAPI{}, outPath, false, "")
	require.Error(t, err)
	assertErrUsageCmd(t, err)
	assert.Contains(t, err.Error(), "exists")
}

func TestRunDevPull_ExistingFile_YesFlag_SkipsPrompt(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")

	f := wxfile.File{
		Workspace: wxfile.Workspace{Tenant: "tenant-1", Project: "project-1"},
	}
	fh, _ := os.Create(outPath)
	wxfile.Write(fh, f) //nolint:errcheck
	fh.Close()          //nolint:errcheck

	fakeAPI := &fakePullAPI{
		services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = nil // non-TTY, but --yes provided

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, true, "")
	require.NoError(t, err)
}

func TestRunDevPull_ExistingFile_TTY_UserDeclines_Aborts(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")
	require.NoError(t, os.WriteFile(outPath, []byte("workspace {}"), 0600))

	originalContent, _ := os.ReadFile(outPath)
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("n\n") // TTY saying "no"

	err := RunDevPull(context.Background(), env, &fakePullAPI{}, outPath, false, "")
	require.NoError(t, err)
	assert.Contains(t, out.String(), "cancelled")

	// File must be unchanged.
	currentContent, _ := os.ReadFile(outPath)
	assert.Equal(t, string(originalContent), string(currentContent))
}

func TestRunDevPull_ExistingFile_TTY_UserAccepts_Overwrites(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, ".wx")
	require.NoError(t, os.WriteFile(outPath, []byte("workspace {}"), 0600))

	fakeAPI := &fakePullAPI{
		services: []api.Service{{ID: "s-1", Name: "api", Kind: "backend"}},
	}
	var out bytes.Buffer
	env := testEnv(&out)
	env.In = strings.NewReader("Y\n") // TTY saying "yes"

	err := RunDevPull(context.Background(), env, fakeAPI, outPath, false, "")
	require.NoError(t, err)

	// File must have been overwritten with fresh content.
	data, _ := os.ReadFile(outPath)
	assert.NotEqual(t, "workspace {}", string(data))
	assert.Contains(t, string(data), "service")
}
