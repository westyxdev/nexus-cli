package cmd_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/api"
)

func TestRunAnalyze_WritesWxFileNextToEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("LOG_LEVEL=debug\n"), 0644))

	var out bytes.Buffer
	opts := cmd.AnalyzeOptions{
		InputPath:  envPath,
		OutputPath: filepath.Join(dir, "out.wx"),
	}
	err := cmd.RunAnalyze(context.Background(), &out, opts)
	require.NoError(t, err)

	data, err := os.ReadFile(opts.OutputPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), `config "LOG_LEVEL"`)
}

func TestRunAnalyze_ClassifiesSecretAndFlag(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := "DB_PASSWORD=abc\nFEATURE_NEW=true\nHOST=localhost\n"
	require.NoError(t, os.WriteFile(envPath, []byte(content), 0644))

	opts := cmd.AnalyzeOptions{
		InputPath:  filepath.Join(dir, ".env"),
		OutputPath: filepath.Join(dir, "out.wx"),
	}
	require.NoError(t, cmd.RunAnalyze(context.Background(), &bytes.Buffer{}, opts))

	data, err := os.ReadFile(opts.OutputPath)
	require.NoError(t, err)
	s := string(data)
	assert.Contains(t, s, `secret "DB_PASSWORD"`)
	assert.Contains(t, s, `flag "FEATURE_NEW"`)
	assert.Contains(t, s, `config "HOST"`)
}

func TestRunAnalyze_OutputPathOverridden(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("KEY=val\n"), 0644))

	customOut := filepath.Join(dir, "custom.wx")
	opts := cmd.AnalyzeOptions{InputPath: envPath, OutputPath: customOut}
	require.NoError(t, cmd.RunAnalyze(context.Background(), &bytes.Buffer{}, opts))

	_, err := os.Stat(customOut)
	assert.NoError(t, err, "output file should exist at custom path")
}

func TestRunAnalyze_ExistsWithoutOverwrite_ExitsError(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("KEY=val\n"), 0644))

	outPath := filepath.Join(dir, "out.wx")
	require.NoError(t, os.WriteFile(outPath, []byte("existing"), 0644))

	opts := cmd.AnalyzeOptions{InputPath: envPath, OutputPath: outPath, Overwrite: false}
	err := cmd.RunAnalyze(context.Background(), &bytes.Buffer{}, opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--overwrite")
}

func TestRunAnalyze_ExistsWithOverwrite_Replaces(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("KEY=val\n"), 0644))

	outPath := filepath.Join(dir, "out.wx")
	require.NoError(t, os.WriteFile(outPath, []byte("existing"), 0644))

	opts := cmd.AnalyzeOptions{InputPath: envPath, OutputPath: outPath, Overwrite: true}
	require.NoError(t, cmd.RunAnalyze(context.Background(), &bytes.Buffer{}, opts))

	data, _ := os.ReadFile(outPath)
	assert.Contains(t, string(data), `config "KEY"`)
}

func TestRunAnalyze_AppendsGitignoreOnFirstWrite(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("KEY=val\n"), 0644))

	gitignorePath := filepath.Join(dir, ".gitignore")
	require.NoError(t, os.WriteFile(gitignorePath, []byte("node_modules/\n"), 0644))

	outPath := filepath.Join(dir, "out.wx")
	opts := cmd.AnalyzeOptions{InputPath: envPath, OutputPath: outPath}
	require.NoError(t, cmd.RunAnalyze(context.Background(), &bytes.Buffer{}, opts))

	data, err := os.ReadFile(gitignorePath)
	require.NoError(t, err)
	s := string(data)
	assert.Contains(t, s, "*.wx")
	assert.Contains(t, s, "!.westyx/example.wx")
}

func TestRunAnalyze_CreatesGitignoreIfAbsent(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("KEY=val\n"), 0644))

	outPath := filepath.Join(dir, "out.wx")
	opts := cmd.AnalyzeOptions{InputPath: envPath, OutputPath: outPath}
	require.NoError(t, cmd.RunAnalyze(context.Background(), &bytes.Buffer{}, opts))

	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "*.wx")
}

