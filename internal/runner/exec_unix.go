//go:build !windows

package runner

import (
	"fmt"
	"os/exec"
	"syscall"
)

var execSyscall = func(argv0 string, argv []string, envv []string) error {
	// The `run` feature intentionally replaces the current process with the
	// user's own command, injecting resolved secrets as env. argv0/argv come
	// from the caller's own shell invocation, not from remote or untrusted
	// input, so this is not a code-injection sink.
	return syscall.Exec(argv0, argv, envv) // nosemgrep: go.lang.security.audit.dangerous-syscall-exec.dangerous-syscall-exec
}

// ExecScript merges baseEnv and extraEnv (extraEnv appended - last-write-wins),
// then replaces the current process with command via sh -c.
// On success this function does not return.
func ExecScript(baseEnv []string, extraEnv []string, command string) error {
	sh, err := exec.LookPath("sh")
	if err != nil {
		return fmt.Errorf("runner: could not find sh: %w", err)
	}
	env := make([]string, 0, len(baseEnv)+len(extraEnv))
	env = append(env, baseEnv...)
	env = append(env, extraEnv...)
	return execSyscall(sh, []string{"sh", "-c", command}, env)
}

func shellCommand(command string) *exec.Cmd {
	// The user's own script from .westyx/config, run as they would run it themselves.
	return exec.Command("sh", "-c", command) // nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
}
