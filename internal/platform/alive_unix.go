//go:build !windows

package platform

import "syscall"

// ProcessAlive reports whether pid exists. A zombie counts as alive until
// its new parent reaps it, so callers poll.
func ProcessAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM // it exists, but belongs to someone else
}
