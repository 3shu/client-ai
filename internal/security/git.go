package security

import "os"

// GitOptions go before the arguments of every Git that client-ai runs and that
// could start a program chosen by the repository: client-ai is outside the
// sandbox.
func GitOptions() []string {
	return []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull}
}
