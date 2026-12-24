package platform

import "github.com/3shu/client-ai/internal/i18n"

// Claude Code sandboxes commands on macOS with nothing to install.
func sandbox() SandboxInfo {
	return SandboxInfo{Available: true, Mechanism: i18n.T("Seatbelt, included in macOS", "Seatbelt, incluido en macOS")}
}
