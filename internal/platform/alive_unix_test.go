//go:build !windows

package platform

import "syscall"

// processAlive reports whether pid exists. A zombie counts as alive until
// its new parent reaps it, so callers poll.
func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
