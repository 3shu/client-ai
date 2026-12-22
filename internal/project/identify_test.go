package project

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// doc is a project file for repo; url "" leaves repository_url out.
func doc(e env, id, repo, org, url string) string {
	s := "schema_version: 1\nproject:\n  id: " + id + "\n  path: " + q(e.repo(repo)) + "\n  organization: " + org + "\n"
	if url != "" {
		s += "  repository_url: " + url + "\n"
	}
	return s
}

func TestIdentify(t *testing.T) {
	const (
		mine = "git@github.com:someone/app.git"
		acme = "git@github.com:acme/app.git"
	)
	tests := []struct {
		name   string
		remote string // origin of repo-a
		files  func(e env) map[string]string
		id     string // "" identifies by folder
		want   string // project id
		code   string
		text   string // in the message or hint
	}{
		{name: "path and remote match", remote: mine,
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", "https://github.com/someone/app")}
			},
			want: "app"},
		{name: "by id", id: "app", remote: acme,
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "acme", acme)}
			},
			want: "app"},
		{name: "no repository_url and no remote",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", "")}
			},
			want: "app"},
		{name: "a local path is not a network remote", remote: "../origin.git",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", "")}
			},
			want: "app"},
		{name: "remote differs", remote: "git@github.com:someone/other.git",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", mine)}
			},
			code: "ID-201", text: "github.com/someone/other"},
		{name: "remote added after registering", remote: mine,
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", "")}
			},
			code: "ID-201"},
		{name: "remote removed after registering",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", mine)}
			},
			code: "ID-201"},
		{name: "not registered", remote: mine,
			files: func(e env) map[string]string { return nil },
			code:  "ID-202", text: "client-ai project add"},
		{name: "not registered and a project file has errors", remote: mine,
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "missing", "null", mine)}
			},
			code: "ID-202", text: "client-ai config validate"},
		{name: "unknown id", id: "nope",
			files: func(e env) map[string]string { return nil },
			code:  "ID-202", text: "client-ai project list"},
		{name: "by id, its file has errors", id: "app",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "missing", "null", "")}
			},
			code: "CFG-003"},
		{name: "personal, the real remote belongs to an organization", remote: acme,
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", mine)}
			},
			code: "ID-203", text: "acme"},
		{name: "personal, repository_url belongs to an organization", remote: mine,
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", acme)}
			},
			code: "ID-203", text: "acme"},
		{name: "personal, organization remote in another case", remote: "git@github.com:ACME/app.git",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", "git@github.com:ACME/app.git")}
			},
			code: "ID-203"},
		{name: "remote of another organization", remote: "git@gitlab.com:globex/app.git",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "acme", "git@gitlab.com:globex/app.git")}
			},
			code: "ID-203", text: "globex"},
		{name: "repeated path stops the first", id: "app",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", ""), "zeta": doc(e, "zeta", "repo-a", "acme", "")}
			},
			code: "CFG-005"},
		{name: "repeated path stops the second", id: "zeta",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", ""), "zeta": doc(e, "zeta", "repo-a", "acme", "")}
			},
			code: "CFG-005"},
		{name: "repeated path by folder",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", ""), "zeta": doc(e, "zeta", "repo-a", "acme", "")}
			},
			code: "CFG-005"},
		{name: "errors in its own file",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", "") + "policy:\n  limits:\n    max_agents: 1\n"}
			},
			code: "CFG-002"},
		{name: "errors in another project do not matter",
			files: func(e env) map[string]string {
				return map[string]string{"app": doc(e, "app", "repo-a", "null", ""), "bad": "schema_version: 9\n", "worse": "{"}
			},
			want: "app"},
		{name: "path is a subfolder of another project", id: "sub",
			files: func(e env) map[string]string {
				os.Mkdir(filepath.Join(e.repo("repo-a"), "sub"), 0o700)
				return map[string]string{"app": doc(e, "app", "repo-a", "null", ""), "sub": doc(e, "sub", "repo-a/sub", "acme", "")}
			},
			code: "ID-202"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			git(t, e.repo("repo-a"), "init", "-q")
			if tt.remote != "" {
				git(t, e.repo("repo-a"), "remote", "add", "origin", tt.remote)
			}
			for id, content := range tt.files(e) {
				e.write(t, id, content)
			}
			r, _ := LoadRegistry(e.paths, []string{"acme", "globex"})
			dir := filepath.Join(e.repo("repo-a"), "pkg")
			os.Mkdir(dir, 0o700)
			check(t, r, tt.id, dir, tt.want, tt.code, tt.text)
		})
	}
}

func check(t *testing.T, r *Registry, id, dir, want, code, text string) {
	t.Helper()
	patterns := map[string][]string{"acme": {"github.com/acme/*"}, "globex": {"gitlab.com/globex/*"}}
	p, diags, err := r.Identify(context.Background(), ExecGit{}, patterns, id, dir)
	if err != nil {
		t.Fatal(err)
	}
	if code == "" {
		if len(diags) > 0 || p.ID != want {
			t.Fatalf("project = %q, want %q\n%v", p.ID, want, diags)
		}
		return
	}
	if (p.ID != "") != (code == core.CodeRemoteMismatch) {
		t.Errorf("project %q with %s: only ID-201 can be confirmed", p.ID, code)
	}
	if len(diags) != 1 || diags[0].Code != code || diags[0].Severity != core.SeverityError {
		t.Fatalf("diagnostics = %v, want one %s", diags, code)
	}
	if !strings.Contains(diags[0].Msg+diags[0].Hint, text) {
		t.Errorf("message lacks %q:\n%v", text, diags)
	}
}

func TestIdentifyWorktree(t *testing.T) {
	e := newEnv(t)
	main := e.repo("repo-a")
	git(t, main, "init", "-q")
	git(t, main, "commit", "-q", "--allow-empty", "-m", "first")
	git(t, main, "remote", "add", "origin", "git@github.com:acme/app.git")
	tree := filepath.Join(e.repos, "tree")
	git(t, main, "worktree", "add", "-q", tree)

	r, _ := LoadRegistry(e.paths, []string{"acme"})
	check(t, r, "", tree, "", "ID-202", "")
	e.write(t, "app", doc(e, "app", "repo-a", "acme", "git@github.com:acme/app.git"))
	r, _ = LoadRegistry(e.paths, []string{"acme"})
	check(t, r, "", tree, "app", "", "")
}

func TestIdentifyOutsideRepository(t *testing.T) {
	e := newEnv(t)
	e.write(t, "app", doc(e, "app", "repo-a", "null", ""))
	r, _ := LoadRegistry(e.paths, nil)
	check(t, r, "", e.repo("repo-b"), "", "ID-202", "repositorio Git")
	check(t, r, "app", "", "", "ID-202", "repositorio Git")
}
