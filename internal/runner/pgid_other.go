//go:build !unix

package runner

import (
	"os"
	"os/exec"
)

func configureProcessGroup(_ *exec.Cmd, _ bool) bool {
	return false
}

func signalChild(cmd *exec.Cmd, sig os.Signal, _ bool) error {
	if cmd.Process == nil {
		return os.ErrProcessDone
	}
	return cmd.Process.Signal(sig)
}
