package orchestrator

import (
	"fmt"
	"strings"
)

// Strategy tells Claude how to use the subagents. It advises; the settings
// and the hooks are what limit.
func (l Limits) Strategy() string {
	if l.Disabled {
		return "\nEstrategia: trabaja sin subagentes; esta sesión no los permite.\n"
	}
	var b strings.Builder
	b.WriteString(`
Estrategia:
- Trabaja sin subagentes por defecto. Delega solo si la investigación no cabe en tu contexto, si hay unidades independientes o si hace falta verificación independiente, y di cuál es el motivo. El número de archivos no es un motivo.
- Usa los agentes ` + agentPrefix + `*. En paralelo solo se puede leer: hay un único Implementer a la vez, y tú no edites los mismos archivos mientras trabaja.
- Pasa los documentos por su ruta, sin parafrasearlos.
- Cada solicitud lleva un perfil de riesgo calculado con reglas simples. Si ves más riesgo, trátala como más arriesgada: pide una revisión. En riesgo alto o crítico, pide siempre un Reviewer al terminar, y un Security Reviewer si toca seguridad o datos. El primero de cada uno no gasta presupuesto.
- Sigue con el trabajo autorizado. Detente solo ante una decisión humana, una denegación o un límite.
- Para usar en un rol un modelo superior al suyo, añade a sus instrucciones una línea «` + reasonLabel + ` …».
Modelo de cada rol:`)
	for _, r := range Roles {
		fmt.Fprintf(&b, " %s %s;", r.AgentName(), l.Models[r.ID])
	}
	return strings.TrimSuffix(b.String(), ";") + ".\n"
}

// Request is the line added to each message of the user. inForce is the
// profile of the session, which may be above the one of the message.
func (l Limits) Request(c Classification, inForce Profile) string {
	text := "Perfil de esta solicitud: " + c.String() + "."
	if inForce > c.Profile {
		text += " Rige el de la sesión, que no baja: " + inForce.String() + "."
	}
	return text + " Presupuesto: " + l.BudgetText(inForce) + "."
}

// BudgetText says how many subagents a profile may launch.
func (l Limits) BudgetText(p Profile) string {
	if n := p.Budget(); n > 0 && !l.Disabled {
		return fmt.Sprintf("hasta %d subagentes", n)
	}
	return "sin subagentes"
}
