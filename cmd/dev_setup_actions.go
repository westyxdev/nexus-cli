package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/westyxdev/nexus-cli/internal/termx"
)

// setupAction is a step dev setup could not take safely itself, printed at the end for the person.
type setupAction struct {
	Title string   `json:"title"`          // one line, e.g. "Add the Westyx dev proxy to vite.config.ts"
	File  string   `json:"file,omitempty"` // path to edit, "" when not a file edit
	Lines []string `json:"lines,omitempty"`
	Why   string   `json:"why"` // one sentence
}

const setupActionsHeader = "!!! IMPORTANT - finish setup by hand"

// printSetupActions writes nothing when there are no actions; colour only marks the header.
func printSetupActions(w io.Writer, colour bool, actions []setupAction) {
	if len(actions) == 0 {
		return
	}
	header := setupActionsHeader
	if colour {
		header = "\x1b[1;33m" + header + "\x1b[0m"
	}
	fmt.Fprintf(w, "\n%s\n", header)
	for i, a := range actions {
		fmt.Fprintf(w, "\n%d. %s\n", i+1, a.Title)
		if a.Why != "" {
			fmt.Fprintf(w, "   %s\n", a.Why)
		}
		if a.File != "" {
			fmt.Fprintf(w, "   In %s:\n", a.File)
		}
		for _, line := range a.Lines {
			fmt.Fprintf(w, "     %s\n", line)
		}
	}
}

func writeSetupActionsJSON(w io.Writer, actions []setupAction) error {
	if actions == nil {
		actions = []setupAction{}
	}
	return json.NewEncoder(w).Encode(struct {
		Actions []setupAction `json:"actions"`
	}{actions})
}

// reportSetupActions prints the actions in the invocation's output format.
func reportSetupActions(env *Env, actions []setupAction) {
	if env.Format == "json" {
		_ = writeSetupActionsJSON(env.Out, actions)
		return
	}
	f, ok := env.Out.(*os.File)
	printSetupActions(env.Out, ok && termx.IsTerminal(f), actions)
}
