//go:build windows

package selfupdate

// isWritable is not used for managed detection on Windows (path prefix suffices).
func isWritable(_ string) bool { return false }
