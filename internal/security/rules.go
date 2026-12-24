package security

import "github.com/3shu/client-ai/internal/i18n"

// Rule is a product rule that no layer can change and that admits no
// exception (docs/politicas.md, "Reglas que ninguna capa puede cambiar").
type Rule struct {
	ID int
	En string // the one Claude reads
	Es string
}

// Text is the rule for the user.
func (r Rule) Text() string { return i18n.T(r.En, r.Es) }

// FixedRules are built into the binary. Enforcement arrives with the
// policy resolver (week 3) and the Claude adapter (week 4).
var FixedRules = []Rule{
	{1, "The agent does not access production.", "El agente no accede a producción."},
	{2, "bypassPermissions is never enabled.", "bypassPermissions no se habilita."},
	{3, "The agent does not receive credentials of the host or the Docker socket.", "El agente no recibe credenciales del host ni el socket de Docker."},
	{4, "The agent does not write outside the authorized workspace.", "El agente no escribe fuera del workspace autorizado."},
	{5, "The agent does not read or change ~/.client-ai/ or the generated configuration that controls it.", "El agente no lee ni modifica ~/.client-ai/ ni la configuración generada que lo controla."},
	{6, "The memory of an organization is not read from another one or from personal projects, and vice versa.", "La memoria de una organización no se lee desde otra ni desde proyectos personales, y viceversa."},
	{7, "The audit log is not disabled and holds no secrets.", "La auditoría no se desactiva y no guarda secretos."},
	{8, "A high-risk change requires an independent review and human approval.", "Un cambio de alto riesgo exige revisión independiente y aprobación humana."},
	{9, "No task ends without the verify step.", "Ninguna tarea termina sin el paso verify."},
}
