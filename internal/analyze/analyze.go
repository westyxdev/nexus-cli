// Package analyze classifies .env entries and groups them by service prefix.
package analyze

import (
	"slices"
	"strings"

	"github.com/westyxdev/nexus-cli/internal/dotenv"
)

// ResourceType is the classification of a .env entry.
type ResourceType string

const (
	TypeSecret ResourceType = "secret"
	TypeConfig ResourceType = "config"
	TypeFlag   ResourceType = "flag"
)

// ServiceGroup is a named group of entries sharing the same prefix.
type ServiceGroup struct {
	Name    string
	Entries []dotenv.Entry
}

var secretKeywords = []string{
	"password", "passwd", "pwd", "pw",
	"secret", "token", "api_key", "apikey",
	"private_key", "credential", "auth", "signing",
}

// Classify applies the 5-priority classification chain to a single .env entry.
func Classify(key, value string) ResourceType {
	// Priority 1: boolean value → flag.
	lower := strings.ToLower(value)
	if lower == "true" || lower == "false" {
		return TypeFlag
	}

	// Priority 2: secret keyword match (word-boundary on _ and -).
	if classifyMatchesSecretKeyword(key) {
		return TypeSecret
	}

	// Priority 2b: a value that is a known credential format, whatever the key
	// is called.
	if classifyHasCredentialPrefix(value) {
		return TypeSecret
	}

	// Priority 3: embedded credential URL pattern.
	if classifyHasEmbeddedCredentialURL(value) {
		return TypeSecret
	}

	// Priority 4: credential query string.
	if classifyHasCredentialQueryString(value) {
		return TypeSecret
	}

	// Priority 5: default → config.
	return TypeConfig
}

// classifyMatchesSecretKeyword reports whether a keyword matches whole
// segments of key. A keyword such as api_key spans two segments, so it is
// matched as a run of consecutive segments - compared one segment at a time it
// could never match.
func classifyMatchesSecretKeyword(key string) bool {
	segments := splitSegments(strings.ToLower(key))
	for _, kw := range secretKeywords {
		want := splitSegments(kw)
		for i := 0; i+len(want) <= len(segments); i++ {
			if slices.Equal(segments[i:i+len(want)], want) {
				return true
			}
		}
	}
	return false
}

// credentialPrefixes are value formats that are credentials by construction:
// Nexus's own keys first, then common providers' secret keys.
var credentialPrefixes = []string{
	"wxs_", "wxp_",
	"sk_live_", "sk_test_", "rk_live_",
	"ghp_", "gho_", "ghs_", "github_pat_",
	"xoxb-", "xoxp-", "xapp-",
}

func classifyHasCredentialPrefix(value string) bool {
	for _, p := range credentialPrefixes {
		if strings.HasPrefix(value, p) {
			return true
		}
	}
	return false
}

// classifyHasEmbeddedCredentialURL reports whether value contains an embedded
// credential URL pattern (://user:pass@).
func classifyHasEmbeddedCredentialURL(value string) bool {
	if strings.Contains(value, "://") {
		// Matches ://[^:]+:[^@]+@
		rest := value[strings.Index(value, "://")+3:]
		if ci := strings.Index(rest, ":"); ci >= 0 {
			afterColon := rest[ci+1:]
			if strings.ContainsRune(afterColon, '@') {
				return true
			}
		}
	}
	return false
}

// classifyHasCredentialQueryString reports whether value carries a credential
// query-string parameter.
func classifyHasCredentialQueryString(value string) bool {
	valueLower := strings.ToLower(value)
	for _, qs := range []string{"password=", "passwd=", "secret="} {
		if strings.Contains(valueLower, qs) {
			return true
		}
	}
	return false
}

// GroupByPrefix groups entries by their first _-separated segment.
// Prefixes covering fewer than 2 entries are returned as singletons in the second value.
func GroupByPrefix(entries []dotenv.Entry) ([]ServiceGroup, []dotenv.Entry) {
	order, groups := groupByPrefixIndex(entries)
	noPrefixIndices := groupByPrefixNoPrefixIndices(entries)

	result, singles, grouped := groupByPrefixPartition(entries, order, groups)

	for i, e := range entries {
		if noPrefixIndices[i] && !grouped[i] {
			singles = append(singles, e)
		}
	}

	return result, singles
}

// groupByPrefixIndex maps each lowercase prefix to the original indices of the
// entries carrying it, preserving first-seen order.
func groupByPrefixIndex(entries []dotenv.Entry) ([]string, map[string][]int) {
	// Map lowercase prefix → original indices.
	order := make([]string, 0)
	groups := make(map[string][]int)

	for i, e := range entries {
		prefix := firstSegment(e.Key)
		if prefix == "" {
			continue
		}
		lp := strings.ToLower(prefix)
		if _, exists := groups[lp]; !exists {
			order = append(order, lp)
		}
		groups[lp] = append(groups[lp], i)
	}

	return order, groups
}

// groupByPrefixNoPrefixIndices returns the set of entry indices whose key has no
// prefix segment.
func groupByPrefixNoPrefixIndices(entries []dotenv.Entry) map[int]bool {
	// Collect entries with no prefix as immediate singletons.
	noPrefixIndices := make(map[int]bool)
	for i, e := range entries {
		if firstSegment(e.Key) == "" {
			noPrefixIndices[i] = true
		}
	}
	return noPrefixIndices
}

// groupByPrefixPartition splits the indexed prefixes into service groups (2+
// entries) and singleton entries, reporting which indices landed in a group.
func groupByPrefixPartition(entries []dotenv.Entry, order []string, groups map[string][]int) ([]ServiceGroup, []dotenv.Entry, map[int]bool) {
	var result []ServiceGroup
	var singles []dotenv.Entry

	grouped := make(map[int]bool)
	for _, lp := range order {
		idxs := groups[lp]
		if len(idxs) < 2 {
			for _, i := range idxs {
				singles = append(singles, entries[i])
			}
			continue
		}
		sg := ServiceGroup{Name: lp}
		for _, i := range idxs {
			grouped[i] = true
			sg.Entries = append(sg.Entries, entries[i])
		}
		result = append(result, sg)
	}

	return result, singles, grouped
}

// splitSegments splits a key on _ and - separators.
func splitSegments(key string) []string {
	return strings.FieldsFunc(key, func(r rune) bool {
		return r == '_' || r == '-'
	})
}

// firstSegment returns the first _-separated segment of a key, or "" if none.
func firstSegment(key string) string {
	idx := strings.IndexByte(key, '_')
	if idx <= 0 {
		return ""
	}
	return key[:idx]
}
