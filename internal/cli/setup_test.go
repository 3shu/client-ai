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
	"github.com/3shu/client-ai/internal/organization"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/policy"
)

// acmeLabel is the name that the panel shows, already chosen.
const acmeLabel = "labels:\n  acme: office\n"

// unlabeled goes back to before the name was chosen.
func unlabeled(t *testing.T, paths core.Paths) {
	t.Helper()
	data, err := os.ReadFile(paths.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.ConfigFile(), strings.Replace(string(data), acmeLabel, "", 1))
}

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

// everything are the answers of a first time, with a company.
func everything(home string) []string {
	return []string{"s", "", "s", "acme", "github.com/acme/*", filepath.Join(home, ".claude-work"), "1", "go node", "personal", "s"}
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
		got := item(t, paths, "personal", key)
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
		"maybe", "2", "other", "", "mars", "acme", "", "y"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := item(t, paths, "personal", "policy.permissions.execute"); got != "ask" {
		t.Errorf("execute = %v", got)
	}
	if got := item(t, paths, "acme", "preferences.language"); got != "en" {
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
		{"personal", "git@github.com:me/x.git", "new", "personal", []string{"personal", "s"}},
		{"by number", "", "new", "acme", []string{"2", "s"}},
		{"of the company by its remote", "git@github.com:acme/x.git", "new", "acme", []string{"s"}},
		{"name taken", "", "other", "personal", []string{"personal", "api", "other", "s"}},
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

// The person chooses between personal and work; the identifier of the company
// only appears if there are several to tell apart.
func TestSetupCallsTheCompanyWork(t *testing.T) {
	for _, tt := range []struct {
		name, lang, answer, want string
		second                   bool
	}{
		{"English", "en", "work", "  2. work\n", false},
		{"Spanish", "es", "trabajo", "  2. trabajo\n", false},
		{"several", "en", "work (acme)", "  2. work (acme)\n  3. work (other)\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home, paths := startHome(t)
			setLanguage(t, paths, "acme", "")
			unlabeled(t, paths)
			if tt.second {
				if _, err := organization.Create(paths, "other", "", []string{"github.com/other/*"}); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(gitRepo(t, home, "new", ""))
			i18n.Set(tt.lang)
			t.Cleanup(func() { i18n.Set(i18n.English) })
			out, err := setUp(answers(tt.answer, "", "s", "s"))
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			asked, _, _ := strings.Cut(out, "Registrado")
			if !strings.Contains(asked, tt.want) || !strings.Contains(asked, " · Use client-ai") {
				t.Errorf("output:\n%s", asked)
			}
			if !tt.second && strings.Contains(asked, "acme") {
				t.Errorf("it names the company:\n%s", asked)
			}
			st, err := loadState(Deps{})
			if err != nil {
				t.Fatal(err)
			}
			if p, _ := st.registry.Get("new"); p.Scope() != "acme" {
				t.Errorf("scope = %q", p.Scope())
			}
		})
	}
}

// The name for work is asked once per company, only changes what is shown and
// leaves the rest of config.yaml as it was.
func TestSetupLabel(t *testing.T) {
	_, paths := startHome(t)
	unlabeled(t, paths)
	appendFile(t, paths.ConfigFile(), "# mine\n")
	before, _ := os.ReadFile(paths.ConfigFile())
	t.Chdir(repoDir(t, paths, "api")) // registered before the name existed

	long := strings.Repeat("x", 21)
	if _, err := setUp(answers("two words", "a/b", "\x1b[2K", "Personal", long)); !errors.Is(err, errCancelled) {
		t.Errorf("invalid names: %v", err)
	}
	if now, _ := os.ReadFile(paths.ConfigFile()); string(now) != string(before) {
		t.Errorf("written:\n%s", now)
	}
	out, err := setUp(answers("Compañía-2"))
	if err != nil || !strings.Contains(out, "[work]") && !strings.Contains(out, "[trabajo]") {
		t.Fatalf("%v\n%s", err, out)
	}
	if now, _ := os.ReadFile(paths.ConfigFile()); string(now) != string(before)+"labels:\n  acme: Compañía-2\n" {
		t.Errorf("config:\n%s", now)
	}
	if out, err := setUp(answers()); err != nil || out != "" {
		t.Errorf("asked again: %v\n%s", err, out)
	}
	var b bytes.Buffer
	s, err := prepareSession(context.Background(), terminal(""), &b, &b, startOptions{shell: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, b.String())
	}
	defer s.close()
	if got := fmt.Sprint(s.status(context.Background())); !strings.Contains(got, "Compañía-2") || strings.Contains(got, "acme") {
		t.Errorf("panel = %s", got)
	}
	if got := query(t, paths, "SELECT scope FROM sessions"); got != "acme" {
		t.Errorf("recorded scope = %s", got)
	}
}

// Enter keeps the proposed name, in the language of config.yaml, and a second company needs another name.
func TestSetupLabelDefaultAndTaken(t *testing.T) {
	home, paths := startHome(t)
	if _, err := organization.Create(paths, "other", "", []string{"github.com/other/*"}); err != nil {
		t.Fatal(err)
	}
	setLanguage(t, paths, "other", "en")
	t.Chdir(gitRepo(t, home, "new", "git@github.com:other/new.git"))
	if out, err := setUp(answers("OFFICE", "", "s")); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cfg, diags := core.LoadConfig(paths.ConfigFile())
	if diags.HasErrors() || cfg.Labels["other"] != "trabajo" || cfg.Labels["acme"] != "office" {
		t.Errorf("labels = %v, %v", cfg.Labels, diags)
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
	if out, err := setUp(answers("personal", "s")); err != nil {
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
