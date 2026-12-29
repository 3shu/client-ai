// Package claude talks to Claude Code: it checks an instance with
// `claude auth status` and translates the effective policy into the settings
// of a session.
package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/security"
)

// ConfigDirEnv is the variable that selects a Claude Code instance.
const ConfigDirEnv = "CLAUDE_CONFIG_DIR"

// AuthStatus is the part of `claude auth status` that client-ai reads.
type AuthStatus struct {
	LoggedIn        bool   `json:"loggedIn"`
	ConfigDirectory string `json:"configDirectory"`
}

// Prober checks an instance.
type Prober interface {
	AuthStatus(ctx context.Context, inst core.ClaudeInstance) (AuthStatus, error)
	Version(ctx context.Context, inst core.ClaudeInstance) (Version, error)
}

// ErrExecutableMissing means the instance's executable cannot be run.
var ErrExecutableMissing error = i18n.Error{En: "Claude Code executable not found", Es: "no se encontró el ejecutable de Claude Code"}

// inheritedVariable reports whether a variable belongs to Claude Code or its
// API: account, server, model or instance.
func inheritedVariable(name string) bool {
	if platform.EnvKeyEqual("a", "A") {
		name = strings.ToUpper(name)
	}
	return strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "CLAUDE")
}

// InstanceEnv returns base without any inherited variable of Claude Code or
// credential of the host, and with CLAUDE_CONFIG_DIR set to the instance's
// directory if it has one.
// From a terminal with the work environment the personal instance would
// otherwise open the work account, and an exported key or token would make
// any instance use another account.
func InstanceEnv(base []string, inst core.ClaudeInstance) []string {
	env := make([]string, 0, len(base)+1)
	for _, kv := range base {
		k, v, _ := strings.Cut(kv, "=")
		if inheritedVariable(k) || security.CredentialVariable(k, v) {
			continue
		}
		env = append(env, kv)
	}
	if inst.ConfigDir != "" {
		env = append(env, ConfigDirEnv+"="+inst.ConfigDir)
	}
	return env
}

// HeldCredentials returns the names of the credentials that InstanceEnv takes
// out of base, to show them. The values are never shown.
func HeldCredentials(base []string) []string {
	var names []string
	for _, kv := range base {
		if k, v, _ := strings.Cut(kv, "="); !inheritedVariable(k) && security.CredentialVariable(k, v) {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	return names
}

// ExecProber runs `<executable> auth status`. It only reads: Claude Code
// reports the account of its configuration directory.
type ExecProber struct {
	// Env is the base environment; nil means os.Environ().
	Env []string
}

// AuthStatus implements Prober.
func (p ExecProber) AuthStatus(ctx context.Context, inst core.ClaudeInstance) (AuthStatus, error) {
	if _, err := os.Stat(inst.Executable); err != nil {
		return AuthStatus{}, fmt.Errorf("%w: %s", ErrExecutableMissing, inst.Executable)
	}
	base := p.Env
	if base == nil {
		base = os.Environ()
	}
	cmd := exec.CommandContext(ctx, inst.Executable, "auth", "status")
	cmd.Env = InstanceEnv(base, inst)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	runErr := cmd.Run()

	// A closed session may exit non-zero and still print the status.
	status, parseErr := parseStatus(out.Bytes())
	if parseErr == nil {
		return status, nil
	}
	if runErr != nil {
		msg := strings.TrimSpace(errOut.String())
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		return AuthStatus{}, fmt.Errorf(i18n.T("%s auth status failed: %w: %s", "%s auth status falló: %w: %s"), inst.Executable, runErr, msg)
	}
	return AuthStatus{}, fmt.Errorf(i18n.T("%s auth status did not return the expected JSON: %w", "%s auth status no devolvió el JSON esperado: %w"), inst.Executable, parseErr)
}

// Version implements Prober.
func (p ExecProber) Version(ctx context.Context, inst core.ClaudeInstance) (Version, error) {
	base := p.Env
	if base == nil {
		base = os.Environ()
	}
	cmd := exec.CommandContext(ctx, inst.Executable, "--version")
	cmd.Env = InstanceEnv(base, inst)
	out, err := cmd.Output()
	if err != nil {
		return Version{}, fmt.Errorf(i18n.T("%s --version failed: %w", "%s --version falló: %w"), inst.Executable, err)
	}
	return ParseVersion(string(out))
}

// parseStatus reads the first JSON object in out.
func parseStatus(out []byte) (AuthStatus, error) {
	i := bytes.IndexByte(out, '{')
	if i < 0 {
		return AuthStatus{}, errors.New(i18n.T("there is no JSON object in the output", "no hay un objeto JSON en la salida"))
	}
	var raw struct {
		LoggedIn        *bool  `json:"loggedIn"`
		ConfigDirectory string `json:"configDirectory"`
	}
	if err := json.NewDecoder(bytes.NewReader(out[i:])).Decode(&raw); err != nil {
		return AuthStatus{}, err
	}
	if raw.LoggedIn == nil {
		return AuthStatus{}, errors.New(i18n.T("loggedIn is missing", "falta loggedIn"))
	}
	return AuthStatus{LoggedIn: *raw.LoggedIn, ConfigDirectory: raw.ConfigDirectory}, nil
}
