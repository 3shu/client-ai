package platform

// Claude Code sandboxes commands on macOS with nothing to install.
func sandbox() SandboxInfo {
	return SandboxInfo{Available: true, Mechanism: "Seatbelt, incluido en macOS"}
}
