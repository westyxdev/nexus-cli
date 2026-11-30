//go:build !windows

package runner

import (
	"strings"
	"testing"
)

func TestExecScript_CallsShWithMinusC(t *testing.T) {
	var gotArgv0 string
	var gotArgv []string

	orig := execSyscall
	execSyscall = func(argv0 string, argv []string, _ []string) error {
		gotArgv0 = argv0
		gotArgv = argv
		return nil
	}
	defer func() { execSyscall = orig }()

	err := ExecScript(nil, nil, "echo hello")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.HasSuffix(gotArgv0, "sh") {
		t.Errorf("argv0 = %q, expected to end with sh", gotArgv0)
	}
	if len(gotArgv) != 3 || gotArgv[0] != "sh" || gotArgv[1] != "-c" || gotArgv[2] != "echo hello" {
		t.Errorf("argv = %v, want [sh -c echo hello]", gotArgv)
	}
}

func TestExecScript_ExtraEnvAppendsAfterBase(t *testing.T) {
	var gotEnv []string

	orig := execSyscall
	execSyscall = func(_ string, _ []string, envv []string) error {
		gotEnv = envv
		return nil
	}
	defer func() { execSyscall = orig }()

	base := []string{"A=1", "B=2"}
	extra := []string{"C=3"}
	_ = ExecScript(base, extra, "cmd")

	if len(gotEnv) != 3 || gotEnv[0] != "A=1" || gotEnv[1] != "B=2" || gotEnv[2] != "C=3" {
		t.Errorf("env = %v, want [A=1 B=2 C=3]", gotEnv)
	}
}

func TestExecScript_NilEnvsProduceEmptyMerge(t *testing.T) {
	var gotEnv []string

	orig := execSyscall
	execSyscall = func(_ string, _ []string, envv []string) error {
		gotEnv = envv
		return nil
	}
	defer func() { execSyscall = orig }()

	_ = ExecScript(nil, nil, "cmd")
	if gotEnv == nil {
		t.Error("expected non-nil env slice")
	}
	if len(gotEnv) != 0 {
		t.Errorf("expected empty env, got %v", gotEnv)
	}
}
