package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

// runFailing executes a throwaway subcommand that fails with err and returns
// what the user would see on stderr, plus the error Execute reported.
func runFailing(t *testing.T, format string, args []string, err error) (stderr string, execErr error) {
	t.Helper()
	t.Setenv("WESTYX_NO_UPDATE_CHECK", "1")

	failing := &cobra.Command{
		Use:   "boom",
		Short: "a command that fails",
		RunE:  func(*cobra.Command, []string) error { return err },
	}
	failing.Flags().String("thing", "", "a flag so the usage block has content")
	rootCmd.AddCommand(failing)

	// One buffer for both streams: in production cobra's own error and usage
	// output both land on stderr, so splitting them here would hide a
	// regression instead of catching it.
	var errBuf bytes.Buffer
	rootCmd.SetErr(&errBuf)
	rootCmd.SetOut(&errBuf)
	rootCmd.SetArgs(append([]string{"boom"}, args...))
	require.NoError(t, rootCmd.PersistentFlags().Set("format", format))

	t.Cleanup(func() {
		rootCmd.RemoveCommand(failing)
		rootCmd.SetArgs(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetOut(nil)
		_ = rootCmd.PersistentFlags().Set("format", "table")
	})

	execErr = Execute("test")
	return errBuf.String(), execErr
}

func TestExecute_RuntimeErrorOmitsUsageBlock(t *testing.T) {
	stderr, gotErr := runFailing(t, "table", nil, errors.New("the server refused the request"))
	require.Error(t, gotErr)

	assert.Contains(t, stderr, "Error: the server refused the request")
	assert.NotContains(t, stderr, "Usage:", "usage text is noise on a runtime failure")
	assert.Equal(t, 1, clierror.ExitCode(gotErr))
}

func TestExecute_MalformedInvocationKeepsUsageBlock(t *testing.T) {
	stderr, gotErr := runFailing(t, "table", nil, clierror.ErrInvocation("accepts 1 arg(s), received 3"))
	require.Error(t, gotErr)

	assert.Contains(t, stderr, "Error: accepts 1 arg(s), received 3")
	assert.Contains(t, stderr, "Usage:", "the usage block is the answer to a malformed invocation")
	assert.Equal(t, 2, clierror.ExitCode(gotErr))
}

// The reported case: a name that matches several services. The flag was spelled
// correctly, so the usage block answers nothing - but the exit code is still 2.
func TestExecute_UnresolvedArgumentExits2WithoutUsageBlock(t *testing.T) {
	stderr, gotErr := runFailing(t, "table", nil,
		clierror.ErrUsage(`multiple items match "website" (a, b, c) - use the UUID to disambiguate`))
	require.Error(t, gotErr)

	assert.Contains(t, stderr, `multiple items match "website"`)
	assert.NotContains(t, stderr, "Usage:")
	assert.Equal(t, 2, clierror.ExitCode(gotErr))
}

func TestExecute_UnknownFlagKeepsUsageBlockAndExits2(t *testing.T) {
	stderr, gotErr := runFailing(t, "table", []string{"--bogus"}, nil)
	require.Error(t, gotErr)

	assert.Contains(t, stderr, "Usage:")
	assert.Equal(t, 2, clierror.ExitCode(gotErr))
}

func TestExecute_JSONFormatWritesParseableEnvelopeToStderr(t *testing.T) {
	stderr, gotErr := runFailing(t, "json",
		nil, clierror.AuthReason("developer_wif_disabled", "Developer WIF is disabled for this project"))
	require.Error(t, gotErr)

	var envelope map[string]string
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(stderr)), &envelope),
		"a script must be able to parse the failure: %q", stderr)
	assert.Equal(t, "developer_wif_disabled", envelope["error"])
	assert.Equal(t, "Developer WIF is disabled for this project", envelope["message"])
	assert.NotContains(t, stderr, "Usage:")
	assert.Equal(t, 3, clierror.ExitCode(gotErr))
}

func TestExecute_JSONEnvelopeAlwaysCarriesBothKeys(t *testing.T) {
	stderr, gotErr := runFailing(t, "json", nil, errors.New("something with no machine code"))
	require.Error(t, gotErr)

	var envelope map[string]string
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(stderr)), &envelope))
	_, hasError := envelope["error"]
	assert.True(t, hasError, "the envelope shape must not vary per command")
	assert.Equal(t, "something with no machine code", envelope["message"])
}

func TestRootCmd_DebugIsAPersistentFlag(t *testing.T) {
	f := rootCmd.PersistentFlags().Lookup("debug")
	require.NotNil(t, f, "--debug must be persistent so every command accepts it")
	assert.Equal(t, "false", f.DefValue)
}

// A supervised child's exit prints nothing: the child already reported its own failure.
func TestExecute_ChildExitIsSilent(t *testing.T) {
	for _, format := range []string{"table", "json"} {
		stderr, gotErr := runFailing(t, format, nil, clierror.ChildExit(130))
		require.Error(t, gotErr)
		assert.Empty(t, stderr, format)
		assert.Equal(t, 130, clierror.ExitCode(gotErr))
	}
}
