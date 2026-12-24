package platform

import "github.com/3shu/client-ai/internal/i18n"

import "os/exec"

// sandboxPrograms are the programs Claude Code needs on Linux and WSL2,
// according to its sandbox setup documentation.
var sandboxPrograms = []string{"bwrap", "socat"}

// lookPath is replaced in tests.
var lookPath = exec.LookPath

func sandbox() SandboxInfo {
	info := SandboxInfo{Mechanism: "bubblewrap"}
	for _, p := range sandboxPrograms {
		if _, err := lookPath(p); err != nil {
			info.Missing = append(info.Missing, p)
		}
	}
	info.Available = len(info.Missing) == 0
	if !info.Available {
		info.Hint = i18n.T("Install bubblewrap and socat (on Debian or Ubuntu: sudo apt-get install bubblewrap socat) and restart Claude Code.",
			"Instala bubblewrap y socat (en Debian o Ubuntu: sudo apt-get install bubblewrap socat) y reinicia Claude Code.")
	}
	return info
}
