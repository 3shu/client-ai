//go:build !windows

package platform

import (
	"os"
	"os/exec"
	"syscall"
)

// SIGQUIT comes from the terminal, which also sends it to the child, but it
// must not end client-ai before it closes the session.
var forwarded = []os.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// release would kill the group, and here it is client-ai's own.
func finishInteractive(*processSys, *exec.Cmd) {}
