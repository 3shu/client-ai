package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/policy"
)

var docDate = time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)

func writeFile(t *testing.T, file, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// docHome builds ~/.client-ai with the YAML files of docs/politicas.md,
// taken from the document itself, and the three repositories they name.
func docHome(t *testing.T) (home, root string) {
	t.Helper()
	home = caseHome(t)
	root = filepath.Join(home, ".client-ai")
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "politicas.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	blocks := regexp.MustCompile("(?s)\n### `([a-z/-]+\\.yaml)`\n(.*?)```yaml\n(.*?)```").FindAllStringSubmatch(text, -1)
	if len(blocks) != 10 {
		t.Fatalf("docs/politicas.md has %d example files, want 10", len(blocks))
	}
	for _, b := range blocks {
		writeFile(t, filepath.Join(root, filepath.FromSlash(b[1])), b[3])
	}
	for dir, remote := range map[string]string{
		"projects/my-app":        "git@github.com:mi-usuario/my-app.git",
		"work/company/project-a": "git@github.com:company/project-a.git",
		"work/company/project-b": "git@github.com:company/project-b.git",
	} {
		repo := filepath.Join(home, filepath.FromSlash(dir))
		if err := os.MkdirAll(repo, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", remote}} {
			if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
	}
	return home, root
}

func at(now time.Time) Deps { return Deps{Now: func() time.Time { return now }} }

// resolveDoc resolves a project with task options written as YAML.
func resolveDoc(t *testing.T, id, task string, now time.Time) (*policy.Effective, core.Diagnostics) {
	t.Helper()
	d := at(now)
	st, err := loadState(d)
	if err != nil {
		t.Fatal(err)
	}
	var values *policy.Values
	if task != "" {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(task), &doc); err != nil {
			t.Fatal(err)
		}
		values = policy.NewValues(policy.LayerTask)
		values.Add("tarea", doc.Content[0])
	}
	_, eff, diags, err := loadEffective(context.Background(), d, st, id, "", values, nil)
	if err != nil {
		t.Fatal(err)
	}
	return eff, diags
}

func diagCodes(ds core.Diagnostics) string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Code)
	}
	return strings.Join(out, ",")
}

// The cases of docs/politicas.md, "Conflictos resueltos".
func TestDocumentCases(t *testing.T) {
	docHome(t)
	tests := []struct {
		name, project string
		now           time.Time
		want          map[string]any
		codes         string
	}{
		{"project-a", "project-a", docDate, map[string]any{
			"preferences.model":                 "sonnet",
			"policy.limits.max_parallel_agents": 2,
			"preferences.parallel_agents":       2,
			"policy.permissions.execute":        "deny",
			"policy.permissions.production":     "deny",
			"policy.quality.tests_required":     true,
			"policy.mcp.allowed_servers":        []string{"github"},
			"policy.commands.deny":              []string{"git push --force*", "terraform *"},
			"conventions.commit-format":         "Usar Conventional Commits.",
			"conventions.naming":                "Usar snake_case en los módulos de datos.",
			"conventions.layers":                "Los controladores no acceden a la base de datos.",
		}, "AVI-301,AVI-301,AVI-301,AVI-301,AVI-302,AVI-302,AVI-304"},
		{"my-app", "my-app", docDate, map[string]any{
			"preferences.model":                 "opus",
			"preferences.parallel_agents":       4,
			"policy.limits.max_parallel_agents": 4,
			"policy.mcp.allowed_servers":        []string{"github"},
			"policy.permissions.production":     "deny",
		}, ""},
		{"project-b with the exception", "project-b", docDate, map[string]any{
			"preferences.model": "opus", "policy.limits.max_parallel_agents": 2,
		}, ""},
		{"project-b on the last day", "project-b", time.Date(2027, 3, 31, 23, 59, 0, 0, time.Local), map[string]any{
			"preferences.model": "opus",
		}, ""},
		{"project-b after the exception", "project-b", time.Date(2027, 4, 1, 0, 0, 0, 0, time.Local), map[string]any{
			"preferences.model": "sonnet", "policy.limits.max_parallel_agents": 2,
		}, "AVI-303,AVI-302"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eff, diags := resolveDoc(t, tt.project, "", tt.now)
			if eff == nil {
				t.Fatal(diags)
			}
			for key, want := range tt.want {
				if r, _ := eff.Get(key); !reflect.DeepEqual(r.Value, want) {
					t.Errorf("%s = %v, want %v", key, r.Value, want)
				}
			}
			if got := diagCodes(diags); got != tt.codes {
				t.Errorf("codes = %s, want %s\n%v", got, tt.codes, diags)
			}
		})
	}
}

