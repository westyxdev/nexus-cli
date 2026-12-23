package runner

import (
	"context"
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
	return runCmd(shellCommand(command), baseEnv, extraEnv, false)
}

// RunArgs starts argv[0] with argv[1:] directly via exec.CommandContext without
// invoking a shell, preserving exact argument boundaries and forwarding SIGINT/SIGTERM.
func RunArgs(ctx context.Context, baseEnv, extraEnv, argv []string) error {
	if len(argv) == 0 || argv[0] == "" {
		return clierror.ErrUsage("missing command to execute")
	}
	// The caller's own command after `--`, executed directly without sh -c.
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) // nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	return runCmd(cmd, baseEnv, extraEnv, true)
}

func runCmd(cmd *exec.Cmd, baseEnv, extraEnv []string, hasCtx bool) error {
	cmd.Env = make([]string, 0, len(baseEnv)+len(extraEnv))
	cmd.Env = append(append(cmd.Env, baseEnv...), extraEnv...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	usePgid := configureProcessGroup(cmd, hasCtx)

	// Registered before Start, so a signal arriving in between is forwarded, not fatal to us.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, forwardedSignals()...)
	defer signal.Stop(sigCh)

	if err := cmd.Start(); err != nil {
		return err
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	for {
		select {
		case sig := <-sigCh:
			_ = signalChild(cmd, sig, usePgid)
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
