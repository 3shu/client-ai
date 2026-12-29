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

// Ubuntu limits user namespaces with AppArmor: restriction is then 1. Its
// profile for bubblewrap, in bwrapProfile, does it even when restriction is 0.
// The sandbox may start and make every command fail.
var (
	restriction  = "/proc/sys/kernel/apparmor_restrict_unprivileged_userns"
	bwrapProfile = "/etc/apparmor.d/bwrap-userns-restrict"
)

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
	data, _ := os.ReadFile(restriction)
	_, noProfile := os.Stat(bwrapProfile)
	if info.Available && (strings.TrimSpace(string(data)) == "1" || noProfile == nil) {
		info.Hint = i18n.T("AppArmor may restrict the sandbox on this system. If every command of a session fails with \"apply-seccomp\", see https://github.com/anthropics/claude-code/issues/105194 and https://code.claude.com/docs/en/sandbox-troubleshooting",
			"AppArmor puede restringir el sandbox en este sistema. Si todos los comandos de una sesión fallan con «apply-seccomp», consulta https://github.com/anthropics/claude-code/issues/105194 y https://code.claude.com/docs/en/sandbox-troubleshooting")
	}
	return info
}
