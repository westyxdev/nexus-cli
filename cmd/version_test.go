package cmd

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// runVersionArgs sets cobra output/args, runs Execute, resets state, returns stdout string.
func runVersionArgs(t *testing.T, version string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&bytes.Buffer{})
	rootCmd.SetArgs(args)
	rootCmd.Version = version
	rootCmd.SetVersionTemplate(plainVersionLine(version))
	_ = rootCmd.Execute()
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		_ = versionCmd.Flags().Lookup("short").Value.Set("false")
		_ = versionCmd.Flags().Lookup("no-banner").Value.Set("false")
	})
	return out.String()
}

func TestRunVersion_NonTTYPrintsPlainLine(t *testing.T) {
	var out bytes.Buffer
	if err := RunVersion(&out, false, "0.6.0"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := fmt.Sprintf("westyx 0.6.0 %s/%s\n", runtime.GOOS, runtime.GOARCH)
	if got := out.String(); got != want {
		t.Errorf("RunVersion non-TTY:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestRunVersion_NoParens(t *testing.T) {
	var out bytes.Buffer
	_ = RunVersion(&out, false, "0.6.0")
	if strings.Contains(out.String(), "(") || strings.Contains(out.String(), ")") {
		t.Errorf("plain output should not contain parens: %q", out.String())
	}
}

func TestRunVersion_TTYPrintsBannerContainingVersion(t *testing.T) {
	var out bytes.Buffer
	if err := RunVersion(&out, true, "0.6.0"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "0.6.0") {
		t.Errorf("banner missing version: %q", got)
	}
	if !strings.Contains(got, runtime.GOOS+"/"+runtime.GOARCH) {
		t.Errorf("banner missing os/arch: %q", got)
	}
	if !strings.Contains(got, "Secrets, configs, flags. One platform.") {
		t.Errorf("banner missing tagline: %q", got)
	}
}

func TestVersionCmd_ShortFlagPrintsPlain(t *testing.T) {
	got := runVersionArgs(t, "0.6.0", "version", "--short")
	want := fmt.Sprintf("westyx 0.6.0 %s/%s\n", runtime.GOOS, runtime.GOARCH)
	if got != want {
		t.Errorf("--short:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestVersionCmd_NoBannerFlagPrintsPlain(t *testing.T) {
	got := runVersionArgs(t, "0.6.0", "version", "--no-banner")
	want := fmt.Sprintf("westyx 0.6.0 %s/%s\n", runtime.GOOS, runtime.GOARCH)
	if got != want {
		t.Errorf("--no-banner:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestVersionFlag_PrintsPlainLine(t *testing.T) {
	got := runVersionArgs(t, "0.6.0", "--version")
	want := fmt.Sprintf("westyx 0.6.0 %s/%s\n", runtime.GOOS, runtime.GOARCH)
	if got != want {
		t.Errorf("--version:\ngot:  %q\nwant: %q", got, want)
	}
}
