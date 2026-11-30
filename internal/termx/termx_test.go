package termx_test

import (
	"os"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/termx"
)

func TestIsTerminal_RegularFileReturnsFalse(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "termx-test-*")
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}
	defer f.Close() //nolint:errcheck

	if termx.IsTerminal(f) {
		t.Error("IsTerminal(regular file) = true, want false")
	}
}

func TestIsTerminal_NilReturnsFalse(t *testing.T) {
	if termx.IsTerminal(nil) {
		t.Error("IsTerminal(nil) = true, want false")
	}
}
