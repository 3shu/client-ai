package platform

import "github.com/3shu/client-ai/internal/i18n"

// Claude Code does not sandbox commands on native Windows; only in WSL2.
func sandbox() SandboxInfo {
	return SandboxInfo{
		Hint: i18n.T("Claude Code only isolates commands on Windows inside WSL2. Without a sandbox, start will ask for approval for each command.",
			"Claude Code solo aísla comandos en Windows dentro de WSL2. Sin sandbox, start pedirá aprobación para cada comando."),
	}
}
