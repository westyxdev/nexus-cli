// Package conflict resolves dev push conflict policy into a concrete action.
//
// Resolve is called after an optimistic Create returns 409 Conflict. It maps
// the per-resource policy plus global flags onto an Action describing what to
// do next (Update, Prompt, or one of the Skip variants).
package conflict

// Policy is the per-resource on_conflict value declared in a .wx file
// (or inherited from the defaults block).
type Policy string

const (
	Keep      Policy = "keep"
	Overwrite Policy = "overwrite"
	Ask       Policy = "ask"
)

// Flags carries the global --overwrite / --ask state. Ask is expected to be
// false in non-interactive mode - the caller normalises it before Resolve.
type Flags struct {
	Overwrite bool
	Ask       bool
}

// Action is the decision Resolve returns. The {Overwrite: true, Ask: true}
// input combination is rejected upstream as mutually exclusive, so it is
// not a reachable case.
type Action int

const (
	// Update means PATCH the existing value.
	Update Action = iota
	// Prompt means ask the user interactively before deciding.
	Prompt
	// SkipKept means leave the existing value alone per on_conflict = "keep".
	SkipKept
	// SkipAskHint means leave the existing value alone per on_conflict = "ask"
	// without the --ask flag - the caller should print a hint.
	SkipAskHint
	// SkipDeclined is returned by the caller (not by Resolve) after a Prompt
	// answer of "no", so the downstream switch handles all skips uniformly.
	SkipDeclined
)

// IsValidPolicy reports whether s is one of the three policy values
// defined by the spec ("keep", "overwrite", "ask").
func IsValidPolicy(s string) bool {
	return s == string(Keep) || s == string(Overwrite) || s == string(Ask)
}

// EffectivePolicy resolves the per-resource on_conflict value against the
// defaults block, falling back to Keep when neither is set. Caller passes the
// raw strings from wxfile.Resource.OnConflict and wxfile.Defaults.OnConflict.
func EffectivePolicy(resource, defaults string) Policy {
	if resource != "" {
		return Policy(resource)
	}
	if defaults != "" {
		return Policy(defaults)
	}
	return Keep
}

// Resolve maps a policy + flags pair onto an Action.
func Resolve(policy Policy, flags Flags) Action {
	if flags.Overwrite || policy == Overwrite {
		return Update
	}
	if flags.Ask {
		return Prompt
	}
	if policy == Ask {
		return SkipAskHint
	}
	return SkipKept
}
