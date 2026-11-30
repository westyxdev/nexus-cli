//go:build !windows

package runner

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/westyxdev/nexus-cli/internal/clierror"
)

func TestRunScript_ExitCodeIsKept(t *testing.T) {
	err := RunScript(nil, nil, "exit 3")
	if clierror.ExitCode(err) != 3 || !clierror.IsSilent(err) {
		t.Fatalf("RunScript = %v (code %d, silent %v), want a silent exit 3", err, clierror.ExitCode(err), clierror.IsSilent(err))
	}
}

func TestRunScript_SuccessIsNil(t *testing.T) {
	if err := RunScript(nil, nil, "true"); err != nil {
		t.Fatalf("RunScript = %v, want nil", err)
	}
}

func TestRunScript_ExtraEnvWins(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	err := RunScript([]string{"A=base", "OUT=" + out}, []string{"A=extra"}, `printf %s "$A" > "$OUT"`)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(out); string(got) != "extra" {
		t.Errorf("A = %q, want extra", got)
	}
}

func TestRunScript_ForwardsSIGTERMToTheChild(t *testing.T) {
	dir := t.TempDir()
	ready, marker := filepath.Join(dir, "ready"), filepath.Join(dir, "marker")
	script := `trap 'touch "$MARKER"; exit 0' TERM; touch "$READY"; while :; do sleep 0.05; done`
	done := make(chan error, 1)
	go func() { done <- RunScript([]string{"READY=" + ready, "MARKER=" + marker}, nil, script) }()

	waitFor(t, ready)
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunScript = %v, want nil (the child trapped TERM and exited 0)", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the child did not exit after SIGTERM")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("the child never saw SIGTERM")
	}
}

func TestRunScript_ChildKilledBySignalExits128PlusN(t *testing.T) {
	err := RunScript(nil, nil, "kill -KILL $$")
	if code := clierror.ExitCode(err); code != 128+int(syscall.SIGKILL) {
		t.Fatalf("exit code = %d, want %d", code, 128+int(syscall.SIGKILL))
	}
}

func waitFor(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never appeared", path)
}
