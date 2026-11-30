package selfupdate

import (
	"path/filepath"
	"strings"
)

// IsManaged reports whether the binary at execPath was installed by a package
// manager. goos is the target OS ("darwin", "linux", "windows"). writable
// indicates whether the directory containing execPath is user-writable - only
// relevant for Linux system-path heuristics.
func IsManaged(execPath, goos string, writable bool) bool {
	switch goos {
	case "darwin":
		return strings.Contains(filepath.ToSlash(execPath), "/Caskroom/")
	case "linux":
		slash := filepath.ToSlash(execPath)
		for _, prefix := range []string{"/usr/bin/", "/usr/local/bin/", "/opt/"} {
			if strings.HasPrefix(slash, prefix) {
				return !writable
			}
		}
		return false
	case "windows":
		lower := strings.ToLower(filepath.ToSlash(execPath))
		return strings.Contains(lower, "program files")
	default:
		return false
	}
}