func TestRunAnalyze_MonorepoGroupsEntries(t *testing.T) {
	dir := t.TempDir()
	content := "PAYMENTS_KEY=secret\nPAYMENTS_URL=http://pay.example.com\nAUTH_TOKEN=tok\nAUTH_SECRET=sec\n"
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte(content), 0644))

	outPath := filepath.Join(dir, "out.wx")
	opts := cmd.AnalyzeOptions{InputPath: envPath, OutputPath: outPath, Monorepo: true}
	require.NoError(t, cmd.RunAnalyze(context.Background(), &bytes.Buffer{}, opts))

	data, _ := os.ReadFile(outPath)
	s := string(data)
	assert.Contains(t, s, `service "payments"`)
	assert.Contains(t, s, `service "auth"`)
}

// With a resolved service and an active context the file needs no editing: the
// workspace is filled as dev pull fills it, and the values are written against
// the real service instead of a template.
func TestRunAnalyze_BindsToTheServiceAndTheContext(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("APP_ENV=development\n"), 0644))
	outPath := filepath.Join(dir, "out.wx")

	opts := cmd.AnalyzeOptions{
		InputPath: envPath, OutputPath: outPath,
		Tenant: "7565e284-e100-4b05-970a-acf6b7dd4504", Project: "14ecd107-375c-4bc5-b5f7-f926b6c1e807",
		Target: &api.Service{ID: "0d0d95a8-91ee-453f-80b1-275cb0e3fa10", Name: "website", Kind: "backend"},
	}
	var out bytes.Buffer
	require.NoError(t, cmd.RunAnalyze(context.Background(), &out, opts))

	wx, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Contains(t, string(wx), "7565e284-e100-4b05-970a-acf6b7dd4504")
	assert.Contains(t, string(wx), "14ecd107-375c-4bc5-b5f7-f926b6c1e807")
	assert.Contains(t, string(wx), `service "website"`)
	assert.Contains(t, string(wx), "0d0d95a8-91ee-453f-80b1-275cb0e3fa10")
	assert.NotContains(t, string(wx), `service "default"`)
	assert.NotContains(t, out.String(), "not yet implemented")
}

func TestRunAnalyze_TemplateServiceBlockWhenNoServiceID(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(envPath, []byte("KEY=val\n"), 0644))

	outPath := filepath.Join(dir, "out.wx")
	opts := cmd.AnalyzeOptions{InputPath: envPath, OutputPath: outPath}
	require.NoError(t, cmd.RunAnalyze(context.Background(), &bytes.Buffer{}, opts))

	data, _ := os.ReadFile(outPath)
	s := string(data)
	assert.Contains(t, s, "Fill in to create a new service")
}

// Measured on a real .env: the connection settings were imported as resources,
// the key in plaintext - storing the credential for Nexus inside Nexus.
func TestRunAnalyze_SkipsNexusConnectionSettings(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, ".env")
	outPath := filepath.Join(dir, ".wx")
	if err := os.WriteFile(in, []byte("WESTYX_API_ENDPOINT=https://velvet.westyx.dev\nWESTYX_API_KEY=wxs_secret\nwestyx_service_endpoint=https://x\nAPP_ENV=development\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cmd.RunAnalyze(context.Background(), &out, cmd.AnalyzeOptions{InputPath: in, OutputPath: outPath}); err != nil {
		t.Fatalf("RunAnalyze: %v", err)
	}
	wx, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"WESTYX_API_ENDPOINT", "WESTYX_API_KEY", "wxs_secret", "westyx_service_endpoint"} {
		if strings.Contains(string(wx), gone) {
			t.Errorf("the .wx still carries %q:\n%s", gone, wx)
		}
	}
	if !strings.Contains(string(wx), "APP_ENV") {
		t.Errorf("an ordinary value must stay:\n%s", wx)
	}
	if !strings.Contains(out.String(), "skipped WESTYX_API_KEY") {
		t.Errorf("each skipped key must be named; got %q", out.String())
	}
}
