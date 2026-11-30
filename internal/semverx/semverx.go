package semverx

import "golang.org/x/mod/semver"

// Normalize returns the version string with a leading "v".
// Returns "" if the version is unparseable (including "dev").
func Normalize(v string) string {
	if v == "" {
		return ""
	}
	if v[0] != 'v' {
		v = "v" + v
	}
	if !semver.IsValid(v) {
		return ""
	}
	return v
}

// IsKnown reports whether v is a parseable, non-dev semver string.
func IsKnown(v string) bool {
	return Normalize(v) != ""
}

// Compare compares two version strings semantically. Both inputs are
// normalized before comparison. Returns -1, 0, or +1. Returns 0 if either
// input is invalid.
func Compare(a, b string) int {
	na := Normalize(a)
	nb := Normalize(b)
	if na == "" || nb == "" {
		return 0
	}
	return semver.Compare(na, nb)
}