// "La tarea contra el resto".
func TestDocumentTaskCases(t *testing.T) {
	docHome(t)
	tests := []struct {
		project, task, key string
		want               any
		warning            string // expected at the task; "" means none
	}{
		{"project-a", "preferences: {model: haiku}", "preferences.model", "haiku", ""},
		{"project-a", "preferences: {model: opus}", "preferences.model", "sonnet", "AVI-302"},
		{"project-a", "policy: {limits: {max_parallel_agents: 1}}", "policy.limits.max_parallel_agents", 1, ""},
		{"project-a", "policy: {limits: {max_parallel_agents: 4}}", "policy.limits.max_parallel_agents", 2, "AVI-301"},
		{"project-a", "policy: {permissions: {execute: allow}}", "policy.permissions.execute", "deny", "AVI-301"},
		{"my-app", "policy: {limits: {max_parallel_agents: 6}}", "policy.limits.max_parallel_agents", 4, "AVI-301"},
	}
	for _, tt := range tests {
		t.Run(tt.project+" "+tt.task, func(t *testing.T) {
			eff, diags := resolveDoc(t, tt.project, tt.task, docDate)
			if r, _ := eff.Get(tt.key); r.Value != tt.want {
				t.Errorf("%s = %v, want %v", tt.key, r.Value, tt.want)
			}
			var own core.Diagnostics
			for _, d := range diags {
				if d.File == "tarea" {
					own = append(own, d)
				}
			}
			if got := diagCodes(own); got != tt.warning {
				t.Errorf("task warnings = %q, want %q", got, tt.warning)
			}
		})
	}
}

// "Casos que no se pueden resolver o quedan en silencio".
func TestDocumentUnresolvable(t *testing.T) {
	_, root := docHome(t)
	file := filepath.Join(root, "projects", "project-b.yaml")
	data, _ := os.ReadFile(file)
	writeFile(t, file, string(data)+"policy:\n  models:\n    allowed: [opus]\n  network:\n    allowed_hosts: [example.com]\n")

	eff, diags := resolveDoc(t, "project-b", "", time.Date(2027, 4, 1, 0, 0, 0, 0, time.Local))
	if eff != nil || !strings.Contains(diagCodes(diags), "POL-102") {
		t.Errorf("no model in common: eff = %v, codes = %s", eff, diagCodes(diags))
	}

	security := filepath.Join(root, "organizations", "company", "security.yaml")
	writeFile(t, security, "schema_version: 1\npolicy:\n  permissions:\n    infrastructure: deny\n")
	eff, diags = resolveDoc(t, "project-b", "", docDate)
	if r, _ := eff.Get("policy.network.allowed_hosts"); len(r.Value.([]string)) != 0 || diagCodes(diags) != "AVI-301" {
		t.Errorf("organization silent about network: %v, %s", r.Value, diagCodes(diags))
	}
}

func TestScopesAreIsolated(t *testing.T) {
	_, root := docHome(t)
	before, _ := resolveDoc(t, "my-app", "", docDate)
	company, _ := resolveDoc(t, "project-a", "", docDate)

	// A broken profile only stops its own scope.
	writeFile(t, filepath.Join(root, "profiles", "company.yaml"), "{")
	if eff, diags := resolveDoc(t, "my-app", "", docDate); eff == nil || eff.Hash != before.Hash {
		t.Errorf("the company profile reached a personal project: %v", diags)
	}
	if eff, diags := resolveDoc(t, "project-a", "", docDate); eff != nil || diagCodes(diags) != "CFG-001" {
		t.Errorf("project-a with a broken profile: %v", diags)
	}
	docProfile := "schema_version: 1\npreferences:\n  model: haiku\n  language: es\n  output_format: markdown\n"
	writeFile(t, filepath.Join(root, "profiles", "company.yaml"), docProfile)
	writeFile(t, filepath.Join(root, "profiles", "personal.yaml"), "{")
	if eff, diags := resolveDoc(t, "project-a", "", docDate); eff == nil || eff.Hash != company.Hash {
		t.Errorf("the personal profile reached a company project: %v", diags)
	}

	// Company limits never reach a personal project.
	os.Remove(filepath.Join(root, "profiles", "personal.yaml"))
	before, _ = resolveDoc(t, "my-app", "", docDate)
	writeFile(t, filepath.Join(root, "organizations", "company", "models.yaml"), "schema_version: 1\npolicy:\n  models:\n    allowed: [haiku]\n")
	if eff, _ := resolveDoc(t, "my-app", "", docDate); eff.Hash != before.Hash {
		t.Error("the company policy reached a personal project")
	}

	// Without its remote patterns a company repository could pass as personal.
	writeFile(t, filepath.Join(root, "organizations", "company", "policy.yaml"), "{")
	if eff, diags := resolveDoc(t, "my-app", "", docDate); eff != nil || !diags.HasErrors() {
		t.Error("an organization with errors did not stop the identification")
	}
}

