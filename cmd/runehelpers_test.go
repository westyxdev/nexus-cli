package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveOutputPath(t *testing.T) {
	t.Run("explicit flag wins", func(t *testing.T) {
		assert.Equal(t, "custom/path.wx", resolveOutputPath("custom/path.wx", "/anything"))
	})

	t.Run("defaults under .westyx when the dir exists", func(t *testing.T) {
		cwd := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(cwd, ".westyx"), 0o755))
		assert.Equal(t, filepath.Join(cwd, ".westyx", ".wx"), resolveOutputPath("", cwd))
	})

	t.Run("defaults to bare .wx when no .westyx dir", func(t *testing.T) {
		cwd := t.TempDir()
		assert.Equal(t, filepath.Join(cwd, ".wx"), resolveOutputPath("", cwd))
	})
}

func TestParseTTLSeconds(t *testing.T) {
	t.Run("empty yields zero", func(t *testing.T) {
		got, err := parseTTLSeconds("")
		require.NoError(t, err)
		assert.Equal(t, 0, got)
	})

	t.Run("duration string is converted to seconds", func(t *testing.T) {
		got, err := parseTTLSeconds("30m")
		require.NoError(t, err)
		assert.Equal(t, 1800, got)
	})

	t.Run("invalid duration is a usage error", func(t *testing.T) {
		_, err := parseTTLSeconds("garbage")
		assertErrUsageCmd(t, err)
	})
}
