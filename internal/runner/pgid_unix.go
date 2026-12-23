//go:build unix

package runner

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/term"
)

const pgidWaitDelay = 5 * time.Second

func configureProcessGroup(cmd *exec.Cmd, hasCtx bool) bool {
	// Only isolate into a new process group when stdin is not a real TTY so
	// interactive dev servers (vite, ng serve, next dev) never stall on SIGTTOU/SIGTTIN.
	// Use x/term rather than ModeCharDevice alone because /dev/null is a char device.
	if os.Stdin != nil && term.IsTerminal(int(os.Stdin.Fd())) {
		return false
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if hasCtx {
		cmd.WaitDelay = pgidWaitDelay
		cmd.Cancel = func() error {
			if cmd.Process == nil {
				return os.ErrProcessDone
			}
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
	}
	return true
}

func signalChild(cmd *exec.Cmd, sig os.Signal, usePgid bool) error {
	if cmd.Process == nil {
		return os.ErrProcessDone
	}
	if usePgid {
		sysSig, ok := sig.(syscall.Signal)
		if !ok {
			sysSig = syscall.SIGTERM
		}
		return syscall.Kill(-cmd.Process.Pid, sysSig)
	}
	return cmd.Process.Signal(sig)
}
