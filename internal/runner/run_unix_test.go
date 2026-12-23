//go:build !windows

package runner

import (
	"context"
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

func TestRunArgs_PreservesSpacesQuotesParensAndMetacharacters(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	tricky := "console.log('EP=' + process.env.WESTYX_SERVICE_ENDPOINT) $(echo injected)"
	// Pass sh with a fixed script that writes $1 and $WESTYX_SERVICE_ENDPOINT to $2.
	// If RunArgs joined argv into sh -c, the quotes/parens in tricky would fail with a shell syntax error.
	argv := []string{
		"sh", "-c", `printf '%s|%s' "$1" "$WESTYX_SERVICE_ENDPOINT" > "$2"`, "_",
		tricky, out,
	}
	err := RunArgs(
		context.Background(),
		[]string{"WESTYX_SERVICE_ENDPOINT=from-base"},
		[]string{"WESTYX_SERVICE_ENDPOINT=https://arcade.westyx.dev"},
		argv,
	)
	if err != nil {
		t.Fatalf("RunArgs failed: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	want := tricky + "|https://arcade.westyx.dev"
	if string(got) != want {
		t.Errorf("got %q, want %q", string(got), want)
	}
}

func TestRunArgs_EmptyArgvReturnsUsageError(t *testing.T) {
	err := RunArgs(context.Background(), nil, nil, nil)
	if clierror.ExitCode(err) != 2 {
		t.Fatalf("exit code = %d, want 2 (err=%v)", clierror.ExitCode(err), err)
	}
}

func TestRunArgs_ExitCodeIsKept(t *testing.T) {
	err := RunArgs(context.Background(), nil, nil, []string{"sh", "-c", "exit 7"})
	if clierror.ExitCode(err) != 7 || !clierror.IsSilent(err) {
		t.Fatalf("RunArgs = %v (code %d, silent %v), want silent exit 7", err, clierror.ExitCode(err), clierror.IsSilent(err))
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

func TestRunArgs_CancelSignalsProcessGroupAndKillsGrandchild(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "grandchild.pid")
	readyFile := filepath.Join(dir, "ready")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunArgs(ctx, nil, []string{"PIDFILE=" + pidFile, "READY=" + readyFile}, []string{
			"sh", "-c", `sleep 60 & echo $! > "$PIDFILE"; touch "$READY"; wait`,
		})
	}()

	waitFor(t, readyFile)
	pidBytes, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	var gpid int
	if err := parsePID(string(pidBytes), &gpid); err != nil {
		t.Fatalf("parse grandchild pid %q: %v", string(pidBytes), err)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunArgs did not return after ctx cancel")
	}

	// Grandchild must be terminated because the entire process group received SIGTERM.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(gpid, 0); err != nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = syscall.Kill(gpid, syscall.SIGKILL)
	t.Fatalf("grandchild pid %d survived process-group cancellation", gpid)
}

func parsePID(raw string, out *int) error {
	var n int
	for _, b := range raw {
		if b >= '0' && b <= '9' {
			n = n*10 + int(b-'0')
		} else if n > 0 {
			break
		}
	}
	if n <= 0 {
		return os.ErrInvalid
	}
	*out = n
	return nil
}
