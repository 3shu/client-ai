package orchestrator

import (
	"fmt"
	"strings"

	"github.com/3shu/client-ai/internal/i18n"
)

// Strategy tells Claude how to use the subagents. It advises; the settings
// and the hooks are what limit. A session with a task needs no review at the
// end: client-ai has it reviewed apart before it is closed.
func (l Limits) Strategy(task bool) string {
	if l.Disabled {
		return "\nStrategy: work without subagents; this session does not allow them.\n"
	}
	review := "treat it as riskier: ask for a review. With high or critical risk, always ask for a Reviewer at the end, and for a Security Reviewer if it touches security or data. The first of each does not spend budget."
	if task {
		review = "say so. Before the task is closed, client-ai has the change reviewed in a separate session: do not ask for a review only because you finished."
	}
	var b strings.Builder
	b.WriteString(`
Strategy:
- Work without subagents by default. Delegate only if the research does not fit in your context, if there are independent units or if independent verification is needed, and say which is the reason. The number of files is not a reason.
- Use the ` + agentPrefix + `* agents. In parallel they may only read: there is a single Implementer at a time, and you do not edit the same files while it works.
- Pass documents by their path and skills by their exact name, without paraphrasing them.
- Each request carries a risk profile calculated with simple rules. If you see more risk, ` + review + `
- Go on with the authorized work. Stop only for a human decision, a denial or a limit.
- To use in a role a model above its own, add to its instructions a line "` + reasonLabel + ` …".
Model of each role:`)
	for _, r := range Roles {
		fmt.Fprintf(&b, " %s %s;", r.AgentName(), l.Models[r.ID])
	}
	return strings.TrimSuffix(b.String(), ";") + ".\n"
}

// Request is the line added to each message of the user. inForce is the
// profile of the session, which may be above the one of the message.
func (l Limits) Request(c Classification, inForce Profile) string {
	text := "Profile of this request: " + c.String() + "."
	if inForce > c.Profile {
		text += " The one of the session applies, which never goes down: " + inForce.String() + "."
	}
	return text + " Budget: " + l.budget(inForce, "up to %d subagents", "no subagents") + "."
}

// BudgetText tells the user how many subagents a profile may launch.
func (l Limits) BudgetText(p Profile) string {
	return l.budget(p, i18n.T("up to %d subagents", "hasta %d subagentes"), i18n.T("no subagents", "sin subagentes"))
}

func (l Limits) budget(p Profile, some, none string) string {
	if n := p.Budget(); n > 0 && !l.Disabled {
		return fmt.Sprintf(some, n)
	}
	return none
}
