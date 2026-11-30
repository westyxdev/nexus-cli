//go:build !windows

package selfupdate

import "syscall"

// isWritable reports whether the user can write to the directory of execPath.
func isWritable(execPath string) bool {
	return syscall.Access(execPath, 0x2 /* W_OK */) == nil
}
