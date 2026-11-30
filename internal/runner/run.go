package runner

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/westyxdev/nexus-cli/internal/clierror"
)

// RunScript starts command via the shell as a child, forwards SIGINT/SIGTERM to it, and waits.
// A non-zero exit is returned as clierror.ChildExit with the child's code; a child killed by
// signal n exits 128+n.
func RunScript(baseEnv, extraEnv []string, command string) error {
	cmd := shellCommand(command)
	cmd.Env = make([]string, 0, len(baseEnv)+len(extraEnv))
	cmd.Env = append(append(cmd.Env, baseEnv...), extraEnv...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr

	// Registered before Start, so a signal arriving in between is forwarded, not fatal to us.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	if err := cmd.Start(); err != nil {
		return err
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	for {
		select {
		case sig := <-sigCh:
			_ = cmd.Process.Signal(sig)
		case err := <-waited:
			return childResult(err)
		}
	}
}

func childResult(err error) error {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return err
	}
	if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return clierror.ChildExit(128 + int(status.Signal()))
	}
	return clierror.ChildExit(exitErr.ExitCode())
}
