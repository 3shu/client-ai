package platform

// Claude Code does not sandbox commands on native Windows; only in WSL2.
func sandbox() SandboxInfo {
	return SandboxInfo{
		Hint: "Claude Code solo aísla comandos en Windows dentro de WSL2. Sin sandbox, start pedirá aprobación para cada comando.",
	}
}
