package workflow

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/3shu/client-ai/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestDocument(t *testing.T) {
	day := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name, task string
		taken      []string
		want       string
	}{
		{"accents", "Migrar la sesión del año, ¡ya!", nil, "migrar-la-sesion-del-ano-ya"},
		{"combining accent", "sesio\u0301n", nil, "sesion"},
		{"only the first line with text", "\n  Uno\nDos", nil, "uno"},
		{"nothing usable", "¿¡…!?", nil, "tarea"},
		{"other alphabet", "修复", nil, "tarea"},
		{"path", "../../etc/passwd", nil, "etc-passwd"},
		{"cut at a word", "Añadir paginacion a la lista de usuarios registrados", nil, "anadir-paginacion-a-la-lista-de-usuarios"},
		{"one long word", strings.Repeat("a", 90), nil, strings.Repeat("a", maxSlug)},
		{"taken", "Uno", []string{"uno", "uno-2"}, "uno-3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := func(slug string) string { return ".client-ai/work/2026-12-22-" + slug + ".md" }
			got := Document(day, tt.task, func(p string) bool {
				return slices.ContainsFunc(tt.taken, func(s string) bool { return path(s) == p })
			})
			if got != path(tt.want) {
				t.Errorf("got %s, want %s", got, path(tt.want))
			}
		})
	}
}

func TestParseCommand(t *testing.T) {
	good := map[string][]string{
		"go test ./...":                       {"go", "test", "./..."},
		"  mvn   test ":                       {"mvn", "test"},
		`go test -run 'A|B$' "un nombre"`:     {"go", "test", "-run", "A|B$", "un nombre"},
		`pytest -k "a and b" --x="c d"`:       {"pytest", "-k", "a and b", "--x=c d"},
		`run ""`:                              {"run", ""},
		`.\gradlew.bat test`:                  {`.\gradlew.bat`, "test"},
		`"C:\Program Files\x\run.exe" C:\a\b`: {`C:\Program Files\x\run.exe`, `C:\a\b`},
		`x --name=ñandú`:                      {"x", "--name=ñandú"},
	}
	for in, want := range good {
		if got, err := ParseCommand(in); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q, %v", in, got, err)
		}
	}
	bad := map[string]string{
		"": "vacío", "  ": "vacío", `""`: "vacío",
		"a && b": "script", "a | b": "script", "a; b": "script", "a > f": "script", "a < f": "script", "a &": "script",
		"echo $HOME": "script", `echo "$HOME"`: "script", "a `b`": "script", "a \"`b`\"": "script", "(a)": "script", "a\nb": "script",
		"pytest test_*.py": "comillas", "ls ~/x": "comillas", `ls a\ b`: "comillas",
		"go test 'x": "sin cerrar", `go test "x`: "sin cerrar",
		"CI=1 go test": "script",
	}
	for in, want := range bad {
		if got, err := ParseCommand(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q, %v; want %s", in, got, err, want)
		}
	}
}

func TestTexts(t *testing.T) {
	all := []string{"explore", "diagnose", "proposal", "specification", "design", "tasks", "plan", "implement", "apply", "verify"}
	g := Guide(all, true)
	if len(g) > MaxGuide || !strings.Contains(g, "specification") || !strings.Contains(g, "diff") {
		t.Errorf("%d bytes:\n%s", len(g), g)
	}
	if strings.Contains(Guide(all, false), "diff") {
		t.Error("a session without a document talks about it")
	}

	doc := Document(time.Now(), strings.Repeat("palabra ", 50), func(string) bool { return false })
	c := Context(1234567, strings.Repeat("ñandú ", 2000), doc)
	if len(c) > MaxContext || !utf8.ValidString(c) || !strings.Contains(c, doc) || !strings.Contains(c, "#1234567") {
		t.Errorf("%d bytes:\n%s", len(c), c)
	}
	if c := Context(3, "x", ""); strings.Contains(c, "ocumento") {
		t.Errorf("no document: %s", c)
	}

	r := Resume(3, doc)
	if !strings.Contains(r, "#3") || !strings.Contains(r, doc) || !strings.Contains(r, "Git") {
		t.Errorf("resume: %s", r)
	}
	if got := Title("\n Una\ttarea \nmás"); got != "Una tarea" {
		t.Errorf("title = %q", got)
	}
}
