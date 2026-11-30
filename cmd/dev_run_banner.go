package cmd

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/westyxdev/nexus-cli/internal/envbuild"
	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

// devRunBannerInfo is what dev run tells the developer before the process's own
// output. It carries no value or token; variable names are shown only with --verbose.
type devRunBannerInfo struct {
	Script, Command string
	Override        bool
	Tenant, Project string
	Environment     string
	Target          devRunTarget
	Vars            []devRunVar
	Verbose         bool
	Cached          bool
	Browser         bool // a session broker serves /__westyx to the dev server
}

// devRunVar is one injected variable, without its value.
type devRunVar struct {
	Kind wxfile.ResourceType
	Name string
}

// devRunKinds is the order variables are counted and listed in.
var devRunKinds = []wxfile.ResourceType{wxfile.Secret, wxfile.Config, wxfile.Flag}

// devRunVars lists the injected variables by kind, then name.
func devRunVars(resources []wxfile.Resource) []devRunVar {
	vars := make([]devRunVar, 0, len(resources))
	for _, r := range resources {
		vars = append(vars, devRunVar{Kind: r.Kind, Name: envbuild.Name(r.Key)})
	}
	slices.SortFunc(vars, func(a, b devRunVar) int {
		return cmp.Or(
			cmp.Compare(slices.Index(devRunKinds, a.Kind), slices.Index(devRunKinds, b.Kind)),
			cmp.Compare(a.Name, b.Name))
	})
	return vars
}

// devRunBanner writes what dev run is about to start. It goes to stderr: stdout
// belongs to the child, which may be piped.
func devRunBanner(w io.Writer, b devRunBannerInfo, now time.Time) {
	command := b.Command
	if b.Override {
		command += " (override)"
	}
	if b.Script == "" {
		fmt.Fprintf(w, "westyx dev run: %s\n", command)
	} else {
		fmt.Fprintf(w, "westyx dev run - script %q: %s\n", b.Script, command)
	}
	devRunBannerLine(w, "project", fmt.Sprintf("%s (tenant %s) - environment %s",
		b.Project, b.Tenant, cmp.Or(b.Environment, "default")))

	if b.Target.Endpoint == "" {
		devRunBannerLine(w, "service", "none - no endpoint exported")
	} else {
		service := b.Target.Name + " -> " + b.Target.Endpoint
		if b.Target.FromCredential {
			service += " (from your Developer WIF credential)"
		}
		devRunBannerLine(w, "service", service)
		if len(b.Target.Unreached) > 0 {
			devRunBannerLine(w, "auth", fmt.Sprintf("Developer WIF session - does not reach environment %q", b.Target.Env))
		} else {
			devRunBannerLine(w, "auth", "Developer WIF session, valid until "+devRunBannerTime(b.Target.ExpiresAt, now))
		}
	}
	if b.Browser {
		devRunBannerLine(w, "browser", "/__westyx -> session broker ("+devBrokerEnv+")")
	}

	source := "from Nexus (live)"
	if b.Cached {
		source = "from .wx cache (Nexus unreachable)"
	}
	devRunBannerLine(w, "values", plural(len(b.Vars), "variable")+" "+source+devRunKindCounts(b.Vars))

	if b.Verbose {
		label := "loaded"
		for _, v := range b.Vars {
			devRunBannerLine(w, label, fmt.Sprintf("%-7s %s", v.Kind, v.Name))
			label = ""
		}
	}
}

// devRunKindCounts renders " - 2 secrets, 1 config", or "" when nothing was loaded.
func devRunKindCounts(vars []devRunVar) string {
	var parts []string
	for _, kind := range devRunKinds {
		n := 0
		for _, v := range vars {
			if v.Kind == kind {
				n++
			}
		}
		if n > 0 {
			parts = append(parts, plural(n, string(kind)))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " - " + strings.Join(parts, ", ")
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func devRunBannerLine(w io.Writer, label, text string) {
	fmt.Fprintf(w, "  %-12s %s\n", label, text)
}

// devRunBannerTime shows the clock time, with the date only when it is not today.
func devRunBannerTime(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}
