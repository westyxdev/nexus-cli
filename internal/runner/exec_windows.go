//go:build windows

package runner

import "os/exec"

// ExecScript runs command via cmd /c as a supervised child: Windows has no exec that replaces
// the process.
func ExecScript(baseEnv []string, extraEnv []string, command string) error {
	return RunScript(baseEnv, extraEnv, command)
}

func shellCommand(command string) *exec.Cmd {
	// The user's own script from .westyx/config, run as they would run it themselves.
	return exec.Command("cmd", "/c", command) // nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
}
