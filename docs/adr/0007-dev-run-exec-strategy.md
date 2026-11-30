# ADR-0007: `dev run` exec strategy — `syscall.Exec` on Unix, subprocess on Windows

`westyx dev run` must replace itself with the user's process so that signals (Ctrl-C, SIGTERM) hit the child directly and `westyx` does not appear in the process tree during the run. On Unix this is `syscall.Exec` + `sh -c <command>`. On Windows `syscall.Exec` is not available in the same form; a subprocess (`os/exec.Command` + `cmd /c <command>`) with a signal-forwarding loop is used instead.

The split is encoded in two build-tagged files:

- `internal/runner/exec_unix.go` (`//go:build !windows`) — `syscall.Exec`
- `internal/runner/exec_windows.go` (`//go:build windows`) — `os/exec.Command`

Both expose the same signature: `func ExecScript(env []string, command string) error`.

**Alternatives considered:** `os/exec.Command` on all platforms (simpler, but leaves `westyx` in the process tree and requires manual signal forwarding). Rejected because the Unix path is strictly better on the primary dev platforms (Linux, macOS) and Windows support ships as a thin shim rather than degrading the common case.
