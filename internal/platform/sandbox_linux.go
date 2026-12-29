package platform

import (
	"os"
	"os/exec"
	"strings"

	"github.com/3shu/client-ai/internal/i18n"
)

// sandboxPrograms are the programs Claude Code needs on Linux and WSL2,
// according to its sandbox setup documentation.
var sandboxPrograms = []string{"bwrap", "socat"}

// lookPath is replaced in tests.
var lookPath = exec.LookPath

// restriction is 1 when AppArmor limits user namespaces, as Ubuntu does. The
// sandbox may then start and make every command fail.
var restriction = "/proc/sys/kernel/apparmor_restrict_unprivileged_userns"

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
	if data, err := os.ReadFile(restriction); info.Available && err == nil && strings.TrimSpace(string(data)) == "1" {
		info.Hint = i18n.T("AppArmor restricts the sandbox on this system. If the commands of a session fail with \"Permission denied\", follow https://code.claude.com/docs/en/sandbox-troubleshooting",
			"AppArmor restringe el sandbox en este sistema. Si los comandos de una sesión fallan con «Permission denied», sigue https://code.claude.com/docs/en/sandbox-troubleshooting")
	}
	return info
}
