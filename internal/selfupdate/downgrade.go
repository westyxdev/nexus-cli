package selfupdate

import "github.com/westyxdev/nexus-cli/internal/semverx"

// Form indicates how the target version was specified on the command line.
type Form int

const (
	FormChannel    Form = iota // --channel only, no --version
	FormExact                  // --version vX.Y.Z (three-part, exact)
	FormMajorMinor             // --version vX.Y (two-part, fuzzy)
)

// Decision is the result of ClassifyUpgrade.
type Decision int

const (
	DecisionProceed         Decision = iota // install the target
	DecisionDowngradePrompt                 // exact version older than running; ask user
	DecisionChannelEdge                     // channel-alone latest is older than running
	DecisionAlreadyUpToDate                 // target == running or major-minor behind
)

// ClassifyUpgrade returns the upgrade decision for the given running version,
// resolved target version, and the form the target was specified in.
//
// running is the currently installed version (may be "dev" or otherwise unparseable).
// target is the version string from the fetched manifest (no "v" prefix expected by semverx).
func ClassifyUpgrade(running, target string, form Form) Decision {
	// semverx.Compare returns 0 when either input is unparseable, so guard first.
	if !semverx.IsKnown(running) || !semverx.IsKnown(target) {
		return DecisionProceed
	}
	cmp := semverx.Compare(running, target)
	if cmp < 0 {
		return DecisionProceed
	}
	if cmp == 0 {
		return DecisionAlreadyUpToDate
	}
	// running > target
	switch form {
	case FormExact:
		return DecisionDowngradePrompt
	case FormChannel:
		return DecisionChannelEdge
	default: // FormMajorMinor
		return DecisionAlreadyUpToDate
	}
}

// VersionForm derives the Form from the --version flag value.
func VersionForm(version string) Form {
	v := version
	if len(v) > 0 && v[0] == 'v' {
		v = v[1:]
	}
	if v == "" {
		return FormChannel
	}
	dots := 0
	for _, c := range v {
		if c == '.' {
			dots++
		}
	}
	if dots >= 2 {
		return FormExact
	}
	return FormMajorMinor
}
