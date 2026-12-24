package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	inSpanish = regexp.MustCompile(`(?i)[áéíóúñ¿¡«»]|\b(el|la|los|las|una|del|por|para|con|sin|que|está|falta|debe|no se|ya|ninguna|ninguno|aviso|avisos|ruta|perfil|sesión|tarea|tareas|archivo|usa)\b`)
	verb      = regexp.MustCompile(`%(\[\d+\])?[-+#0-9.*]*[a-zA-Z%]`)
)

// both are the literals that hold Spanish on purpose: words that are
// recognized in what the person or Claude writes, the fixed rules, which carry
// their two texts, and the question that comes before any choice of language.
var both = []string{
	"internal/memory/memory.go", "internal/orchestrator/classify.go", "internal/orchestrator/launch.go", "internal/security/rules.go",
	"internal/workflow/workflow.go: á", "internal/workflow/workflow.go: é", "internal/workflow/workflow.go: í",
	"internal/workflow/workflow.go: ó", "internal/workflow/workflow.go: ú", "internal/workflow/workflow.go: ñ",
	"internal/cli/setup.go: Use client-ai in Spanish? / ¿Usar client-ai en español?",
	"internal/cli/setup.go: ninguna", "internal/cli/state.go: sí",
	"internal/shell/shell.go: /tarea", "internal/shell/shell.go: /tareas",
}

// Every text in Spanish goes through T with its English, and both take the
// same arguments. It reads the files of every system, not only this one.
func TestTexts(t *testing.T) {
	calls := 0
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "testenv") {
			return err
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, path, nil, 0)
		if err != nil {
			return err
		}
		name := "internal/" + strings.TrimPrefix(filepath.ToSlash(path), "../")
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if f, ok := x.Fun.(*ast.SelectorExpr); ok && f.Sel.Name == "T" && len(x.Args) == 2 {
					calls++
					en, es := literals(x.Args[0]), literals(x.Args[1])
					if found := inSpanish.FindString(en); found != "" {
						t.Errorf("%s: %q in the English text %q", set.Position(x.Pos()), found, en)
					}
					if a, b := verbs(en), verbs(es); !slices.Equal(a, b) {
						t.Errorf("%s: %q takes %v and %q takes %v", set.Position(x.Pos()), en, a, es, b)
					}
					return false
				}
			case *ast.KeyValueExpr:
				if k, ok := x.Key.(*ast.Ident); ok && strings.EqualFold(k.Name, "es") {
					return false
				}
			case *ast.BasicLit:
				if text := literals(x); inSpanish.MatchString(text) && !slices.Contains(both, name) && !slices.Contains(both, name+": "+text) {
					t.Errorf("%s: %q has no English", set.Position(x.Pos()), text)
				}
			}
			return true
		})
		return nil
	})
	if err != nil || calls < 600 {
		t.Errorf("%d calls to T: %v", calls, err)
	}
}

// literals joins the strings of an expression.
func literals(n ast.Node) (text string) {
	ast.Inspect(n, func(n ast.Node) bool {
		if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
			s, _ := strconv.Unquote(l.Value)
			text += s
		}
		return true
	})
	return text
}

// verbs are the arguments a format takes, in order: with indexes, %[2]s %[1]d
// is the same as %d %s.
func verbs(format string) []string {
	var out []string
	indexed := map[int]string{}
	for _, m := range verb.FindAllStringSubmatch(format, -1) {
		if m[1] == "" {
			out = append(out, m[0])
			continue
		}
		i, _ := strconv.Atoi(strings.Trim(m[1], "[]"))
		indexed[i] = strings.Replace(m[0], m[1], "", 1)
	}
	for i := 1; i <= len(indexed); i++ {
		out = append(out, indexed[i])
	}
	return out
}
