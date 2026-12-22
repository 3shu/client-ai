//go:build !windows

package platform

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// SIGQUIT comes from the terminal, which also sends it to the child, but it
// must not end client-ai before it closes the session.
var forwarded = []os.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// release would kill the group, and here it is client-ai's own.
func finishInteractive(*processSys, *exec.Cmd) {}

// IsTerminal reports whether f is a terminal: only one has a window size.
func IsTerminal(f *os.File) bool {
	_, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	return err == nil
}
