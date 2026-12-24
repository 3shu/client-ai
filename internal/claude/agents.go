package claude

import (
	"encoding/json"
	"strconv"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/orchestrator"
	"github.com/3shu/client-ai/internal/policy"
)

// OrchestratorLimits returns what the policy sets for the subagents.
func OrchestratorLimits(e *policy.Effective) orchestrator.Limits {
	l := orchestrator.Limits{MaxEscalations: number(e, "policy.limits.max_escalations"), Models: map[string]string{}}
	topology, _ := e.Get("preferences.topology")
	l.Disabled = topology.Value == "solo" || number(e, "preferences.parallel_agents") < 1 || number(e, "policy.limits.max_delegation_depth") < 1
	for _, role := range orchestrator.Roles {
		r, _ := e.Get("preferences.models_by_role." + role.ID)
		l.Models[role.ID], _ = r.Value.(string)
	}
	return l
}

func number(e *policy.Effective, key string) int {
	r, _ := e.Get(key)
	n, _ := r.Value.(int)
	return n
}

// limitSubagents must run after neutralize, which empties the variables the
// repository sets: these are some of them.
func (s *Settings) limitSubagents(e *policy.Effective) {
	if s.Env == nil {
		s.Env = map[string]string{}
	}
	// A fork copies the conversation and its model. Without them Claude can
	// also wait for a subagent.
	s.Env["CLAUDE_CODE_FORK_SUBAGENT"] = "0"
	if OrchestratorLimits(e).Disabled {
		// Claude Code ignores a 0 in the variables below.
		s.Permissions.Deny = append(s.Permissions.Deny, "Agent", "Task")
		return
	}
	s.Env["CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS"] = strconv.Itoa(number(e, "preferences.parallel_agents"))
	s.Env["CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH"] = strconv.Itoa(number(e, "policy.limits.max_delegation_depth"))
}

// LanguageRule tells Claude which language to use with the person and which one
// in the repository. It is an instruction: nobody checks what is written.
func LanguageRule(e *policy.Effective) string {
	reply := "English"
	if r, _ := e.Get("preferences.language"); r.Value == i18n.Spanish {
		reply = "Spanish"
	}
	return "Language: Reply in " + reply + ". Write everything that goes in the repository in English: code, identifiers, comments, documentation, commit messages, branch names and task documents. If the person asks for something else in this session, that prevails."
}

// Agents returns the value of --agents, or "" when there are no subagents.
func Agents(e *policy.Effective) string {
	l := OrchestratorLimits(e)
	if l.Disabled {
		return ""
	}
	type agent struct {
		Description string   `json:"description"`
		Prompt      string   `json:"prompt"`
		Tools       []string `json:"tools"`
		Model       string   `json:"model"`
	}
	language := " " + LanguageRule(e)
	agents := map[string]agent{}
	for _, r := range orchestrator.Roles {
		agents[r.AgentName()] = agent{r.Description, r.Prompt + language, r.Tools, l.Models[r.ID]}
	}
	data, err := json.Marshal(agents)
	if err != nil {
		panic(err) // only strings
	}
	return string(data)
}
