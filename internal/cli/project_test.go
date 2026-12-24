package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/organization"
	"github.com/3shu/client-ai/internal/storage"
)

// gitRepo creates a repository under home/src/name with origin set to
// remote, or without origin when remote is empty.
func gitRepo(t *testing.T, home, name, remote string) string {
	t.Helper()
	dir := filepath.Join(home, "src", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	if remote != "" {
		git("remote", "add", "origin", remote)
	}
	return dir
}

// initAcme runs init with the organization acme and adds globex, so that
// remotes of two organizations can be told apart.
func initAcme(t *testing.T, home string) core.Paths {
	t.Helper()
	if res := runCLI(t, Deps{}, orgArgs(home)...); res.code != 0 {
		t.Fatalf("init: exit %d: %s", res.code, res.err)
	}
	paths, _ := core.NewPaths(filepath.Join(home, ".client-ai"))
	appendFile(t, paths.ConfigFile(), "language: es\n")
	if _, err := organization.Create(paths, "globex", "Globex", []string{"gitlab.com/globex/*"}); err != nil {
		t.Fatal(err)
	}
	return paths
}

func storedProjects(t *testing.T, paths core.Paths) []storage.Project {
	t.Helper()
	s, err := storage.OpenReadOnly(paths.Database())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ps, err := s.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func TestProjectAdd(t *testing.T) {
	tests := []struct {
		name    string
		remote  string
		args    func(repo string) []string
		wantErr string
		wantOut string
		want    *storage.Project // nil: nothing registered
	}{
		{name: "no scope flag never assumes personal",
			args:    func(r string) []string { return []string{"project", "add", r} },
			wantErr: "nunca supone"},
		{name: "both scope flags",
			args:    func(r string) []string { return []string{"project", "add", r, "--personal", "--org", "acme"} },
			wantErr: "solo uno"},
		{name: "personal with an organization's remote",
			remote:  "git@github.com:acme/my-app.git",
			args:    func(r string) []string { return []string{"project", "add", r, "--personal"} },
			wantErr: "ID-203"},
		{name: "remote of another organization",
			remote:  "https://gitlab.com/globex/my-app",
			args:    func(r string) []string { return []string{"project", "add", r, "--org", "acme"} },
			wantErr: "pertenece a la organización globex"},
		{name: "unknown organization",
			args:    func(r string) []string { return []string{"project", "add", r, "--org", "initech"} },
			wantErr: "POL-101"},
		{name: "personal without remote",
			args: func(r string) []string { return []string{"project", "add", r, "--personal"} },
			want: &storage.Project{ID: "my-app"}},
		{name: "personal with a personal remote",
			remote: "git@github.com:someone/my-app.git",
			args:   func(r string) []string { return []string{"project", "add", r, "--personal"} },
			want:   &storage.Project{ID: "my-app", Remote: "github.com/someone/my-app"}},
		{name: "organization, from a subdirectory, with credentials in the remote",
			remote: "https://user:not-a-real-token@github.com/acme/my-app.git",
			args: func(r string) []string {
				sub := filepath.Join(r, "pkg")
				os.Mkdir(sub, 0o700)
				return []string{"project", "add", sub, "--org", "acme", "--id", "api"}
			},
			want: &storage.Project{ID: "api", Organization: "acme", Remote: "github.com/acme/my-app"}},
		{name: "organization with a remote outside its patterns",
			remote:  "git@github.com:someone/my-app.git",
			args:    func(r string) []string { return []string{"project", "add", r, "--org", "acme"} },
			wantOut: "no coincide con ningún patrón de acme",
			want:    &storage.Project{ID: "my-app", Organization: "acme", Remote: "github.com/someone/my-app"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := caseHome(t)
			paths := initAcme(t, home)
			repo := gitRepo(t, home, "my-app", tt.remote)
			res := runCLI(t, Deps{}, tt.args(repo)...)

			if tt.wantErr != "" {
				if res.code == 0 || !strings.Contains(res.err, tt.wantErr) {
					t.Fatalf("exit %d, stderr %q; want an error containing %q", res.code, res.err, tt.wantErr)
				}
				if entries, _ := os.ReadDir(paths.ProjectsDir()); len(entries) > 0 {
					t.Errorf("a failed add left %d files in projects/", len(entries))
				}
				if ps := storedProjects(t, paths); len(ps) > 0 {
					t.Errorf("a failed add stored %+v", ps)
				}
				return
			}
			if res.code != 0 {
				t.Fatalf("exit %d: %s", res.code, res.err)
			}
			if !strings.Contains(res.out, tt.wantOut) {
				t.Errorf("output does not contain %q:\n%s", tt.wantOut, res.out)
			}
			want := *tt.want
			want.Path = repo
			if got := storedProjects(t, paths); !reflect.DeepEqual(got, []storage.Project{want}) {
				t.Errorf("SQLite = %+v, want %+v", got, want)
			}
			data, err := os.ReadFile(filepath.Join(paths.ProjectsDir(), want.ID+".yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "not-a-real-token") {
				t.Errorf("credentials written to the YAML:\n%s", data)
			}
			// globex has no instance on purpose; only the project files matter here.
			for _, d := range validateAllFor(t, paths) {
				if strings.HasPrefix(d.File, paths.ProjectsDir()) {
					t.Errorf("generated project file not valid:\n%v", d)
				}
			}
		})
	}
}

func validateAllFor(t *testing.T, paths core.Paths) core.Diagnostics {
	t.Helper()
	st, err := loadState(Deps{Paths: func() (core.Paths, error) { return paths, nil }})
	if err != nil {
		t.Fatal(err)
	}
	return validateAll(st)
}

func TestProjectAddTwiceAndNotARepository(t *testing.T) {
	home := caseHome(t)
	initAcme(t, home)
	repo := gitRepo(t, home, "my-app", "")
	if res := runCLI(t, Deps{}, "project", "add", repo, "--personal"); res.code != 0 {
		t.Fatalf("first add: %s", res.err)
	}
	res := runCLI(t, Deps{}, "project", "add", repo, "--personal", "--id", "other")
	if res.code == 0 || !strings.Contains(res.err, "CFG-005") {
		t.Errorf("second add of the same path: exit %d, %q", res.code, res.err)
	}

	plain := filepath.Join(home, "plain")
	os.Mkdir(plain, 0o700)
	res = runCLI(t, Deps{}, "project", "add", plain, "--personal")
	if res.code == 0 || !strings.Contains(res.err, "repositorio Git") {
		t.Errorf("add of a plain folder: exit %d, %q", res.code, res.err)
	}
}

func TestProjectAddBeforeInit(t *testing.T) {
	home := caseHome(t)
	repo := gitRepo(t, home, "my-app", "")
	res := runCLI(t, Deps{}, "project", "add", repo, "--personal")
	if res.code == 0 || !strings.Contains(res.err, "client-ai init") {
		t.Fatalf("exit %d, %q", res.code, res.err)
	}
	if _, err := os.Stat(filepath.Join(home, ".client-ai")); err == nil {
		t.Fatal("project add created ~/.client-ai")
	}
}

func TestProjectAddRollsBackWhenSQLiteFails(t *testing.T) {
	home := caseHome(t)
	paths := initAcme(t, home)
	repo := gitRepo(t, home, "my-app", "")
	// A folder where the database should be makes SQLite fail.
	os.Remove(paths.Database())
	os.Mkdir(paths.Database(), 0o700)
	res := runCLI(t, Deps{}, "project", "add", repo, "--personal")
	if res.code == 0 {
		t.Fatal("add succeeded without a database")
	}
	if _, err := os.Stat(filepath.Join(paths.ProjectsDir(), "my-app.yaml")); err == nil {
		t.Fatal("the YAML stayed although SQLite failed")
	}
}

func TestProjectListAndInfo(t *testing.T) {
	home := caseHome(t)
	initAcme(t, home)
	res := runCLI(t, Deps{}, "project", "list")
	if res.code != 0 || !strings.Contains(res.out, "No hay proyectos") {
		t.Fatalf("empty list: exit %d\n%s%s", res.code, res.out, res.err)
	}

	runCLI(t, Deps{}, "project", "add", gitRepo(t, home, "notes", ""), "--personal")
	runCLI(t, Deps{}, "project", "add", gitRepo(t, home, "api", "git@github.com:acme/api.git"), "--org", "acme")

	res = runCLI(t, Deps{}, "project", "list")
	if res.code != 0 {
		t.Fatalf("list: %s", res.err)
	}
	lines := strings.Split(strings.TrimSpace(res.out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[1], "api ") || !strings.Contains(lines[1], "acme") ||
		!strings.HasPrefix(lines[2], "notes ") || !strings.Contains(lines[2], "personal") {
		t.Errorf("list output:\n%s", res.out)
	}

	res = runCLI(t, Deps{}, "project", "info", "api")
	for _, want := range []string{"acme", "github.com/acme/api", "Instancia", "work", filepath.FromSlash("profiles/acme.yaml")} {
		if !strings.Contains(res.out, want) {
			t.Errorf("info does not contain %q:\n%s", want, res.out)
		}
	}
	res = runCLI(t, Deps{}, "project", "info", "nope")
	if res.code == 0 || !strings.Contains(res.err, "no está registrado") {
		t.Errorf("info of a missing project: exit %d, %q", res.code, res.err)
	}
}
