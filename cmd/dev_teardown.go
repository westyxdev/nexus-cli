package cmd

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/clierror"
	"github.com/westyxdev/nexus-cli/internal/devcreds"
)

var devTeardownCmd = &cobra.Command{
	Use:   "teardown",
	Short: "Remove Developer WIF credentials",
	RunE: func(cmd *cobra.Command, args []string) error {
		service, _ := cmd.Flags().GetString("service")
		all, _ := cmd.Flags().GetBool("all")
		yes, _ := cmd.Flags().GetBool("yes")

		env, err := newEnv(cmd)
		if err != nil {
			return err
		}
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dir := base + "/westyx"
		return RunDevTeardown(cmd.Context(), env, dir, service, all, yes, nil)
	},
}

func init() {
	devTeardownCmd.Flags().String("service", "", "Remove credentials for one service")
	devTeardownCmd.Flags().Bool("all", false, "Remove all Developer WIF credentials")
	devTeardownCmd.Flags().BoolP("yes", "y", false, "Skip confirmation prompt")
	devCmd.AddCommand(devTeardownCmd)
}

// RunDevTeardown is the testable entry point for westyx dev teardown.
// promptReader is injected for testing; nil means use env.In.
func RunDevTeardown(_ context.Context, env *Env, credsDir string, service string, all bool, yes bool, _ interface{}) error {
	if service != "" && all {
		return clierror.ErrUsage("--service and --all are mutually exclusive")
	}
	if service == "" && !all {
		return clierror.ErrUsage("requires --service=<name|id> or --all")
	}

	entries, err := devcreds.Load(credsDir)
	if err != nil {
		return err
	}
	if entries == nil {
		entries = []devcreds.Entry{}
	}

	if service != "" {
		return teardownService(env, credsDir, entries, service)
	}
	return teardownAll(env, credsDir, entries, yes)
}

func teardownService(env *Env, credsDir string, entries []devcreds.Entry, service string) error {
	before := len(entries)
	entries = devcreds.RemoveByServiceInProfile(entries, service, env.Profile)
	if len(entries) == before {
		fmt.Fprintf(env.Out, "No Developer WIF credentials found for service %q - nothing to remove.\n", service)
		return nil
	}
	if err := devcreds.Save(credsDir, entries); err != nil {
		return err
	}
	fmt.Fprintf(env.Out, "✓ Removed Developer WIF credentials for %q.\n", service)
	return nil
}

func teardownAll(env *Env, credsDir string, entries []devcreds.Entry, yes bool) error {
	profile := devcreds.EffectiveProfile(env.Profile)
	profileEntries := devcreds.FilterByProfile(entries, profile)
	if len(profileEntries) == 0 {
		fmt.Fprintf(env.Out, "No Developer WIF credentials found for profile %q - nothing to remove.\n", profile)
		return nil
	}
	proceed, gerr := Gate(env.In, env.Out, GateOpts{
		Yes:         yes,
		Default:     false,
		Prompt:      fmt.Sprintf("⚠ This will remove %d Developer WIF credential entries for profile %q. Continue?", len(profileEntries), profile),
		NoTTYReason: fmt.Sprintf("%s exists. Refusing to remove profile %q credentials without --yes.", devcreds.Path(credsDir), profile),
	})
	if gerr != nil {
		return gerr
	}
	if !proceed {
		return nil
	}
	remaining := devcreds.RemoveByProfile(entries, profile)
	if err := devcreds.Save(credsDir, remaining); err != nil {
		return err
	}
	fmt.Fprintf(env.Out, "✓ Developer WIF credentials removed for profile %q.\n", profile)
	return nil
}
