package main

import (
	"errors"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/clierror"
)

// The cobra usage-string predicate now lives in clierror, because the same
// judgement decides both the exit code and whether usage is printed.
func TestExitCodeTreatsCobraUsageErrorsAs2(t *testing.T) {
	cases := []struct {
		msg  string
		want bool
	}{
		{`unknown command "frobnicate" for "westyx"`, true},
		{`unknown flag: --bogus`, true},
		{`unknown shorthand flag: 'z' in -z`, true},
		{`flag needs an argument: --service`, true},
		{`required flag(s) "service" not set`, true},
		{`required flag(s) "env", "name" not set`, true},
		{`some unrelated server error`, false},
	}
	for _, c := range cases {
		want := 1
		if c.want {
			want = 2
		}
		if got := clierror.ExitCode(errors.New(c.msg)); got != want {
			t.Errorf("ExitCode(%q) = %d, want %d", c.msg, got, want)
		}
	}
}
