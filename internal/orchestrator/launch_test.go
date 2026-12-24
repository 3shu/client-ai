package orchestrator

import (
	"strings"
	"testing"
)

func TestDecide(t *testing.T) {
	limits := Limits{MaxEscalations: 2, Models: map[string]string{
		"explorer": "haiku", "implementer": "sonnet", "reviewer": "sonnet", "architect": "opus", "security_reviewer": "opus"}}
	const reason = "Haz esto.\nReason for escalation: el fallo cruza tres módulos\n"
	launch := func(agent, model, prompt string) Launch { return Launch{Agent: agent, Model: model, Prompt: prompt} }
	explorers := func(n int) []Run {
		var out []Run
		for range n {
			out = append(out, Run{Agent: "client-ai-explorer"})
		}
		return out
	}
	tests := []struct {
		name      string
		l         Launch
		c         Counts
		want      string // part of the denial; "" allows
		escalates bool
	}{
		{"first", launch("client-ai-explorer", "", "x"), Counts{Profile: Medium}, "", false},
		{"last of the budget", launch("client-ai-explorer", "", "x"), Counts{Profile: Medium, Runs: explorers(1)}, "", false},
		{"over the budget", launch("client-ai-explorer", "", "x"), Counts{Profile: Medium, Runs: explorers(2)}, "2 subagents", false},
		{"high has more", launch("client-ai-explorer", "", "x"), Counts{Profile: High, Runs: explorers(3)}, "", false},
		{"low has none", launch("client-ai-explorer", "", "x"), Counts{Profile: Low}, "low profile", false},
		{"unknown profile is medium", launch("client-ai-explorer", "", "x"), Counts{Runs: explorers(2)}, "2 subagents", false},

		{"a reviewer is free", launch("client-ai-reviewer", "", "x"), Counts{Profile: Medium, Runs: explorers(2)}, "", false},
		{"also in low", launch("client-ai-security-reviewer", "", "x"), Counts{Profile: Low}, "", false},
		{"both are free", launch("client-ai-security-reviewer", "", "x"), Counts{Profile: Low, Runs: []Run{{Agent: "client-ai-reviewer"}}}, "", false},
		{"the second reviewer counts", launch("client-ai-reviewer", "", "x"), Counts{Profile: Low, Runs: []Run{{Agent: "client-ai-reviewer"}}}, "low profile", false},
		{"free reviewers leave the budget", launch("client-ai-explorer", "", "x"),
			Counts{Profile: Medium, Runs: append(explorers(1), Run{Agent: "client-ai-reviewer"}, Run{Agent: "client-ai-security-reviewer"})}, "", false},

		{"same model", launch("client-ai-explorer", "haiku", "x"), Counts{Profile: Medium}, "", false},
		{"lower model", launch("client-ai-architect", "sonnet", "x"), Counts{Profile: Medium}, "", false},
		{"higher without a reason", launch("client-ai-explorer", "opus", "x"), Counts{Profile: Medium}, "Reason for escalation", false},
		{"empty reason", launch("client-ai-explorer", "opus", "Reason for escalation:   \nsigue"), Counts{Profile: Medium}, "Reason for escalation", false},
		{"higher with a reason", launch("client-ai-explorer", "sonnet", reason), Counts{Profile: Medium}, "", true},
		{"reason in Spanish", launch("client-ai-explorer", "sonnet", "Motivo de escalamiento: cruza tres módulos"), Counts{Profile: Medium}, "", true},
		{"full id", launch("client-ai-explorer", "claude-opus-5-6", reason), Counts{Profile: Medium}, "", true},
		{"at the limit", launch("client-ai-explorer", "opus", reason), Counts{Profile: High, Runs: []Run{{Escalated: true}}}, "", true},
		{"over the limit", launch("client-ai-explorer", "opus", reason), Counts{Profile: High, Runs: []Run{{Escalated: true}, {Escalated: true}}}, "2 escalations", true},
		{"inherit hides the model", launch("client-ai-explorer", "inherit", reason), Counts{Profile: Medium}, "model", false},
		{"other agents do not escalate", launch("general-purpose", "opus", "x"), Counts{Profile: Medium}, "", false},
		{"but they count", launch("general-purpose", "", "x"), Counts{Profile: Medium, Runs: explorers(2)}, "2 subagents", false},

		{"second implementer", launch("client-ai-implementer", "", "x"), Counts{Profile: High, Implementing: true}, "Implementer", false},
		{"explorer next to an implementer", launch("client-ai-explorer", "", "x"), Counts{Profile: High, Implementing: true}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, denied := limits.Decide(tt.l, tt.c)
			if (denied == "") != (tt.want == "") || !strings.Contains(denied, tt.want) {
				t.Errorf("denied = %q, want %q", denied, tt.want)
			}
			if denied == "" && (run.Escalated != tt.escalates || run.Agent != tt.l.Agent || (run.Reason != "") != tt.escalates) {
				t.Errorf("run = %+v", run)
			}
		})
	}
	off := limits
	off.Disabled = true
	if _, denied := off.Decide(launch("client-ai-reviewer", "", "x"), Counts{Profile: High}); denied == "" {
		t.Error("launched with subagents disabled")
	}
	// Resuming keeps the model, so it is not a new escalation.
	if run, denied := limits.Decide(Launch{Agent: "client-ai-explorer", Model: "opus", Resumed: true}, Counts{Profile: Medium}); denied != "" || run.Escalated {
		t.Errorf("resume: %+v, %q", run, denied)
	}
}

func TestRoles(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Roles {
		if seen[r.ID] || r.Description == "" || r.Prompt == "" || len(r.Tools) == 0 {
			t.Errorf("role = %+v", r)
		}
		seen[r.ID] = true
		for _, tool := range r.Tools {
			if tool == "Agent" || tool == "Task" || tool == "SendMessage" {
				t.Errorf("%s can delegate", r.ID)
			}
			if (tool == "Edit" || tool == "Write") && r.ID != "implementer" {
				t.Errorf("%s writes", r.ID)
			}
		}
		if got, ok := roleOf(r.AgentName()); !ok || got.ID != r.ID {
			t.Errorf("roleOf(%s) = %v", r.AgentName(), got)
		}
	}
	if len(Roles) != 5 {
		t.Errorf("%d roles", len(Roles))
	}
}
