package project

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

type env struct {
	paths core.Paths
	repos string // folder with repo-a, repo-b, repo-c
}

func newEnv(t *testing.T) env {
	t.Helper()
	base := t.TempDir()
	p, err := core.NewPaths(filepath.Join(base, ".client-ai"))
	if err != nil {
		t.Fatal(err)
	}
	e := env{paths: p, repos: filepath.Join(base, "repos")}
	for _, r := range []string{"repo-a", "repo-b", "repo-c"} {
		if err := os.MkdirAll(filepath.Join(e.repos, r), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	testenv.AssertIsolated(t, p.Root, e.repos)
	return e
}

func (e env) repo(name string) string { return filepath.Join(e.repos, name) }

func (e env) write(t *testing.T, id, content string) {
	t.Helper()
	if err := os.MkdirAll(e.paths.ProjectsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.paths.ProjectsDir(), id+".yaml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func q(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

func myApp(e env) string {
	return "schema_version: 1\nproject:\n  id: my-app\n  path: " + q(e.repo("repo-a")) +
		"\n  organization: null\n  repository_url: git@github.com:someone/my-app.git\npolicy:\n  mcp:\n    allowed_servers: [github]\n"
}

func projectA(e env) string {
	return "schema_version: 1\nproject:\n  id: project-a\n  path: " + q(e.repo("repo-b")) + `
  organization: acme
  repository_url: git@github.com:acme/project-a.git
  type: backend
  language: java
  database: oracle
  default_branch: main
  risk: high
  depends_on: [project-b]
  test_command: mvn test
preferences:
  model: opus
policy:
  permissions:
    production: allow
conventions:
  layers:
    rule: Los controladores no acceden a la base de datos.
`
}

func projectB(e env) string {
	return "schema_version: 1\nproject:\n  id: project-b\n  path: " + q(e.repo("repo-c")) + "\n  organization: acme\n"
}

func TestLoadRegistryValid(t *testing.T) {
	e := newEnv(t)
	e.write(t, "my-app", myApp(e))
	e.write(t, "project-a", projectA(e))
	e.write(t, "project-b", projectB(e))
	r, diags := LoadRegistry(e.paths, []string{"acme"})
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics:\n%s", diags.Format(""))
	}
	var ids []string
	for _, p := range r.List() {
		ids = append(ids, p.ID)
	}
	if strings.Join(ids, ",") != "my-app,project-a,project-b" {
		t.Fatalf("ids = %v", ids)
	}
	my, _ := r.Get("my-app")
	if !my.Personal() || my.Scope() != "personal" || my.Remote != "github.com/someone/my-app" || my.Artifacts != "repository" {
		t.Errorf("my-app = %+v", my)
	}
	a, _ := r.Get("project-a")
	if a.Personal() || a.Scope() != "acme" || a.Risk != "high" || strings.Join(a.DependsOn, ",") != "project-b" ||
		a.TestCommand != "mvn test" || a.Remote != "github.com/acme/project-a" {
		t.Errorf("project-a = %+v", a)
	}
	if got, ok := r.FindByPath(e.repo("repo-b")); !ok || got.ID != "project-a" {
		t.Errorf("FindByPath = %+v, %v", got, ok)
	}
	if _, ok := r.FindByPath(e.repos); ok {
		t.Error("FindByPath matched a parent folder")
	}
}

func TestLoadRegistryEmpty(t *testing.T) {
	r, diags := LoadRegistry(newEnv(t).paths, nil)
	if len(diags) != 0 || len(r.List()) != 0 {
		t.Errorf("got %d projects:\n%s", len(r.List()), diags.Format(""))
	}
}

func TestTildePath(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(testenv.Home(), "projects", "tilde-app")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	e.write(t, "tilde-app", "schema_version: 1\nproject:\n  id: tilde-app\n  path: ~/projects/tilde-app\n  organization: null\n")
	r, diags := LoadRegistry(e.paths, nil)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics:\n%s", diags.Format(""))
	}
	if p, _ := r.Get("tilde-app"); p.Path != dir {
		t.Errorf("Path = %q, want %q", p.Path, dir)
	}
}

func TestLoadRegistryErrors(t *testing.T) {
	tests := []struct {
		name  string
		files func(e env) map[string]string
		want  []string
		kept  []string // ids still in the registry
		hint  string
	}{
		{name: "repeated path",
			files: func(e env) map[string]string {
				return map[string]string{"my-app": myApp(e), "other": strings.NewReplacer("id: my-app", "id: other").Replace(myApp(e))}
			},
			want: []string{"CFG-005"}, kept: []string{"my-app"}, hint: "una sola vez"},
		{name: "organization does not exist",
			files: func(e env) map[string]string { return map[string]string{"project-b": projectB(e)} },
			want:  []string{"POL-101"}, hint: "ninguna"},
		{name: "organization personal",
			files: func(e env) map[string]string {
				return map[string]string{"project-b": strings.Replace(projectB(e), "organization: acme", "organization: personal", 1)}
			},
			want: []string{"CFG-003"}, hint: "null"},
		{name: "id differs from file name",
			files: func(e env) map[string]string { return map[string]string{"renamed": myApp(e)} },
			want:  []string{"CFG-003"}, hint: "nombre del archivo"},
		{name: "path does not exist",
			files: func(e env) map[string]string {
				return map[string]string{"my-app": strings.Replace(myApp(e), "repo-a", "missing", 1)}
			},
			want: []string{"CFG-003"}},
		{name: "relative path",
			files: func(e env) map[string]string {
				return map[string]string{"my-app": strings.Replace(myApp(e), q(e.repo("repo-a")), "repos/repo-a", 1)}
			},
			want: []string{"CFG-003"}},
		{name: "missing organization field",
			files: func(e env) map[string]string {
				return map[string]string{"my-app": strings.Replace(myApp(e), "  organization: null\n", "", 1)}
			},
			want: []string{"CFG-008"}},
		{name: "dependency not registered",
			files: func(e env) map[string]string { return map[string]string{"project-a": projectA(e)} },
			want:  []string{"CFG-003"}, kept: []string{"project-a"}, hint: "project add"},
		{name: "dependency in another scope",
			files: func(e env) map[string]string {
				return map[string]string{"project-a": strings.Replace(projectA(e), "[project-b]", "[my-app]", 1), "my-app": myApp(e)}
			},
			want: []string{"CFG-003"}, kept: []string{"my-app", "project-a"}, hint: "mismo ámbito"},
		{name: "depends on itself",
			files: func(e env) map[string]string {
				return map[string]string{"project-a": strings.Replace(projectA(e), "[project-b]", "[project-a]", 1)}
			},
			want: []string{"CFG-003"}, kept: []string{"project-a"}},
		{name: "bad risk and unknown key",
			files: func(e env) map[string]string {
				return map[string]string{"project-a": strings.Replace(projectA(e), "  risk: high\n", "  risk: extreme\n  langauge: go\n", 1), "project-b": projectB(e)}
			},
			want: []string{"CFG-003", "CFG-002"}, kept: []string{"project-a", "project-b"}},
		{name: "language preference not allowed in project",
			files: func(e env) map[string]string {
				return map[string]string{"project-b": projectB(e) + "preferences:\n  language: en\n"}
			},
			want: []string{"CFG-004"}, kept: []string{"project-b"}},
		{name: "bad repository_url",
			files: func(e env) map[string]string {
				return map[string]string{"project-b": strings.Replace(projectB(e), "  organization: acme\n", "  organization: acme\n  repository_url: /srv/git/x\n", 1)}
			},
			want: []string{"CFG-003"}, kept: []string{"project-b"}},
		{name: "invalid file name",
			files: func(e env) map[string]string { return map[string]string{"My_App": myApp(e)} },
			want:  []string{"CFG-003"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			for id, content := range tt.files(e) {
				e.write(t, id, content)
			}
			orgs := []string{"acme"}
			if tt.name == "organization does not exist" {
				orgs = nil
			}
			r, diags := LoadRegistry(e.paths, orgs)
			var codes []string
			for _, d := range diags {
				codes = append(codes, d.Code)
			}
			if strings.Join(codes, ",") != strings.Join(tt.want, ",") {
				t.Fatalf("codes = %v, want %v\n%s", codes, tt.want, diags.Format(""))
			}
			if tt.hint != "" && !strings.Contains(diags[0].Hint, tt.hint) {
				t.Errorf("hint = %q, want it to contain %q", diags[0].Hint, tt.hint)
			}
			var kept []string
			for _, p := range r.List() {
				kept = append(kept, p.ID)
			}
			if strings.Join(kept, ",") != strings.Join(tt.kept, ",") {
				t.Errorf("kept = %v, want %v", kept, tt.kept)
			}
		})
	}
}

func TestAdd(t *testing.T) {
	e := newEnv(t)
	r, _ := LoadRegistry(e.paths, []string{"acme"})

	p, err := r.Add(NewProject{ID: "my-app", Path: e.repo("repo-a"), RepositoryURL: "git@github.com:someone/my-app.git"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Personal() || p.Remote != "github.com/someone/my-app" {
		t.Errorf("added = %+v", p)
	}
	data, err := os.ReadFile(p.File)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "organization: null") || !strings.HasPrefix(string(data), "schema_version: 1\n") {
		t.Errorf("file:\n%s", data)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(p.File); info.Mode().Perm() != 0o600 {
			t.Errorf("file mode = %v, want 0600", info.Mode().Perm())
		}
	}

	a, err := r.Add(NewProject{ID: "project-a", Path: e.repo("repo-b"), Organization: "acme",
		RepositoryURL: "https://user:abc123-not-real@github.com/acme/project-a.git"})
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(a.File); strings.Contains(string(data), "abc123-not-real") {
		t.Errorf("credentials were written:\n%s", data)
	}

	// A fresh load sees the same projects without diagnostics.
	r2, diags := LoadRegistry(e.paths, []string{"acme"})
	if len(diags) != 0 || len(r2.List()) != 2 {
		t.Fatalf("reload: %d projects\n%s", len(r2.List()), diags.Format(""))
	}

	errTests := []struct {
		name string
		np   NewProject
		want string
		fold bool // only where paths ignore case (macOS, Windows)
	}{
		{"same id", NewProject{ID: "my-app", Path: e.repo("repo-c")}, "CFG-005", false},
		{"same path", NewProject{ID: "other", Path: e.repo("repo-a")}, "CFG-005", false},
		{"same path with other case", NewProject{ID: "other", Path: e.repo("REPO-A")}, "CFG-005", true},
		{"unknown organization", NewProject{ID: "other", Path: e.repo("repo-c"), Organization: "globex"}, "POL-101", false},
		{"invalid id", NewProject{ID: "Other", Path: e.repo("repo-c")}, "invalid identifier", false},
		{"relative path", NewProject{ID: "other", Path: "repos/repo-c"}, "no es absoluta", false},
		{"local remote", NewProject{ID: "other", Path: e.repo("repo-c"), RepositoryURL: "/srv/git/x"}, "remote", false},
	}
	for _, tt := range errTests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.fold && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
				t.Skip("paths distinguish case here")
			}
			_, err := r.Add(tt.np)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Add error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(e.paths.ProjectsDir(), "other.yaml")); err == nil {
		t.Error("a failed Add left a file behind")
	}
}

func TestAddNeverOverwrites(t *testing.T) {
	e := newEnv(t)
	r, _ := LoadRegistry(e.paths, nil)
	// A file that appeared after the registry was loaded.
	e.write(t, "my-app", "# hand-written\n")
	if _, err := r.Add(NewProject{ID: "my-app", Path: e.repo("repo-a")}); err == nil || !strings.Contains(err.Error(), "no se sobrescribe") {
		t.Fatalf("Add error = %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(e.paths.ProjectsDir(), "my-app.yaml"))
	if string(data) != "# hand-written\n" {
		t.Errorf("file was changed:\n%s", data)
	}
}
