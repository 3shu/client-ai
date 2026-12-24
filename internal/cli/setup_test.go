package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/policy"
)

func answers(lines ...string) Deps {
	d := terminal("")
	d.In = bufio.NewReader(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	return d
}

func setUp(d Deps) (string, error) {
	var out bytes.Buffer
	err := setup(context.Background(), d, &out)
	return out.String(), err
}

// newcomer has the two instances and one repository, and no client-ai.
func newcomer(t *testing.T, remote string) (home string, paths core.Paths) {
	t.Helper()
	home = caseHome(t)
	t.Setenv("GOMODCACHE", filepath.Join(home, "go", "pkg", "mod"))
	t.Setenv("GOCACHE", filepath.Join(home, "gocache"))
	t.Chdir(gitRepo(t, home, "my-app", remote))
	paths, err := core.NewPaths(filepath.Join(home, ".client-ai"))
	if err != nil {
		t.Fatal(err)
	}
	return home, paths
}

// untouched checks that nothing changes in the instances or the repositories.
// The go command writes its own telemetry in the rest of the home folder.
func untouched(t *testing.T, home string) (check func()) {
	t.Helper()
	dirs := []string{".claude", ".claude-work", "src"}
	var before []map[string]fileState
	for _, dir := range dirs {
		before = append(before, snapshot(t, filepath.Join(home, dir)))
	}
	return func() {
		t.Helper()
		for i, dir := range dirs {
			if d := diffSnapshots(before[i], snapshot(t, filepath.Join(home, dir))); len(d) != 0 {
				t.Errorf("changed: %v", d)
			}
		}
	}
}

// item is a value of a profile, or nil.
func item(t *testing.T, paths core.Paths, scope, key string) any {
	t.Helper()
	v, diags := policy.LoadProfile(filepath.Join(paths.ProfilesDir(), scope+".yaml"))
	if len(diags) != 0 {
		t.Fatal(diags)
	}
	return v.Items[key].Data
}

// own is a value in the file of a project, or nil.
func own(t *testing.T, id, key string) any {
	t.Helper()
	st, err := loadState(Deps{})
	if err != nil || len(st.diags) != 0 {
		t.Fatal(err, st.diags)
	}
	p, ok := st.registry.Get(id)
	if !ok {
		t.Fatalf("%s is not registered", id)
	}
	v := policy.NewValues(policy.LayerProject)
	v.Add(p.File, p.Root)
	return v.Items[key].Data
}

// everything are the answers of a first time, with a company.
func everything(home string) []string {
	return []string{"s", "", "s", "acme", "github.com/acme/*", filepath.Join(home, ".claude-work"), "personal", "1", "go node", "s"}
}

func TestSetupFromNothing(t *testing.T) {
	home, paths := newcomer(t, "git@github.com:me/my-app.git")
	check := untouched(t, home)
	out, err := setUp(answers(everything(home)...))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cfg, diags := core.LoadConfig(paths.ConfigFile())
	if diags.HasErrors() || cfg.Language != "es" {
		t.Fatalf("config = %+v, %v", cfg, diags)
	}
	if inst, _ := cfg.InstanceFor("acme"); inst.ConfigDir != filepath.Join(home, ".claude-work") {
		t.Errorf("acme uses %+v", inst)
	}
	if inst, _ := cfg.InstanceFor("personal"); inst.ConfigDir != filepath.Join(home, ".claude") {
		t.Errorf("personal uses %+v", inst)
	}
	for key, want := range map[string]string{
		"preferences.language":                    "es",
		"policy.permissions.execute":              "allow",
		"policy.network.allowed_hosts":            "proxy.golang.org sum.golang.org registry.npmjs.org",
		"policy.workspace.additional_directories": strings.Join([]string{filepath.Join(home, "go", "pkg", "mod"), filepath.Join(home, "gocache"), "~/.npm"}, " "),
	} {
		if got := item(t, paths, "personal", key); got != nil {
			t.Errorf("%s reached the profile: %v", key, got)
		}
		got := own(t, "my-app", key)
		if l, ok := got.([]string); ok {
			got = strings.Join(l, " ")
		}
		if got != want {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	if got := item(t, paths, "acme", "preferences.language"); got != nil {
		t.Errorf("the language reached the company: %v", got)
	}
	st, err := loadState(Deps{})
	if err != nil || len(st.diags) != 0 {
		t.Fatal(err, st.diags)
	}
	if p, ok := st.registry.Get("my-app"); !ok || p.Scope() != "personal" {
		t.Errorf("project = %+v, %v", p, ok)
	}
	check()
	// The second time there is nothing to ask.
	if out, err := setUp(answers()); err != nil || out != "" {
		t.Errorf("asked again: %v\n%s", err, out)
	}
}

// Wherever the person leaves, or if the repository is not trusted, there is
// nothing written.
func TestSetupCancelled(t *testing.T) {
	home, paths := newcomer(t, "")
	all := everything(home)
	check := untouched(t, home)
	for n := range all {
		d := terminal("")
		text := ""
		if n > 0 {
			text = strings.Join(all[:n], "\n") + "\n"
		}
		d.In = bufio.NewReader(strings.NewReader(text))
		if out, err := setUp(d); !errors.Is(err, errCancelled) {
			t.Errorf("after %d answers: %v\n%s", n, err, out)
		}
	}
	if _, err := setUp(answers(append(all[:len(all)-1:len(all)-1], "n")...)); !errors.Is(err, errCancelled) {
		t.Errorf("not trusted: %v", err)
	}
	check()
	if fileExists(paths.Root) {
		t.Error("client-ai was configured")
	}
}

func TestSetupCorrectsAnswers(t *testing.T) {
	home, paths := newcomer(t, "")
	personal, work := filepath.Join(home, ".claude"), filepath.Join(home, ".claude-work")
	out, err := setUp(answers("", "relative", filepath.Join(home, "missing"), "~/.claude",
		"y", "personal", "Bad Id", "acme", "https://github.com/acme", "github.com/acme/*", personal, work,
		"mars", "work", "acme", "y"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := own(t, "my-app", "preferences.language"); got != "en" {
		t.Errorf("language = %v", got)
	}
	if got := own(t, "my-app", "policy.permissions.execute"); got != nil {
		t.Errorf("a repository of an organization has execute = %v", got)
	}
	if got := item(t, paths, "acme", "preferences.language"); got != nil {
		t.Errorf("language of acme = %v", got)
	}
}

// Without a sandbox nothing would contain a command that is not asked about.
func TestSetupWithoutSandbox(t *testing.T) {
	_, paths := newcomer(t, "")
	d := answers("", "", "n", "personal", "y")
	d.Sandbox = func() platform.SandboxInfo { return platform.SandboxInfo{} }
	out, err := setUp(d)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// project add is not translated yet.
	asked, _, _ := strings.Cut(strings.Replace(out, "¿Usar client-ai en español?", "", 1), "Registrado")
	if found := spanish.FindString(asked); found != "" {
		t.Errorf("%q in English:\n%s", found, asked)
	}
	if got := item(t, paths, "personal", "policy.permissions.execute"); got != nil {
		t.Errorf("execute = %v", got)
	}
	if got := own(t, "my-app", "policy.permissions.execute"); got != "ask" {
		t.Errorf("execute of the repository = %v", got)
	}
}

func TestSetupOutsideARepository(t *testing.T) {
	home, paths := newcomer(t, "")
	t.Chdir(home)
	if out, err := setUp(answers(everything(home)...)); err == nil || out != "" {
		t.Errorf("%v\n%s", err, out)
	}
	if fileExists(paths.Root) {
		t.Error("client-ai was configured")
	}
}

// What an interrupted or old configuration already has stays as it is.
func TestSetupHalfway(t *testing.T) {
	_, paths := startHome(t)
	const mine = "schema_version: 1\n# mine\npolicy:\n  permissions:\n    execute: deny\n"
	file := filepath.Join(paths.ProfilesDir(), "personal.yaml")
	writeFile(t, file, mine)
	if err := os.Remove(paths.ConfigFile()); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repoDir(t, paths, "mine")) // registered, so nothing else is asked
	if out, err := setUp(answers("s", "", "n")); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, _ := os.ReadFile(file); string(got) != mine+"preferences:\n  language: es\n" {
		t.Errorf("profile:\n%s", got)
	}
}

// Whoever has a configuration is asked only for the language, once per scope.
func TestSetupLanguageOfEachScope(t *testing.T) {
	_, paths := startHome(t)
	setLanguage(t, paths, "personal", "")
	setLanguage(t, paths, "acme", "")
	for _, x := range []struct{ repo, scope, answer, want string }{{"mine", "personal", "s", "es"}, {"api", "acme", "", "en"}} {
		t.Chdir(repoDir(t, paths, x.repo))
		if out, err := setUp(answers(x.answer)); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := item(t, paths, x.scope, "preferences.language"); got != x.want {
			t.Errorf("%s = %v", x.scope, got)
		}
		if out, err := setUp(answers()); err != nil || out != "" {
			t.Errorf("%s: asked again: %v\n%s", x.scope, err, out)
		}
	}
}

func TestSetupRegistersTheRepository(t *testing.T) {
	for _, tt := range []struct {
		name, remote, id, scope string
		answers                 []string
	}{
		{"personal", "git@github.com:me/x.git", "new", "personal", []string{"personal", "s", "1", "", "s"}},
		{"by number", "", "new", "acme", []string{"2", "acme", "s", "s"}},
		{"of the company by its remote", "git@github.com:acme/x.git", "new", "acme", []string{"s", "s"}},
		{"name taken", "", "other", "personal", []string{"personal", "api", "other", "s", "1", "", "s"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home, _ := startHome(t)
			dir := "new"
			if tt.id == "other" {
				dir = filepath.Join("copy", "api")
			}
			t.Chdir(gitRepo(t, home, dir, tt.remote))
			out, err := setUp(answers(tt.answers...))
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			st, err := loadState(Deps{})
			if err != nil {
				t.Fatal(err)
			}
			if p, ok := st.registry.Get(tt.id); !ok || p.Scope() != tt.scope {
				t.Errorf("project = %+v, %v", p, ok)
			}
		})
	}
}

// Each new repository chooses its language and what its commands can do. Nothing
// comes from the profile or from another repository, nor changes them.
func TestSetupKeepsRepositoriesApart(t *testing.T) {
	home, paths := startHome(t)
	t.Setenv("GOMODCACHE", filepath.Join(home, "go", "pkg", "mod"))
	t.Setenv("GOCACHE", filepath.Join(home, "gocache"))
	const profile = "schema_version: 1\npolicy:\n  permissions:\n    execute: allow\n  network:\n    allowed_hosts: [example.com]\npreferences:\n  language: es\n"
	file := filepath.Join(paths.ProfilesDir(), "personal.yaml")
	writeFile(t, file, profile)
	for _, x := range []struct {
		repo    string
		answers []string
	}{
		{"one", []string{"personal", "s", "1", "node", "s"}},
		{"two", []string{"personal", "n", "maybe", "2", "other", "go", "y"}},
		{"three", []string{"work", "joml", "n", "ask", "", "y"}},
		{"four", []string{"work", "acme", "s", "s"}},
		{"five", []string{"work", "acme", "n", "y"}},
	} {
		t.Chdir(gitRepo(t, home, x.repo, ""))
		if out, err := setUp(answers(x.answers...)); err != nil {
			t.Fatalf("%s: %v\n%s", x.repo, err, out)
		}
	}
	for repo, want := range map[string]string{
		"mine":  "es allow [example.com]", // from before: it follows its profile
		"one":   "es allow [registry.npmjs.org]",
		"two":   "en ask [proxy.golang.org sum.golang.org]",
		"three": "en ask []",
		"four":  "es ask []",
		"five":  "en ask []",
	} {
		st, err := loadState(Deps{})
		if err != nil {
			t.Fatal(err)
		}
		p, eff, diags, err := loadEffective(context.Background(), Deps{}, st, repo, "", nil, nil)
		if err != nil || len(diags) != 0 {
			t.Fatal(err, diags)
		}
		value := func(key string) any { r, _ := eff.Get(key); return r.Value }
		if got := fmt.Sprint(value("preferences.language"), " ", value("policy.permissions.execute"), " ", value("policy.network.allowed_hosts")); got != want {
			t.Errorf("%s = %s, want %s", p.ID, got, want)
		}
		if lang, _, _ := strings.Cut(want, " "); i18n.T("en", "es") != lang {
			t.Errorf("%s does not speak %s", repo, lang)
		}
	}
	if got := readFile(t, file); got != profile {
		t.Errorf("the profile changed:\n%s", got)
	}
}

// A repository that is not registered always asks personal or work, and the name
// of the work, whatever was answered before. Only an organization has its own
// Claude Code; any other name is a label of the personal one.
func TestSetupAsksTheNameOfTheWork(t *testing.T) {
	home, paths := startHome(t)
	appendFile(t, paths.ConfigFile(), "labels:\n  acme: office\n") // of an older version
	for _, x := range []struct{ repo, name, scope, label, dir string }{
		{"one", "acme", "acme", "", ".claude-work"},
		{"two", "ACME", "acme", "", ".claude-work"},
		{"three", "joml", "personal", "joml", ".claude"},
		{"four", "joml", "personal", "joml", ".claude"},
		{"five", "work", "personal", "work", ".claude"},
	} {
		t.Chdir(gitRepo(t, home, x.repo, ""))
		lines := []string{"2", "two words", "personal", x.name, "s"}
		if x.label != "" { // the organization decides about its commands
			lines = append(lines, "1", "")
		}
		out, err := setUp(answers(append(lines, "s")...))
		if err != nil {
			t.Fatalf("%s: %v\n%s", x.repo, err, out)
		}
		shown := x.label
		if shown == "" {
			shown = x.scope
		}
		for _, want := range []string{"  1. personal\n  2. trabajo\nNúmero", "trabajo · " + shown + " usa el Claude Code de " + filepath.Join("~", x.dir) + "\n"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: %q is missing:\n%s", x.repo, want, out)
			}
		}
		if strings.Contains(out, "office") {
			t.Errorf("%s: the old name is still there:\n%s", x.repo, out)
		}
		st, err := loadState(Deps{})
		if err != nil || len(st.diags) != 0 {
			t.Fatal(err, st.diags)
		}
		if p, _ := st.registry.Get(x.repo); p.Scope() != x.scope || p.Label != x.label {
			t.Errorf("%s: %s, %q", x.repo, p.Scope(), p.Label)
		}
		if out, err := setUp(answers()); err != nil || out != "" {
			t.Errorf("%s: asked again: %v\n%s", x.repo, err, out)
		}
	}
}

// The panel shows the label, and the session is a personal one in all the rest.
func TestLabelOnlyChangesWhatIsShown(t *testing.T) {
	home, paths := startHome(t)
	t.Chdir(gitRepo(t, home, "new", ""))
	if out, err := setUp(answers("work", "joml", "s", "1", "", "s")); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var b bytes.Buffer
	s, err := prepareSession(context.Background(), terminal(""), &b, &b, startOptions{shell: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, b.String())
	}
	defer s.close()
	if got := fmt.Sprint(s.status(context.Background())); !strings.Contains(got, "trabajo · joml") {
		t.Errorf("panel = %s", got)
	}
	if s.inst.ConfigDir != filepath.Join(home, ".claude") {
		t.Errorf("instance = %+v", s.inst)
	}
	if got := query(t, paths, "SELECT scope || ' ' || instance FROM sessions"); got != "personal personal" {
		t.Errorf("recorded = %s", got)
	}
}

// The registry keeps the main repository, not a worktree that will go away.
func TestSetupFromAWorktree(t *testing.T) {
	home, paths := startHome(t)
	main := gitRepo(t, home, "new", "")
	commit(t, main)
	tree := filepath.Join(home, "src", "tree")
	if out, err := exec.Command("git", "-C", main, "worktree", "add", "-q", tree).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Chdir(tree)
	if out, err := setUp(answers("personal", "s", "1", "", "s")); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := repoDir(t, paths, "new"); !platform.SamePath(got, main) {
		t.Errorf("registered %s", got)
	}
}

// The shell asks before a repository with wider settings opens; start does not.
func TestShellAcceptsTheRepositorySettings(t *testing.T) {
	_, paths := startHome(t)
	repo := repoDir(t, paths, "api")
	t.Chdir(repo)
	settings := filepath.Join(repo, ".claude", "settings.json")
	hook := func(c string) string {
		return `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"` + c + `"}]}]},"permissions":{"allow":["Bash(\u001b[2Kx)"]}}`
	}
	writeFile(t, settings, hook("one"))
	accepted := ""
	open := func(answer string, task string) (string, error) {
		var out bytes.Buffer
		s, err := prepareSession(context.Background(), answers(answer), &out, &out, startOptions{shell: true, task: task, accepted: &accepted})
		if err == nil {
			s.close()
		}
		return out.String(), err
	}
	out, err := open("", "Do it")
	if !errors.Is(err, errCancelled) || !strings.Contains(out, "AVI-305") || strings.Contains(out, "\x1b") {
		t.Errorf("%v\n%q", err, out)
	}
	if got := query(t, paths, "SELECT (SELECT count(*) FROM sessions) || (SELECT count(*) FROM tasks)"); got != "00" {
		t.Errorf("recorded: %s", got)
	}
	if out, err := open("s", ""); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := open("", ""); err != nil || strings.Contains(out, "AVI-305") {
		t.Errorf("asked again: %v\n%s", err, out)
	}
	writeFile(t, settings, hook("two")) // the same warning, but another command
	if out, err := open("", ""); !errors.Is(err, errCancelled) {
		t.Errorf("not asked: %v\n%s", err, out)
	}
	if res, _ := startIn(t, terminal(""), repo); res.code != 0 {
		t.Errorf("start: %+v", res)
	}
}

// The shell asks before opening, and only in a terminal.
func TestShellSetsUp(t *testing.T) {
	_, paths := newcomer(t, "")
	var out bytes.Buffer
	if err := runShell(context.Background(), terminal(""), &out, &out); !errors.Is(err, errCancelled) || !strings.Contains(out.String(), "Spanish") {
		t.Errorf("%v\n%s", err, out.String())
	}
	out.Reset()
	if err := runShell(context.Background(), Deps{}, &out, &out); err == nil || strings.Contains(out.String(), "Spanish") {
		t.Errorf("without a terminal: %v\n%s", err, out.String())
	}
	if fileExists(paths.Root) {
		t.Error("client-ai was configured")
	}
	i18n.Set(i18n.English)
}