func TestForeignException(t *testing.T) {
	_, root := docHome(t)
	file := filepath.Join(root, "organizations", "company", "policy.yaml")
	data, _ := os.ReadFile(file)
	for project, want := range map[string]string{"my-app": "POL-103", "not-here": ""} {
		writeFile(t, file, strings.Replace(string(data), "project: project-b", "project: "+project, 1))
		st, err := loadState(Deps{})
		if err != nil {
			t.Fatal(err)
		}
		if got := diagCodes(st.diags); got != want {
			t.Errorf("exception for %s: %q, want %q", project, got, want)
		}
		if eff, _ := resolveDoc(t, "project-a", "", docDate); (eff == nil) != (want != "") {
			t.Errorf("exception for %s: policy = %v", project, eff)
		}
	}
}

func TestConfigShow(t *testing.T) {
	home, root := docHome(t)
	writeFile(t, filepath.Join(root, "projects", "broken.yaml"), "{") // another project
	before := snapshot(t, home)
	d := at(docDate)

	byID := runCLI(t, d, "config", "show", "project-a")
	if byID.code != 0 {
		t.Fatalf("exit %d: %s", byID.code, byID.err)
	}
	for _, want := range []string{"project-a (company)", "sonnet", "organizations/company/policy.yaml", "Usar Conventional Commits.",
		"AVI-301", "AVI-304", "bypassPermissions no se habilita.", "Hash"} {
		if !strings.Contains(byID.out, want) {
			t.Errorf("output lacks %q:\n%s", want, byID.out)
		}
	}
	t.Chdir(filepath.Join(home, "work", "company", "project-a"))
	if byDir := runCLI(t, d, "config", "show"); byDir.code != 0 || byDir.out != byID.out {
		t.Errorf("by folder: exit %d\n%s%s", byDir.code, byDir.out, byDir.err)
	}

	want := `Modelo: sonnet

  Pedido:     opus     projects/project-a.yaml
  Descartado: haiku    profiles/company.yaml (menor precedencia)
  Límite:     haiku, sonnet    organizations/company/models.yaml
  Ajuste:     opus no está autorizado; se usa el permitido más cercano
`
	for _, key := range []string{"model", "preferences.model"} {
		if res := runCLI(t, d, "config", "show", "project-a", "--key", key); res.code != 0 || res.out != want {
			t.Errorf("--key %s: exit %d\n%s%s", key, res.code, res.out, res.err)
		}
	}
	for key, text := range map[string]string{"limits.max_parallel_agents": ": 2", "conventions.naming": "snake_case", "naming": "snake_case",
		"models_by_role.explorer": ": haiku", "models_by_role.tester": "sin efecto"} {
		if res := runCLI(t, d, "config", "show", "project-a", "--key", key); res.code != 0 || !strings.Contains(res.out, text) {
			t.Errorf("--key %s: exit %d\n%s%s", key, res.code, res.out, res.err)
		}
	}
	if res := runCLI(t, d, "config", "show", "project-a", "--key", "modle"); res.code == 0 || !strings.Contains(res.err, "¿Quisiste decir model?") {
		t.Errorf("unknown key: exit %d, %s", res.code, res.err)
	}
	if res := runCLI(t, d, "config", "show", "nope"); res.code == 0 || !strings.Contains(res.err, "ID-202") || res.out != "" {
		t.Errorf("unknown project: exit %d\n%s%s", res.code, res.out, res.err)
	}
	if res := runCLI(t, d, "config", "show", "project-b"); res.code != 0 || strings.Contains(res.out, "AVI-") {
		t.Errorf("project-b: exit %d\n%s%s", res.code, res.out, res.err)
	}
	if after := snapshot(t, home); !reflect.DeepEqual(after, before) {
		t.Error("config show changed files")
	}
}
