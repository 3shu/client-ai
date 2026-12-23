package orchestrator

import (
	"slices"
	"testing"

	"github.com/3shu/client-ai/internal/i18n"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		text    string
		profile Profile
		signals []string
	}{
		{"", Medium, nil},
		{"   \n", Medium, nil},
		{"sí, sigue", Medium, nil},
		{"Añade un filtro por fecha al listado", Medium, nil},

		{"Corrige una errata en el README", Low, []string{"small change"}},
		{"fix a TYPO in the docs", Low, []string{"small change"}},
		{"Renombra la función parse a decode", Low, []string{"small change"}},
		{"Actualiza el comentario de Load", Low, []string{"small change"}},
		{"Implementa los comentarios de los artículos", Medium, nil},
		{"Fix the typo and then add pagination, filters, sorting and an export button to the list of articles in the main page of the site", Medium, nil},

		{"Migrar la tabla de sesiones", High, []string{"migration"}},
		{"Añade autenticación con OAuth", High, []string{"authentication"}},
		{"ANADE AUTENTICACION", High, []string{"authentication"}},
		{"autenticacio\u0301n con SSO", High, []string{"authentication"}},
		{"Review the user permissions", High, []string{"permissions"}},
		{"Integra los pagos", High, []string{"payments"}},
		{"Borra todos los registros antiguos", High, []string{"data deletion"}},
		{"drop the users table", High, []string{"data deletion"}},
		{"Borra la línea en blanco", Medium, nil},
		{"encrypt the backups", High, []string{"cryptography"}},
		{"Reescribe el módulo de informes", High, []string{"broad work"}},
		{"rename Foo across the entire codebase", High, []string{"broad work"}},
		{"Corrige una errata en el login", High, []string{"authentication"}},

		{"Migra los pagos al nuevo proveedor", Critical, []string{"payments", "migration"}},
		{"Despliega en producción", Critical, []string{"production"}},
		{"check the prod logs", Critical, []string{"production"}},

		// Similar words.
		{"Show the author of each post", Medium, nil},
		{"Añade el autor a la ficha", Medium, nil},
		{"Improve product search and productivity charts", Medium, nil},
		{"Usa el tokenizador nuevo", Medium, nil},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			if got := Classify(tt.text); got.Profile != tt.profile || !slices.Equal(got.Signals, tt.signals) {
				t.Errorf("got %v %v, want %v %v", got.Profile, got.Signals, tt.profile, tt.signals)
			}
		})
	}
}

func TestProfile(t *testing.T) {
	for p, want := range map[Profile]struct {
		name   string
		budget int
		model  string
	}{Unknown: {"medium", 2, ""}, Low: {"low", 0, "haiku"}, Medium: {"medium", 2, ""}, High: {"high", 4, "opus"}, Critical: {"critical", 6, "opus"}} {
		if p.String() != want.name || p.Budget() != want.budget || p.MainModel() != want.model {
			t.Errorf("%d: %s, %d, %q", p, p, p.Budget(), p.MainModel())
		}
	}
}

// Claude and the audit log always get English; the user, their language.
func TestLabels(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	c := Classify("Migra los pagos al nuevo proveedor")
	for lang, want := range map[string]string{i18n.English: "critical (payments, migration)", i18n.Spanish: "crítico (pagos, migración)"} {
		i18n.Set(lang)
		if c.Label() != want || c.String() != "critical (payments, migration)" {
			t.Errorf("%s: %s, %s", lang, c.Label(), c)
		}
	}
	for _, s := range append(append([]signal{}, risks...), broadWork, smallChange) {
		if s.name == "" || s.es == "" {
			t.Errorf("signal without a name: %+v", s)
		}
	}
}
