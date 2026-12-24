//go:build !darwin && !linux && !windows

package platform

import "github.com/3shu/client-ai/internal/i18n"

func sandbox() SandboxInfo {
	return SandboxInfo{Hint: i18n.T("Claude Code offers no sandbox on this system. Without a sandbox, start will ask for approval for each command.",
		"Claude Code no ofrece sandbox en este sistema. Sin sandbox, start pedirá aprobación para cada comando.")}
}
