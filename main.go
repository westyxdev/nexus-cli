package main

import (
	"os"

	"github.com/westyxdev/nexus-cli/cmd"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

var version = "dev"

func main() {
	// On Windows, a completed self-upgrade leaves a .old copy of the old binary.
	// Remove it unconditionally at startup; errors are intentionally ignored.
	if exe, err := os.Executable(); err == nil {
		os.Remove(exe + ".old") //nolint:errcheck
	}

	if err := cmd.Execute(version); err != nil {
		os.Exit(clierror.ExitCode(err))
	}
}
