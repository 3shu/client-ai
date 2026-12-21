package security

// Rule is a product rule that no layer can change and that admits no
// exception (docs/politicas.md, "Reglas que ninguna capa puede cambiar").
type Rule struct {
	ID   int
	Text string
}

// FixedRules are built into the binary. Enforcement arrives with the
// policy resolver (week 3) and the Claude adapter (week 4).
var FixedRules = []Rule{
	{1, "El agente no accede a producción."},
	{2, "bypassPermissions no se habilita."},
	{3, "El agente no recibe credenciales del host ni el socket de Docker."},
	{4, "El agente no escribe fuera del workspace autorizado."},
	{5, "El agente no lee ni modifica ~/.client-ai/ ni la configuración generada que lo controla."},
	{6, "La memoria de una organización no se lee desde otra ni desde proyectos personales, y viceversa."},
	{7, "La auditoría no se desactiva y no guarda secretos."},
	{8, "Un cambio de alto riesgo exige revisión independiente y aprobación humana."},
	{9, "Ninguna tarea termina sin el paso verify."},
}
