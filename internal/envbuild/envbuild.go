// Package envbuild converts wxfile resources into KEY=value pairs for process injection.
package envbuild

import (
	"fmt"
	"strings"

	"github.com/westyxdev/nexus-cli/internal/wxfile"
)

// Build converts a slice of Nexus resources into KEY=value pairs ready for env injection.
// Key names are uppercased and have dots/hyphens replaced with underscores.
// Returns an error if two resources produce the same transformed key.
func Build(resources []wxfile.Resource) ([]string, error) {
	seen := make(map[string]string, len(resources)) // transformed → original key
	out := make([]string, 0, len(resources))

	for _, r := range resources {
		transformed := Name(r.Key)
		if orig, exists := seen[transformed]; exists {
			return nil, fmt.Errorf("key collision: %q and %q both map to %s", orig, r.Key, transformed)
		}
		seen[transformed] = r.Key
		out = append(out, transformed+"="+r.Value)
	}
	return out, nil
}

// Name is the environment variable name a resource key is injected as.
func Name(key string) string {
	key = strings.ReplaceAll(key, ".", "_")
	key = strings.ReplaceAll(key, "-", "_")
	return strings.ToUpper(key)
}
