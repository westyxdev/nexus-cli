package clierror

import (
	"errors"
	"strings"
)

// CLIError carries the process exit code alongside the message. Reason is the
// server's machine-readable cause when it named one, which --format json
// exposes so a script can branch on it.
type CLIError struct {
	Code   int
	Msg    string
	Reason string
	// ShowUsage is true only when the invocation itself was malformed, which
	// is the one case the usage block answers.
	ShowUsage bool
	// Silent errors print nothing: a supervised child already reported its own failure.
	Silent bool
}

func (e *CLIError) Error() string { return e.Msg }

// ErrUsage is a refusal the command reached after parsing its arguments
// successfully - an unresolvable name, a missing prerequisite, a value the
// command rejects. Exit 2, and no usage block: the invocation was well formed,
// so repeating the flag list answers nothing.
func ErrUsage(msg string) error { return &CLIError{Code: 2, Msg: msg} }

// ErrInvocation is a malformed invocation - an unparseable flag, a wrong
// argument count. Exit 2 with the usage block, which is what the caller needs.
func ErrInvocation(msg string) error { return &CLIError{Code: 2, Msg: msg, ShowUsage: true} }
func ErrAuth(msg string) error       { return &CLIError{Code: 3, Msg: msg} }
func ErrPartial(msg string) error    { return &CLIError{Code: 4, Msg: msg} }

// AuthReason is ErrAuth with the server's machine code attached.
func AuthReason(reason, msg string) error { return &CLIError{Code: 3, Msg: msg, Reason: reason} }

// FailedReason is a general failure (exit 1) with the server's machine code.
func FailedReason(reason, msg string) error { return &CLIError{Code: 1, Msg: msg, Reason: reason} }

// ChildExit is a supervised child's non-zero exit, passed through as the CLI's own.
func ChildExit(code int) error { return &CLIError{Code: code, Silent: true} }

// IsSilent reports whether err must not be printed.
func IsSilent(err error) bool {
	var cliErr *CLIError
	return errors.As(err, &cliErr) && cliErr.Silent
}

// ExitCode maps an error to the process exit status: a CLIError's own code,
// 2 for a cobra-generated usage error, 1 otherwise.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		return cliErr.Code
	}
	if isCobraUsage(err.Error()) {
		return 2
	}
	return 1
}

// ShouldShowUsage reports whether the usage block is the answer to err: a
// malformed invocation, whether cobra reported it or ErrInvocation wrapped it.
func ShouldShowUsage(err error) bool {
	if err == nil {
		return false
	}
	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		return cliErr.ShowUsage
	}
	return isCobraUsage(err.Error())
}

// Reason returns the server's machine code carried on err, or "".
func Reason(err error) string {
	var cliErr *CLIError
	if errors.As(err, &cliErr) {
		return cliErr.Reason
	}
	return ""
}

// isCobraUsage recognises the usage errors cobra reports before a command's
// RunE runs, which therefore never pass through ErrUsage.
func isCobraUsage(msg string) bool {
	for _, prefix := range []string{
		"unknown command",
		"unknown flag",
		"unknown shorthand flag",
		"flag needs an argument",
		`required flag(s) "`,
	} {
		if strings.HasPrefix(msg, prefix) {
			return true
		}
	}
	return false
}
