//go:build unix

package runner

import (
	"os"
	"os/signal"
	"syscall"
)

func forwardedSignals() []os.Signal {
	sigs := []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT}
	// Preserve nohup semantics: only forward SIGHUP when the process did not start with it ignored.
	if !signal.Ignored(syscall.SIGHUP) {
		sigs = append(sigs, syscall.SIGHUP)
	}
	return sigs
}
