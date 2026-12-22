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

const reasonLabel = "Motivo de escalamiento:"

var reasonLine = regexp.MustCompile(`(?im)^[ \t]*` + reasonLabel + `[ \t]*(\S.*)$`)

// stopAndAsk avoids AskUserQuestion on purpose: its answer does not go
// through UserPromptSubmit, so it would not start a new request.
const stopAndAsk = " No lo intentes de otra forma: continúa sin subagentes o termina tu turno y pide una decisión a la persona en un mensaje normal, sin AskUserQuestion. Su respuesta escrita reinicia el límite, salvo que la sesión haya programado tareas."

// Decide returns the run to record, or why the launch is denied.
func (l Limits) Decide(x Launch, c Counts) (Run, string) {
	run := Run{Agent: x.Agent, Model: x.Model}
	if l.Disabled {
		return run, "La política de esta sesión no permite subagentes. Haz el trabajo tú."
	}
	role, known := roleOf(x.Agent)
	if known && !x.Resumed {
		if x.Model == "inherit" {
			return run, "Indica el modelo del subagente con su nombre, no con inherit, o déjalo sin indicar."
		}
		if base := l.Models[role.ID]; x.Model != "" && rank(x.Model) > rank(base) {
			m := reasonLine.FindStringSubmatch(x.Prompt)
			if m == nil {
				return run, fmt.Sprintf("%s usa %s y pides %s. Para escalar, añade a las instrucciones una línea «%s …» con el motivo, o quita model.", x.Agent, base, x.Model, reasonLabel)
			}
			run.Escalated, run.Reason = true, strings.TrimSpace(m[1])
		}
	}
	if x.Agent == Implementer && c.Implementing {
		return run, "Ya hay un Implementer trabajando y dos no pueden escribir a la vez. Espera a que termine; en paralelo solo se puede leer."
	}
	if budget := c.Profile.Budget(); !free(role, c.Runs) && spent(c.Runs) >= budget {
		if budget == 0 {
			return run, "Es una tarea de perfil bajo: se hace sin subagentes." + stopAndAsk
		}
		return run, fmt.Sprintf("Se alcanzó el límite de %d subagentes para esta solicitud (perfil %s).", budget, c.Profile) + stopAndAsk
	}
	if run.Escalated {
		n := 0
		for _, r := range c.Runs {
			if r.Escalated {
				n++
			}
		}
		if n >= l.MaxEscalations {
			return run, fmt.Sprintf("Se alcanzó el límite de %d escalamientos para esta solicitud.", l.MaxEscalations) + stopAndAsk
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
