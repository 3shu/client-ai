package orchestrator

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Limits is what bounds the subagents of a session. It is fixed when the
// session starts.
type Limits struct {
	Disabled       bool              `json:"disabled"` // the policy or topology: solo leaves none
	MaxEscalations int               `json:"max_escalations"`
	Models         map[string]string `json:"models"` // effective model of each role
}

// Launch is a subagent Claude wants to start or to resume.
type Launch struct {
	Agent   string // subagent_type
	Model   string // "" keeps the model of the agent
	Prompt  string
	Resumed bool
}

// Run is a launch already allowed in the current request.
type Run struct {
	Agent     string
	Model     string
	Escalated bool
	Reason    string // why it escalated
}

// Counts is what the session has used in the current request.
type Counts struct {
	Profile      Profile
	Runs         []Run
	Implementing bool // an Implementer is still working, from any request
}

// Spent is how much of the budget is used.
func (c Counts) Spent() int { return spent(c.Runs) }

const reasonLabel = "Reason for escalation:"

// Claude may translate the label in a conversation in Spanish.
var reasonLine = regexp.MustCompile(`(?im)^[ \t]*(?:` + reasonLabel + `|Motivo de escalamiento:)[ \t]*(\S.*)$`)

// stopAndAsk avoids AskUserQuestion on purpose: its answer does not go
// through UserPromptSubmit, so it would not start a new request.
const stopAndAsk = " Do not try another way: go on without subagents, or end your turn and ask the person for a decision in a normal message, without AskUserQuestion. Their written answer resets the limit, unless the session has scheduled tasks."

// Decide returns the run to record, or why the launch is denied.
func (l Limits) Decide(x Launch, c Counts) (Run, string) {
	run := Run{Agent: x.Agent, Model: x.Model}
	if l.Disabled {
		return run, "The policy of this session does not allow subagents. Do the work yourself."
	}
	role, known := roleOf(x.Agent)
	if known && !x.Resumed {
		if x.Model == "inherit" {
			return run, "Give the model of the subagent by its name, not with inherit, or leave it out."
		}
		if base := l.Models[role.ID]; x.Model != "" && rank(x.Model) > rank(base) {
			m := reasonLine.FindStringSubmatch(x.Prompt)
			if m == nil {
				return run, fmt.Sprintf("%s uses %s and you ask for %s. To escalate, add to the instructions a line \"%s …\" with the reason, or remove model.", x.Agent, base, x.Model, reasonLabel)
			}
			run.Escalated, run.Reason = true, strings.TrimSpace(m[1])
		}
	}
	if x.Agent == Implementer && c.Implementing {
		return run, "There is already an Implementer working, and two cannot write at the same time. Wait until it ends; in parallel subagents may only read."
	}
	if budget := c.Profile.Budget(); !free(role, c.Runs) && spent(c.Runs) >= budget {
		if budget == 0 {
			return run, "This is a task of low profile: it is done without subagents." + stopAndAsk
		}
		return run, fmt.Sprintf("The limit of %d subagents for this request was reached (%s profile).", budget, c.Profile) + stopAndAsk
	}
	if run.Escalated {
		n := 0
		for _, r := range c.Runs {
			if r.Escalated {
				n++
			}
		}
		if n >= l.MaxEscalations {
			return run, fmt.Sprintf("The limit of %d escalations for this request was reached.", l.MaxEscalations) + stopAndAsk
		}
	}
	return run, ""
}

// free reports whether the launch stays out of the budget: the first of each
// reviewer does, so that the budget never prevents a review.
func free(role Role, runs []Run) bool {
	return role.Reviews && !slices.ContainsFunc(runs, func(r Run) bool { return r.Agent == role.AgentName() })
}

func spent(runs []Run) int {
	n := 0
	for i, r := range runs {
		role, _ := roleOf(r.Agent)
		if !free(role, runs[:i]) {
			n++
		}
	}
	return n
}

// rank orders the models by family. One it does not know is the highest, so
// that it always needs a reason.
func rank(model string) int {
	for i, family := range []string{"haiku", "sonnet", "opus"} {
		if strings.Contains(strings.ToLower(model), family) {
			return i
		}
	}
	return 3
}
