package platform

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// Windows cannot send these to a process: closing the console already
// reaches the child, and catching it lets client-ai close the session.
var forwarded = []os.Signal{syscall.SIGTERM}

func finishInteractive(sys *processSys, cmd *exec.Cmd) { sys.release(cmd) }

// IsTerminal reports whether f is a console.
func IsTerminal(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
