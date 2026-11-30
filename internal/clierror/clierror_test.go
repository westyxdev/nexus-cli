package clierror_test

import (
	"errors"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/clierror"
)

func TestErrAuth_HasCode3(t *testing.T) {
	err := clierror.ErrAuth("session expired")

	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) {
		t.Fatal("expected *CLIError")
	}
	if cliErr.Code != 3 {
		t.Errorf("code = %d, want 3", cliErr.Code)
	}
	if cliErr.Error() != "session expired" {
		t.Errorf("message = %q, want %q", cliErr.Error(), "session expired")
	}
}

func TestErrUsage_HasCode2(t *testing.T) {
	err := clierror.ErrUsage("bad flag value")

	var cliErr *clierror.CLIError
	if !errors.As(err, &cliErr) {
		t.Fatal("expected *CLIError, got something else")
	}
	if cliErr.Code != 2 {
		t.Errorf("code = %d, want 2", cliErr.Code)
	}
	if cliErr.Error() != "bad flag value" {
		t.Errorf("message = %q, want %q", cliErr.Error(), "bad flag value")
	}
}

func TestChildExit(t *testing.T) {
	err := clierror.ChildExit(7)
	if clierror.ExitCode(err) != 7 || !clierror.IsSilent(err) {
		t.Fatalf("ChildExit(7): code %d, silent %v", clierror.ExitCode(err), clierror.IsSilent(err))
	}
	if clierror.IsSilent(clierror.ErrUsage("x")) || clierror.IsSilent(nil) {
		t.Error("only a child exit is silent")
	}
}
