package platform

// SandboxInfo says whether Claude Code can sandbox its commands here.
// client-ai only reports it in week 2; start uses it from week 4.
type SandboxInfo struct {
	Available bool
	Mechanism string   // what Claude Code uses on this system
	Missing   []string // programs that must be installed first
	Hint      string   // what the user can do when it is not available, or may fail
}

// Sandbox reports the sandbox support of this system.
func Sandbox() SandboxInfo { return sandbox() }
