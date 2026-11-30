package cmd_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

func TestGate_YesShortCircuits(t *testing.T) {
	var out bytes.Buffer
	proceed, err := cmd.Gate(nil, &out, cmd.GateOpts{Yes: true})
	require.NoError(t, err)
	assert.True(t, proceed)
	assert.Empty(t, out.String(), "Gate should not write to out when --yes is set")
}

func TestGate_NoTTYWithoutYes_ReturnsErrUsage(t *testing.T) {
	var out bytes.Buffer
	proceed, err := cmd.Gate(nil, &out, cmd.GateOpts{NoTTYReason: "refusing without --yes"})
	require.Error(t, err)
	assert.False(t, proceed)
	var ce *clierror.CLIError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, 2, ce.Code)
	assert.Contains(t, err.Error(), "refusing without --yes")
}

func TestGate_TTY_AcceptYesProceeds(t *testing.T) {
	var out bytes.Buffer
	proceed, err := cmd.Gate(strings.NewReader("y\n"), &out, cmd.GateOpts{Prompt: "Overwrite?"})
	require.NoError(t, err)
	assert.True(t, proceed)
	assert.Contains(t, out.String(), "Overwrite?")
	assert.NotContains(t, out.String(), "cancelled")
}

func TestGate_TTY_AnswerNoCancels(t *testing.T) {
	var out bytes.Buffer
	proceed, err := cmd.Gate(strings.NewReader("n\n"), &out, cmd.GateOpts{Prompt: "Overwrite?"})
	require.NoError(t, err)
	assert.False(t, proceed)
	assert.Contains(t, out.String(), "cancelled")
}

func TestGate_DefaultYProceedsOnEmpty(t *testing.T) {
	var out bytes.Buffer
	proceed, err := cmd.Gate(strings.NewReader("\n"), &out, cmd.GateOpts{Prompt: "?", Default: true})
	require.NoError(t, err)
	assert.True(t, proceed, "empty answer with Default=true should proceed")
	assert.Contains(t, out.String(), "[Y/n]")
}

func TestGate_DefaultNDeclinesOnEmpty(t *testing.T) {
	var out bytes.Buffer
	proceed, err := cmd.Gate(strings.NewReader("\n"), &out, cmd.GateOpts{Prompt: "?", Default: false})
	require.NoError(t, err)
	assert.False(t, proceed, "empty answer with Default=false should decline")
	assert.Contains(t, out.String(), "[y/N]")
	assert.Contains(t, out.String(), "cancelled")
}
