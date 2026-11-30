package cmd

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/westyxdev/nexus-cli/internal/termx"
)

const bannerArt = `    ██╗    ██╗███████╗███████╗████████╗██╗   ██╗██╗  ██╗
    ██║    ██║██╔════╝██╔════╝╚══██╔══╝╚██╗ ██╔╝╚██╗██╔╝
    ██║ █╗ ██║█████╗  ███████╗   ██║    ╚████╔╝  ╚███╔╝
    ██║███╗██║██╔══╝  ╚════██║   ██║     ╚██╔╝   ██╔██╗
    ╚███╔███╔╝███████╗███████║   ██║      ██║   ██╔╝ ██╗
     ╚══╝╚══╝ ╚══════╝╚══════╝   ╚═╝      ╚═╝   ╚═╝  ╚═╝`

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the westyx version",
	RunE: func(cmd *cobra.Command, args []string) error {
		short, _ := cmd.Flags().GetBool("short")
		noBanner, _ := cmd.Flags().GetBool("no-banner")
		isTTY := termx.IsTerminal(os.Stdout) && !short && !noBanner
		return RunVersion(cmd.OutOrStdout(), isTTY, rootCmd.Version)
	},
}

func init() {
	versionCmd.Flags().Bool("short", false, "Print version without banner")
	versionCmd.Flags().Bool("no-banner", false, "Print version without banner (alias for --short)")
	rootCmd.AddCommand(versionCmd)
}

// plainVersionLine returns the one-liner used for non-TTY output and --version.
func plainVersionLine(version string) string {
	return fmt.Sprintf("westyx %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
}

// RunVersion writes the version output to out. When isTerminal is true it
// renders the styled banner; otherwise it writes a single plain line.
func RunVersion(out io.Writer, isTerminal bool, version string) error {
	if !isTerminal {
		fmt.Fprint(out, plainVersionLine(version))
		return nil
	}

	cyan := color.New(color.FgCyan)
	boldWhite := color.New(color.FgWhite, color.Bold)
	dimGrey := color.New(color.Faint)

	for _, line := range strings.Split(bannerArt, "\n") {
		fmt.Fprintln(out, cyan.Sprint(line))
	}

	vPrefix := version
	if !strings.HasPrefix(version, "v") {
		vPrefix = "v" + version
	}
	fmt.Fprintf(out, "      %s  %s  ·  %s/%s\n",
		boldWhite.Sprint("Westyx CLI"),
		boldWhite.Sprint(vPrefix),
		boldWhite.Sprint(runtime.GOOS),
		boldWhite.Sprint(runtime.GOARCH),
	)
	fmt.Fprintf(out, "      %s  ·  %s\n",
		dimGrey.Sprint("Secrets, configs, flags. One platform."),
		dimGrey.Sprint("westyx.dev"),
	)
	return nil
}
