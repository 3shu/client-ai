package platform

import (
	"os"
	"os/exec"
	"syscall"
)

// Windows cannot send these to a process: closing the console already
// reaches the child, and catching it lets client-ai close the session.
var forwarded = []os.Signal{syscall.SIGTERM}

func finishInteractive(sys *processSys, cmd *exec.Cmd) { sys.release(cmd) }
