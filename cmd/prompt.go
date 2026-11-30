package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/westyxdev/nexus-cli/internal/clierror"
)

// confirm writes msg + " [y/N] " to out, reads one word from in, and
// returns true only when the answer is "y" (case-insensitive).
func confirm(msg string, in io.Reader, out io.Writer) bool {
	fmt.Fprintf(out, "%s [y/N] ", msg)
	var answer string
	fmt.Fscan(in, &answer) //nolint:errcheck
	return strings.EqualFold(answer, "y")
}

// GateOpts configures a destructive-action gate.
type GateOpts struct {
	Yes         bool   // the --yes / --force flag value
	Default     bool   // default answer; true = Y/n, false = y/N
	Prompt      string // the question to ask
	NoTTYReason string // body for ErrUsage when in is nil and Yes is false
}

// Gate decides whether to proceed past a destructive-action prompt.
// Yes=true returns (true, nil) without touching I/O. Non-interactive
// (in == nil) without Yes returns (false, ErrUsage with NoTTYReason).
// Otherwise asks the user; on decline, writes "cancelled" to out.
func Gate(in io.Reader, out io.Writer, opts GateOpts) (bool, error) {
	if opts.Yes {
		return true, nil
	}
	if in == nil {
		return false, clierror.ErrUsage(opts.NoTTYReason)
	}
	suffix := "[y/N]"
	if opts.Default {
		suffix = "[Y/n]"
	}
	fmt.Fprintf(out, "%s %s ", opts.Prompt, suffix)
	var answer string
	fmt.Fscan(in, &answer) //nolint:errcheck
	answer = strings.ToLower(answer)
	proceed := opts.Default
	switch answer {
	case "y", "yes":
		proceed = true
	case "n", "no":
		proceed = false
	}
	if !proceed {
		fmt.Fprintln(out, "cancelled")
	}
	return proceed, nil
}
