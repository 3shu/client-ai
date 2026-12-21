//go:build !darwin && !linux && !windows

package platform

func sandbox() SandboxInfo {
	return SandboxInfo{Hint: "Claude Code no ofrece sandbox en este sistema. Sin sandbox, start pedirá aprobación para cada comando."}
}
