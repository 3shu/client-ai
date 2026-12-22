package orchestrator

import (
	"slices"
	"testing"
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

		{"Corrige una errata en el README", Low, []string{"cambio pequeño"}},
		{"fix a TYPO in the docs", Low, []string{"cambio pequeño"}},
		{"Renombra la función parse a decode", Low, []string{"cambio pequeño"}},
		{"Actualiza el comentario de Load", Low, []string{"cambio pequeño"}},
		{"Implementa los comentarios de los artículos", Medium, nil},
		{"Fix the typo and then add pagination, filters, sorting and an export button to the list of articles in the main page of the site", Medium, nil},

		{"Migrar la tabla de sesiones", High, []string{"migración"}},
		{"Añade autenticación con OAuth", High, []string{"autenticación"}},
		{"ANADE AUTENTICACION", High, []string{"autenticación"}},
		{"autenticacio\u0301n con SSO", High, []string{"autenticación"}},
		{"Review the user permissions", High, []string{"permisos"}},
		{"Integra los pagos", High, []string{"pagos"}},
		{"Borra todos los registros antiguos", High, []string{"borrado de datos"}},
		{"drop the users table", High, []string{"borrado de datos"}},
		{"Borra la línea en blanco", Medium, nil},
		{"encrypt the backups", High, []string{"criptografía"}},
		{"Reescribe el módulo de informes", High, []string{"trabajo amplio"}},
		{"rename Foo across the entire codebase", High, []string{"trabajo amplio"}},
		{"Corrige una errata en el login", High, []string{"autenticación"}},

		{"Migra los pagos al nuevo proveedor", Critical, []string{"pagos", "migración"}},
		{"Despliega en producción", Critical, []string{"producción"}},
		{"check the prod logs", Critical, []string{"producción"}},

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
	}{Unknown: {"medio", 2, ""}, Low: {"bajo", 0, "haiku"}, Medium: {"medio", 2, ""}, High: {"alto", 4, "opus"}, Critical: {"crítico", 6, "opus"}} {
		if p.String() != want.name || p.Budget() != want.budget || p.MainModel() != want.model {
			t.Errorf("%d: %s, %d, %q", p, p, p.Budget(), p.MainModel())
		}
	}
}
