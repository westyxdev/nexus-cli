package cmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/api"
)

func newTestSecretSetCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "set"}
	cmd.Flags().String("service", "", "")
	cmd.Flags().String("env", "", "")
	cmd.Flags().String("type", "", "")
	cmd.Flags().String("from-file", "", "")
	return cmd
}

func TestParseSecretSetFlags_PEMValueWithoutDoubleDash(t *testing.T) {
	pem := "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcw\n-----END PRIVATE KEY-----\n"

	cmd := newTestSecretSetCmd()
	pos, showHelp, err := parseSecretSetFlags(cmd, []string{"TLS_KEY", pem, "--service", "api", "--type", "file"})
	require.NoError(t, err)
	assert.False(t, showHelp)
	assert.Equal(t, []string{"TLS_KEY", pem}, pos)

	svc, _ := cmd.Flags().GetString("service")
	typ, _ := cmd.Flags().GetString("type")
	assert.Equal(t, "api", svc)
	assert.Equal(t, "file", typ)
}

func TestParseSecretSetFlags_RejectsUnknownFlag(t *testing.T) {
	cmd := newTestSecretSetCmd()
	_, _, err := parseSecretSetFlags(cmd, []string{"TLS_KEY", "--unknown-flag", "val"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown flag")
}

func TestBuildSecretSetArgs_FromFileUTF8DefaultsToFile(t *testing.T) {
	dir := t.TempDir()
	pem := "-----BEGIN CERTIFICATE-----\nLINE1\nLINE2\n-----END CERTIFICATE-----\n"
	path := filepath.Join(dir, "server.pem")
	require.NoError(t, os.WriteFile(path, []byte(pem), 0o600))

	got, err := buildSecretSetArgs([]string{"TLS_CERT"}, path, "", false, "api", strings.NewReader(""))
	require.NoError(t, err)
	assert.Equal(t, "TLS_CERT", got.Key)
	assert.Equal(t, pem, got.Value)
	assert.Equal(t, "file", got.SecretType)
	assert.Equal(t, map[string]any{"filename": "server.pem", "encoding": "utf8"}, got.SecretMetadata)
}

func TestBuildSecretSetArgs_FromFileRespectsExplicitTypeOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token.txt")
	require.NoError(t, os.WriteFile(path, []byte("plain-secret"), 0o600))

	got, err := buildSecretSetArgs([]string{"API_TOKEN"}, path, "text", true, "api", strings.NewReader(""))
	require.NoError(t, err)
	assert.Equal(t, "text", got.SecretType)
	assert.Equal(t, "plain-secret", got.Value)
}

func TestBuildSecretSetArgs_FromFileBinaryEncodesBase64(t *testing.T) {
	dir := t.TempDir()
	bin := []byte{0x30, 0x82, 0x00, 0xff, 0xfe, 0x01}
	path := filepath.Join(dir, "keystore.p12")
	require.NoError(t, os.WriteFile(path, bin, 0o600))

	got, err := buildSecretSetArgs([]string{"KEYSTORE"}, path, "", false, "api", strings.NewReader(""))
	require.NoError(t, err)
	assert.Equal(t, "file", got.SecretType)
	assert.Equal(t, base64.StdEncoding.EncodeToString(bin), got.Value)
	assert.Equal(t, map[string]any{"filename": "keystore.p12", "encoding": "base64"}, got.SecretMetadata)
}

func TestBuildSecretSetArgs_StdinDashAndFromFileDash(t *testing.T) {
	pem := "-----BEGIN PUBLIC KEY-----\nABC\n-----END PUBLIC KEY-----\n"

	gotDash, err := buildSecretSetArgs([]string{"PUB_KEY", "-"}, "", "", false, "api", strings.NewReader(pem))
	require.NoError(t, err)
	assert.Equal(t, pem, gotDash.Value)
	assert.Equal(t, "", gotDash.SecretType)
	assert.Nil(t, gotDash.SecretMetadata)

	gotFromStdin, err := buildSecretSetArgs([]string{"PUB_KEY"}, "-", "", false, "api", strings.NewReader(pem))
	require.NoError(t, err)
	assert.Equal(t, pem, gotFromStdin.Value)
	assert.Equal(t, "file", gotFromStdin.SecretType)
	assert.Equal(t, map[string]any{"encoding": "utf8"}, gotFromStdin.SecretMetadata)
}

func TestBuildSecretSetArgs_RejectsBothPositionalAndFromFile(t *testing.T) {
	_, err := buildSecretSetArgs([]string{"KEY", "inline"}, "/tmp/a.pem", "", false, "api", strings.NewReader(""))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot pass both")
}

func TestBuildSecretSetArgs_RejectsOversizedInput(t *testing.T) {
	oversized := bytes.NewReader(make([]byte, maxSecretFileBytes+1))
	_, err := buildSecretSetArgs([]string{"BIG"}, "-", "", false, "api", oversized)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds maximum secret size")
}

func TestRunResourceSet_SecretWithMetadata(t *testing.T) {
	apiMock := &fakeResourceAPI{
		services: []api.Service{{ID: "svc-1", Name: "api", Env: "develop"}},
	}
	var out bytes.Buffer
	env := &Env{ProjectID: "proj-1", Out: &out}

	err := RunResourceSet(context.Background(), env, apiMock, secretKind, ResourceSetArgs{
		Key:            "TLS_CERT",
		Value:          "-----BEGIN CERTIFICATE-----\nabc\n",
		Service:        "api",
		SecretType:     "file",
		SecretMetadata: map[string]any{"filename": "tls.pem", "encoding": "utf8"},
	})
	require.NoError(t, err)
	require.Len(t, apiMock.secretCalls, 1)
	assert.Equal(t, "file", apiMock.secretCalls[0].secretType)
	assert.Equal(t, map[string]any{"filename": "tls.pem", "encoding": "utf8"}, apiMock.secretCalls[0].metadata)
}

func TestRunResourceDelete_Secret(t *testing.T) {
	t.Parallel()

	services := []api.Service{{ID: "svc-1", Name: "api", Env: "prod"}}

	t.Run("requires active project and --service", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		env := testEnv(&out)
		env.ProjectID = ""
		assertExit(t, RunResourceDelete(context.Background(), env, &fakeResourceAPI{}, secretKind, ResourceDeleteArgs{Key: "DB_PASS", Service: "api", Yes: true}), 2)

		env = testEnv(&out)
		assertExit(t, RunResourceDelete(context.Background(), env, &fakeResourceAPI{}, secretKind, ResourceDeleteArgs{Key: "DB_PASS", Yes: true}), 2)
	})

	t.Run("refuses non-TTY without --yes", func(t *testing.T) {
		t.Parallel()
		f := &fakeResourceAPI{services: services}
		var out bytes.Buffer
		env := testEnv(&out)
		env.In = nil

		assertExit(t, RunResourceDelete(context.Background(), env, f, secretKind, ResourceDeleteArgs{Key: "DB_PASS", Service: "api"}), 2)
		assert.Empty(t, f.secretDeletes)
	})

	t.Run("TTY confirm and decline", func(t *testing.T) {
		t.Parallel()
		f := &fakeResourceAPI{services: services}
		var out bytes.Buffer
		env := testEnv(&out)
		env.In = strings.NewReader("n\n")

		require.NoError(t, RunResourceDelete(context.Background(), env, f, secretKind, ResourceDeleteArgs{Key: "DB_PASS", Service: "api"}))
		assert.Empty(t, f.secretDeletes)
		assert.Contains(t, out.String(), "cancelled")

		out.Reset()
		env.In = strings.NewReader("y\n")
		require.NoError(t, RunResourceDelete(context.Background(), env, f, secretKind, ResourceDeleteArgs{Key: "DB_PASS", Service: "api"}))
		require.Len(t, f.secretDeletes, 1)
		assert.Nil(t, f.secretDeletes[0].version)
		assert.Contains(t, out.String(), `✓ secret "DB_PASS" deleted from api.`)
	})

	t.Run("specific --version with --yes and JSON output", func(t *testing.T) {
		t.Parallel()
		f := &fakeResourceAPI{services: services}
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "json"

		err := RunResourceDelete(context.Background(), env, f, secretKind, ResourceDeleteArgs{
			Key: "DB_PASS", Service: "api", Version: 3, Yes: true,
		})
		require.NoError(t, err)
		require.Len(t, f.secretDeletes, 1)
		require.NotNil(t, f.secretDeletes[0].version)
		assert.Equal(t, 3, *f.secretDeletes[0].version)

		var got struct {
			Kind    string `json:"kind"`
			Key     string `json:"key"`
			Version int    `json:"version"`
			Deleted bool   `json:"deleted"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &got))
		assert.Equal(t, "secret", got.Kind)
		assert.Equal(t, "DB_PASS", got.Key)
		assert.Equal(t, 3, got.Version)
		assert.True(t, got.Deleted)
	})

	t.Run("plain output and negative version validation", func(t *testing.T) {
		t.Parallel()
		f := &fakeResourceAPI{services: services}
		var out bytes.Buffer
		env := testEnv(&out)
		env.Format = "plain"

		require.NoError(t, RunResourceDelete(context.Background(), env, f, secretKind, ResourceDeleteArgs{
			Key: "DB_PASS", Service: "api", Yes: true,
		}))
		assert.Equal(t, "DB_PASS\n", out.String())

		assertExit(t, RunResourceDelete(context.Background(), env, f, secretKind, ResourceDeleteArgs{
			Key: "DB_PASS", Service: "api", Version: -1, Yes: true,
		}), 2)
	})

	t.Run("surfaces 409 dependency conflict clearly", func(t *testing.T) {
		t.Parallel()
		f := &fakeResourceAPI{
			services:  services,
			deleteErr: &api.ErrDependencyConflict{Kind: "secret", Key: "DB_PASS", Detail: "dependency_exists"},
		}
		var out bytes.Buffer
		env := testEnv(&out)

		err := RunResourceDelete(context.Background(), env, f, secretKind, ResourceDeleteArgs{
			Key: "DB_PASS", Service: "api", Yes: true,
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "still referenced by an active config")
	})
}
