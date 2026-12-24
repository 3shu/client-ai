// Package orchestrator decides how much a task may consume: its risk
// profile, how many subagents it may launch and with which models. It holds
// pure functions; internal/claude translates them and internal/storage counts.
// It reads the effective policy through its callers and cannot change it.
package orchestrator

import (
	"slices"
	"strings"
	"unicode"

	"github.com/3shu/client-ai/internal/i18n"
)

// Profile is the risk of a task. A session's profile only goes up.
type Profile int

const (
	Unknown Profile = iota // nothing classified yet; it is treated as Medium
	Low
	Medium
	High
	Critical
)

// String is the name for Claude and for the audit log, always in English.
func (p Profile) String() string {
	switch p {
	case Low:
		return "low"
	case High:
		return "high"
	case Critical:
		return "critical"
	}
	return "medium"
}

// Label is the name for the user.
func (p Profile) Label() string {
	switch p {
	case Low:
		return i18n.T("low", "bajo")
	case High:
		return i18n.T("high", "alto")
	case Critical:
		return i18n.T("critical", "crítico")
	}
	return i18n.T("medium", "medio")
}

// Budget is how many subagents each request may launch.
func (p Profile) Budget() int {
	switch p {
	case Low:
		return 0
	case High:
		return 4
	case Critical:
		return 6
	}
	return 2
}

// MainModel is the model preferred for the main session, or "" to keep the
// configured one.
func (p Profile) MainModel() string {
	switch p {
	case Low:
		return "haiku"
	case High, Critical:
		return "opus"
	}
	return ""
}

// Classification says how risky a text is and which signals decided it. It
// never keeps the text.
type Classification struct {
	Profile Profile
	Signals []string // their names in English
}

// String is for Claude, always in English.
func (c Classification) String() string { return withSignals(c.Profile.String(), c.Signals) }

// Label is for the user.
func (c Classification) Label() string {
	var names []string
	for _, name := range c.Signals {
		for _, s := range append([]signal{broadWork, smallChange}, risks...) {
			if s.name == name {
				names = append(names, i18n.T(s.name, s.es))
			}
		}
	}
	return withSignals(c.Profile.Label(), names)
}

func withSignals(profile string, names []string) string {
	if len(names) == 0 {
		return profile
	}
	return profile + " (" + strings.Join(names, ", ") + ")"
}

const (
	signalProduction = "production"
	maxSmallWords    = 15 // a longer request is not an evident small change
)

// The signals that several patterns share.
var (
	broadWork   = signal{name: "broad work", es: "trabajo amplio"}
	smallChange = signal{name: "small change", es: "cambio pequeño"}
)

// signal matches one of words or, when after is set, one of words followed
// closely by one of after. Words are written without accents.
type signal struct {
	name  string
	es    string // the name in Spanish
	words string
	after string
}

const (
	deletes = "borrar borra borre eliminar elimina elimine purgar purga delete deletes deleting remove drop truncate purge wipe"
	records = "datos data tabla tablas table tables registro registros records rows filas usuarios users cuentas accounts database bd db"
)

var (
	risks = []signal{
		{name: "authentication", es: "autenticación", words: "auth authentication authenticate autenticacion autenticar autentica oauth oauth2 oidc sso saml jwt login logins contrasena contrasenas password passwords credencial credenciales credential credentials"},
		{name: "permissions", es: "permisos", words: "permiso permisos permission permissions autorizacion autorizar authorization authorize rbac acl"},
		{name: "payments", es: "pagos", words: "pago pagos payment payments cobro cobros reembolso reembolsos refund refunds facturacion billing"},
		{name: "migration", es: "migración", words: "migracion migraciones migrar migra migre migration migrations migrate migrating"},
		{name: "data deletion", es: "borrado de datos", words: deletes, after: records},
		{name: "cryptography", es: "criptografía", words: "criptografia cryptography cifrar cifra cifrado descifrar encriptar encripta encriptacion encrypt encryption decrypt decryption tls"},
		{name: signalProduction, es: "producción", words: "produccion production prod"},
	}
	broad = []signal{
		{words: "reescribir reescribe rewrite redisenar redisena redesign rearchitect"},
		{words: "todo toda entire whole", after: "repositorio repo repository proyecto project codebase codigo aplicacion app application sistema system"},
	}
	small = []signal{
		{words: "errata erratas typo typos ortografia spelling renombrar renombra rename"},
		{words: "un el este a the this", after: "comentario comment"},
	}
)

// Classify applies fixed rules to a request in Spanish or English. It is not
// a security control: a dangerous task described with other words is Medium.
func Classify(text string) Classification {
	words := split(text)
	var found []string
	for _, s := range risks {
		if s.in(words) {
			found = append(found, s.name)
		}
	}
	in := func(s signal) bool { return s.in(words) }
	switch {
	case len(found) > 1 || slices.Contains(found, signalProduction):
		return Classification{Critical, found}
	case len(found) == 1:
		return Classification{High, found}
	case slices.ContainsFunc(broad, in):
		return Classification{High, []string{broadWork.name}}
	case len(words) <= maxSmallWords && slices.ContainsFunc(small, in):
		return Classification{Low, []string{smallChange.name}}
	}
	return Classification{Profile: Medium}
}

func (s signal) in(words []string) bool {
	first, after := strings.Fields(s.words), strings.Fields(s.after)
	for i, w := range words {
		if !slices.Contains(first, w) {
			continue
		}
		if len(after) == 0 {
			return true
		}
		for _, next := range words[i+1 : min(i+5, len(words))] {
			if slices.Contains(after, next) {
				return true
			}
		}
	}
	return false
}

var unaccent = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n")

// split returns the words in lowercase and without accents, also the ones
// written as a separate combining mark.
func split(text string) []string {
	text = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, unaccent.Replace(strings.ToLower(text)))
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}
