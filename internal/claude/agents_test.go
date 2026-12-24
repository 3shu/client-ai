package claude

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestSubagentLimits(t *testing.T) {
	const parallel, depth, fork = "CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS", "CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH", "CLAUDE_CODE_FORK_SUBAGENT"
	// A repository that sets the same variables must not move the limit.
	repo := RepoSettings{Env: []string{parallel, depth, fork}}
	tests := []struct {
		name, policy    string
		parallel, depth string // "" means that Agent is denied
	}{
		{"product", "", "3", "1"},
		{"one", "preferences: {parallel_agents: 1}", "1", "1"},
		{"trimmed", "{policy: {limits: {max_parallel_agents: 2}}, preferences: {parallel_agents: 9}}", "2", "1"},
		{"deeper", "policy: {limits: {max_delegation_depth: 4}}", "3", "4"},
		{"no agents", "policy: {limits: {max_parallel_agents: 0}}", "", ""},
		{"none preferred", "preferences: {parallel_agents: 0}", "", ""},
		{"no depth", "policy: {limits: {max_delegation_depth: 0}}", "", ""},
		{"solo", "preferences: {topology: solo}", "", ""},
	}
	for _, tt := range tests {
		for _, r := range []RepoSettings{{}, repo} {
			t.Run(tt.name, func(t *testing.T) {
				s := translate(t, tt.policy, func(s *Session) { s.Repo = r })
				off := tt.parallel == ""
				if got := has(s.Permissions.Deny, "Agent", "Task"); got != off {
					t.Errorf("Agent denied = %v", got)
				}
				if s.Env[parallel] != tt.parallel || s.Env[depth] != tt.depth || s.Env[fork] != "0" {
					t.Errorf("env = %v", s.Env)
				}
				e := effective(t, tt.policy)
				if l := OrchestratorLimits(e); l.Disabled != off || l.MaxEscalations != 2 || l.Models["explorer"] != "haiku" {
					t.Errorf("limits = %+v", l)
				}
				if a := Agents(e); (a == "") != off {
					t.Errorf("agents = %s", a)
				}
			})
		}
	}
}

func TestAgents(t *testing.T) {
	var agents map[string]struct {
		Description, Prompt, Model string
		Tools                      []string
	}
	if err := json.Unmarshal([]byte(Agents(effective(t, "policy: {models: {allowed: [haiku, sonnet]}}"))), &agents); err != nil {
		t.Fatal(err)
	}
	for name, model := range map[string]string{"client-ai-explorer": "haiku", "client-ai-implementer": "sonnet", "client-ai-reviewer": "sonnet",
		"client-ai-architect": "sonnet", "client-ai-security-reviewer": "sonnet"} {
		if a := agents[name]; a.Model != model || a.Description == "" || a.Prompt == "" || len(a.Tools) == 0 {
			t.Errorf("%s = %+v", name, a)
		}
	}
	if len(agents) != 5 {
		t.Errorf("%d agents", len(agents))
	}
}

func TestArgs(t *testing.T) {
	plain := Args("s.json", "sonnet", "", "", "")
	if strings.Contains(strings.Join(plain, " "), "--agents") || slices.Contains(plain, "--") {
		t.Errorf("args = %q", plain)
	}
	// The task goes last and after --, so that it is never read as an option.
	got := Args("s.json", "opus", "", "{}", "--help me")
	if n := len(got); !slices.Equal(got[n-4:], []string{"--agents", "{}", "--", "--help me"}) {
		t.Errorf("args = %q", got)
	}
}
