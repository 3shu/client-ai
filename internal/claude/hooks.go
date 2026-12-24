package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/policy"
)

// The texts of this file are for Claude, so they are always in English.

// Limits is what the protective hooks enforce. It is fixed when the session
// starts.
type Limits struct {
	Hosts  []string `json:"hosts"`
	Models []string `json:"models"`
	// ExplicitModel makes every subagent name its model. It is set when the
	// repository adds models that are not allowed: an agent file could then
	// pick one without the call showing it.
	ExplicitModel bool `json:"explicit_model"`
}

// LimitsOf returns the limits of a policy.
func LimitsOf(e *policy.Effective, r RepoSettings) Limits {
	return Limits{Hosts: list(e, "network.allowed_hosts"), Models: list(e, "models.allowed"), ExplicitModel: r.WidensModels}
}

// CheckTool examines the input of a PreToolUse hook. It returns why the call
// is denied, or "". An error means the input cannot be judged, and the call
// must be blocked.
func (l Limits) CheckTool(input []byte) (string, error) {
	var in struct {
		Tool  string `json:"tool_name"`
		Input *struct {
			URL   string `json:"url"`
			Model string `json:"model"`
		} `json:"tool_input"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("unreadable input: %w", err)
	}
	if in.Tool == "" || in.Input == nil {
		return "", errors.New("the input lacks the tool or its data")
	}
	allowed := strings.Join(l.Models, ", ")
	switch in.Tool {
	case "WebFetch":
		u, err := url.Parse(in.Input.URL)
		if err != nil || u.Hostname() == "" {
			return "", errors.New("the address of WebFetch cannot be read")
		}
		if !policy.HostAllowed(l.Hosts, u.Hostname()) {
			return "The policy does not allow the host " + u.Hostname() + ". Allowed: " + policy.Plain(l.Hosts) + ".", nil
		}
	case "Agent", "Task":
		m := in.Input.Model
		if m == "" || m == "inherit" {
			if l.ExplicitModel {
				return "Give model in the call. Allowed: " + allowed + ".", nil
			}
			return "", nil
		}
		if !ModelAllowed(m, l.Models) {
			return "The policy does not allow the model " + m + " for subagents. Allowed: " + allowed + ".", nil
		}
	}
	return "", nil
}

// CheckModelSwitch examines the input of a PreModelSwitch hook.
func (l Limits) CheckModelSwitch(input []byte) (string, error) {
	var in struct {
		To        string `json:"to_model"`
		Requested string `json:"requested_model"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("unreadable input: %w", err)
	}
	if in.To == "" {
		return "", errors.New("the input lacks the model")
	}
	models := []string{in.To}
	if in.Requested == "opusplan" { // Opus to plan and Sonnet to execute
		models = append(models, "opus", "sonnet")
	}
	for _, m := range models {
		if !ModelAllowed(m, l.Models) {
			return "The policy does not allow the model " + m + ". Allowed: " + strings.Join(l.Models, ", ") + ".", nil
		}
	}
	return "", nil
}

// Version of Claude Code.
type Version [3]int

// MinVersion is the oldest Claude Code start accepts: the one on which the
// settings of a session were checked (docs/plan-semana-4.md).
var MinVersion = Version{2, 1, 354}

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

// Less reports whether v is older than o.
func (v Version) Less(o Version) bool {
	for i := range v {
		if v[i] != o[i] {
			return v[i] < o[i]
		}
	}
	return false
}

// ParseVersion reads the output of claude --version, "2.1.354 (Claude Code)".
func ParseVersion(out string) (Version, error) {
	var v Version
	if n, _ := fmt.Sscanf(strings.TrimSpace(out), "%d.%d.%d", &v[0], &v[1], &v[2]); n != 3 {
		return v, fmt.Errorf(i18n.T("unrecognized Claude Code version: %q", "versión de Claude Code no reconocida: %q"), strings.TrimSpace(out))
	}
	return v, nil
}
