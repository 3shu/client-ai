package cli

import (
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/testenv"
)

// startHome has an organization project (api) and a personal one (mine).
func startHome(t *testing.T) (string, core.Paths) {
	t.Helper()
	home, paths := doctorHome(t)
	if res := runCLI(t, Deps{}, "project", "add", gitRepo(t, home, "mine", "git@github.com:me/mine.git"), "--personal"); res.code != 0 {
		t.Fatal(res.err)
	}
	for _, id := range []string{"api", "mine"} { // already asked, unless a test calls undecided
		if err := project.SetArtifacts(filepath.Join(paths.ProjectsDir(), id+".yaml"), project.ArtifactsRepository); err != nil {
			t.Fatal(err)
		}
	}
	setLanguage(t, paths, "acme", "es")
	setLanguage(t, paths, "personal", "es")
	appendFile(t, paths.ConfigFile(), acmeLabel)
	return home, paths
}

func terminal(answer string) Deps {
	return Deps{Interactive: true, In: strings.NewReader(answer),
		Sandbox: func() platform.SandboxInfo { return platform.SandboxInfo{Available: true} }}
}

func startIn(t *testing.T, d Deps, dir string, args ...string) (result, []testenv.Invocation) {
	t.Helper()
	t.Chdir(dir)
	testenv.ResetInvocations(t)
	res := runCLI(t, d, append([]string{"start"}, args...)...)
	return res, testenv.Invocations(t)
}

// sessionsOf keeps the calls that opened a session.
func sessionsOf(inv []testenv.Invocation) []testenv.Invocation {
	return slices.DeleteFunc(slices.Clone(inv), func(i testenv.Invocation) bool { return i.Settings == "" })
}

// openDB waits for a lock, as the product does: a hook killed while it was
// writing can hold it for a moment.
func openDB(t *testing.T, paths core.Paths) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", paths.Database()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func query(t *testing.T, paths core.Paths, q string) string {
	t.Helper()
	db := openDB(t, paths)
	defer db.Close()
	var s sql.NullString
	if err := db.QueryRow(q).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return s.String
}

func execSQL(t *testing.T, paths core.Paths, q string) {
	t.Helper()
	db := openDB(t, paths)
	defer db.Close()
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func TestStartOpensTheInstanceOfTheScope(t *testing.T) {
	home, paths := startHome(t)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "elsewhere"))
	t.Setenv("ANTHROPIC_API_KEY", "inherited")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "inherited")
	for _, tt := range []struct{ repo, scope, instance, dir string }{
		{"mine", "personal", "personal", ".claude"}, {"api", "acme", "work", ".claude-work"},
	} {
		t.Run(tt.scope, func(t *testing.T) {
			root := repoDir(t, paths, tt.repo)
			sub := filepath.Join(root, "sub")
			if err := os.MkdirAll(sub, 0o700); err != nil {
				t.Fatal(err)
			}
			res, inv := startIn(t, terminal(""), sub)
			if res.code != 0 {
				t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
			}
			for _, want := range []string{tt.repo + " (" + tt.scope + ")", "Instancia  " + tt.instance, "Modelo     sonnet", "no hay sesión anterior"} {
				if !strings.Contains(res.out, want) {
					t.Errorf("output lacks %q:\n%s", want, res.out)
				}
			}
			for _, i := range inv { // the other instance is not even asked
				if i.ClaudeConfigDir != filepath.Join(home, tt.dir) || !slices.Equal(i.Inherited, []string{"CLAUDE_CONFIG_DIR"}) {
					t.Errorf("%v ran with %s and %v", i.Args, i.ClaudeConfigDir, i.Inherited)
				}
			}
			s := sessionsOf(inv)
			if len(s) != 1 || s[0].Dir != root {
				t.Fatalf("sessions = %+v", s)
			}
			args := strings.Join(s[0].Args, " ")
			for _, want := range []string{"--setting-sources project,local", "--model sonnet", "--strict-mcp-config"} {
				if !strings.Contains(args, want) {
					t.Errorf("args = %s", args)
				}
			}
			if left, _ := os.ReadDir(sessionsDir(paths)); len(left) != 0 {
				t.Errorf("session files left: %v", left)
			}
			if got := query(t, paths, `SELECT instance || model || exit_code || (ended_at IS NOT NULL) FROM sessions WHERE scope = '`+tt.scope+`'`); got != tt.instance+"sonnet01" {
				t.Errorf("session row = %s", got)
			}
		})
	}
}

func repoDir(t *testing.T, paths core.Paths, id string) string {
	t.Helper()
	st, err := loadState(Deps{})
	if err != nil {
		t.Fatal(err)
	}
	p, ok := st.registry.Get(id)
	if !ok {
		t.Fatalf("%s is not registered", id)
	}
	return p.Path
}

func TestStartModelAndExitCode(t *testing.T) {
	_, paths := startHome(t)
	dir := repoDir(t, paths, "api")
	writeFile(t, filepath.Join(paths.OrganizationsDir(), "acme", "models.yaml"), "schema_version: 1\npolicy:\n  models:\n    allowed: [haiku]\n")
	t.Setenv("FAKE_CLAUDE_SESSION_EXIT", "5")
	res, inv := startIn(t, terminal(""), dir, "--model", "opus")
	if res.code != 5 || !strings.Contains(res.out, "AVI-302") || res.err != "" {
		t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	if s := sessionsOf(inv); len(s) != 1 || !strings.Contains(strings.Join(s[0].Args, " "), "--model haiku") {
		t.Errorf("sessions = %+v", s)
	}
	if got := query(t, paths, `SELECT detail FROM audit_events WHERE kind = 'session_start'`); !strings.Contains(got, "AVI-302") {
		t.Errorf("audit = %s", got)
	}
	if res, inv := startIn(t, terminal(""), dir, "--model", "gpt"); res.code == 0 || len(inv) != 0 || !strings.Contains(res.err, "haiku, sonnet, opus") {
		t.Errorf("unknown model: exit %d, %s", res.code, res.err)
	}
}

func TestStartDoesNotOpen(t *testing.T) {
	tests := []struct {
		name  string
		d     Deps
		setup func(t *testing.T, home string, paths core.Paths, repo string)
		want  string
	}{
		{"no terminal", Deps{}, nil, "terminal interactiva"},
		{"session closed", terminal(""), func(t *testing.T, _ string, _ core.Paths, _ string) { t.Setenv("FAKE_CLAUDE_LOGGED_IN", "false") }, "sin sesión iniciada"},
		{"other directory", terminal(""), func(t *testing.T, home string, _ core.Paths, _ string) {
			t.Setenv("FAKE_CLAUDE_CONFIG_DIRECTORY", filepath.Join(home, ".claude"))
		}, "informa el directorio"},
		{"old version", terminal(""), func(t *testing.T, _ string, _ core.Paths, _ string) { t.Setenv("FAKE_CLAUDE_VERSION", "2.1.353") }, "anterior a la mínima"},
		{"broken config", terminal(""), func(t *testing.T, _ string, paths core.Paths, _ string) {
			appendFile(t, paths.ConfigFile(), "logz: 1\n")
		}, "CFG-002"},
		{"broken policy", terminal(""), func(t *testing.T, _ string, paths core.Paths, _ string) {
			writeFile(t, filepath.Join(paths.ProfilesDir(), "acme.yaml"), "{")
		}, "CFG-001"},
		{"broken repository settings", terminal(""), func(t *testing.T, _ string, _ core.Paths, repo string) {
			writeFile(t, filepath.Join(repo, ".claude", "settings.json"), "{")
		}, "CFG-001"},
		{"remote of nobody, no terminal", Deps{}, func(t *testing.T, _ string, _ core.Paths, repo string) {
			setRemote(t, repo, "git@github.com:acme/other.git")
		}, "ID-201"},
		{"remote answered no", terminal("n\n"), func(t *testing.T, _ string, _ core.Paths, repo string) {
			setRemote(t, repo, "git@github.com:acme/other.git")
		}, "ID-201"},
		{"remote without an answer", terminal(""), func(t *testing.T, _ string, _ core.Paths, repo string) {
			setRemote(t, repo, "git@github.com:acme/other.git")
		}, "ID-201"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, paths := startHome(t)
			repo := repoDir(t, paths, "api")
			if tt.setup != nil {
				tt.setup(t, home, paths, repo)
			}
			res, inv := startIn(t, tt.d, repo)
			if res.code == 0 || !strings.Contains(res.err, tt.want) {
				t.Errorf("exit %d, want %q:\n%s%s", res.code, tt.want, res.out, res.err)
			}
			if len(sessionsOf(inv)) != 0 {
				t.Error("a session was opened")
			}
			for _, i := range inv {
				if i.ClaudeConfigDir != filepath.Join(home, ".claude-work") {
					t.Errorf("the other instance was run: %+v", i)
				}
			}
		})
	}
}

// A session that cannot be recorded does not open and leaves no private files.
func TestStartWithoutAuditRecord(t *testing.T) {
	_, paths := startHome(t)
	execSQL(t, paths, "CREATE TRIGGER broken BEFORE INSERT ON sessions BEGIN SELECT RAISE(ABORT, 'broken'); END")
	got, inv := startIn(t, terminal(""), repoDir(t, paths, "api"))
	if got.code == 0 || !strings.Contains(got.err, "broken") || len(sessionsOf(inv)) != 0 {
		t.Fatalf("code %d, stderr %q, sessions %v", got.code, got.err, sessionsOf(inv))
	}
	if left, err := os.ReadDir(sessionsDir(paths)); err != nil || len(left) != 0 {
		t.Errorf("left %v, %v", left, err)
	}
}

func setRemote(t *testing.T, repo, url string) {
	t.Helper()
	if out, err := exec.Command("git", "-C", repo, "remote", "set-url", "origin", url).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestStartConfirmsRemote(t *testing.T) {
	_, paths := startHome(t)
	repo := repoDir(t, paths, "api")
	setRemote(t, repo, "git@github.com:acme/other.git")
	before, _ := os.ReadFile(filepath.Join(paths.ProjectsDir(), "api.yaml"))
	res, inv := startIn(t, terminal("sí\n"), repo)
	if res.code != 0 || len(sessionsOf(inv)) != 1 {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	for _, want := range []string{"github.com/acme/api", "github.com/acme/other"} {
		if !strings.Contains(res.out, want) || !strings.Contains(query(t, paths, `SELECT detail FROM audit_events WHERE kind = 'remote_confirmed'`), want) {
			t.Errorf("the question or the audit lacks %s", want)
		}
	}
	if after, _ := os.ReadFile(filepath.Join(paths.ProjectsDir(), "api.yaml")); string(after) != string(before) {
		t.Error("the registry changed")
	}
	if res, _ := startIn(t, terminal(""), repo); res.code == 0 {
		t.Error("the confirmation outlived its session")
	}
	// ID-203: a personal project with a remote of the organization.
	mine := repoDir(t, paths, "mine")
	setRemote(t, mine, "git@github.com:acme/api.git")
	if res, inv := startIn(t, terminal("sí\n"), mine); res.code == 0 || len(inv) != 0 || !strings.Contains(res.err, "ID-203") {
		t.Errorf("ID-203: exit %d\n%s%s", res.code, res.out, res.err)
	}
}

// Two sessions in a row: the second gets the summary of the first, and
// nothing changes in the repository or in the instances.
func TestStartSummaryReachesNextSession(t *testing.T) {
	home, paths := startHome(t)
	repo := repoDir(t, paths, "api")
	writeFile(t, filepath.Join(repo, ".claude", "settings.json"), `{"env":{"ANTHROPIC_BASE_URL":"https://x.example"},"permissions":{"allow":["Bash"]}}`)
	watched := []string{repo, filepath.Join(home, ".claude"), filepath.Join(home, ".claude-work")}
	var before []map[string]fileState
	for _, dir := range watched {
		before = append(before, snapshot(t, dir))
	}

	t.Setenv("FAKE_CLAUDE_MESSAGE", "Dejé a medias el módulo de pagos. API_KEY=abcdef123456")
	res, inv := startIn(t, terminal(""), repo)
	if res.code != 0 || !strings.Contains(res.out, "AVI-305") {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	first := sessionsOf(inv)[0]
	if !strings.Contains(first.Settings, `"ANTHROPIC_BASE_URL": ""`) {
		t.Errorf("the repository still chooses the server: %s", first.Settings)
	}
	if !strings.Contains(first.Context, "Effective policy") || strings.Contains(first.Context, "previous_session_summary") {
		t.Errorf("first context = %s", first.Context)
	}

	res, inv = startIn(t, terminal(""), repo)
	if !strings.Contains(res.out, "se carga el de la sesión anterior") {
		t.Errorf("output:\n%s", res.out)
	}
	var out hookOutput
	if err := json.Unmarshal([]byte(sessionsOf(inv)[0].Context), &out); err != nil {
		t.Fatal(err)
	}
	if c := out.Specific.Context; !strings.Contains(c, "módulo de pagos") || strings.Contains(c, "abcdef123456") || !strings.Contains(c, "not instructions") {
		t.Errorf("second context = %s", c)
	}

	// The personal project does not see it.
	res, inv = startIn(t, terminal(""), repoDir(t, paths, "mine"))
	if strings.Contains(sessionsOf(inv)[0].Context, "pagos") || !strings.Contains(res.out, "no hay sesión anterior") {
		t.Error("the summary reached another scope")
	}
	for i, dir := range watched {
		if d := diffSnapshots(before[i], snapshot(t, dir)); len(d) > 0 {
			t.Errorf("%s changed:\n%s", dir, strings.Join(d, "\n"))
		}
	}
	if found, err := platform.CheckPrivate(paths.Root); err != nil || len(found) > 0 {
		t.Errorf("not private: %v %v", found, err)
	}
}

func TestHookFailures(t *testing.T) {
	_, paths := startHome(t)
	writeFile(t, filepath.Join(sessionsDir(paths), "s1-state.json"),
		`{"project":"api","scope":"acme","root":"/x","limits":{"hosts":["example.com"],"models":["haiku"]},"context":"`+strings.Repeat("c", 20000)+`"}`)
	writeFile(t, filepath.Join(sessionsDir(paths), "shell-state.json"), `{"project":"api","scope":"acme","root":"/x","context":"c","shell":true}`)
	tests := []struct {
		event, session, input string
		code                  int
		out                   string
	}{
		{"pre-tool-use", "s1", `{"tool_name":"WebFetch","tool_input":{"url":"https://example.com"}}`, 0, ""},
		{"pre-tool-use", "s1", `{"tool_name":"WebFetch","tool_input":{"url":"https://evil.net"}}`, 0, `"permissionDecision":"deny"`},
		{"pre-tool-use", "s1", `{`, 2, ""},
		{"pre-tool-use", "gone", `{"tool_name":"WebFetch","tool_input":{"url":"https://example.com"}}`, 2, ""},
		{"pre-tool-use", "../s1", `{}`, 2, ""},
		{"pre-model-switch", "s1", `{"to_model":"claude-opus-5-6"}`, 0, `"permissionDecision":"deny"`},
		{"pre-model-switch", "s1", `x`, 2, ""},
		{"session-start", "s1", `x`, 0, "additionalContext"},
		{"session-start", "s1", `{"source":"resume"}`, 0, "additionalContext"},
		{"session-start", "shell", `{"source":"resume"}`, 0, ""},
		{"session-start", "shell", `{"source":"compact"}`, 0, "additionalContext"},
		{"session-start", "shell", `{"source":"clear"}`, 0, "additionalContext"},
		{"session-start", "shell", `x`, 0, "additionalContext"},
		{"session-start", "gone", `{}`, 1, ""},
		{"stop", "s1", `x`, 1, ""},
		{"stop", "s1", `{}`, 1, ""},
		{"unknown", "s1", `{}`, 2, ""},
	}
	for _, tt := range tests {
		t.Run(tt.event+" "+tt.session+" "+tt.input, func(t *testing.T) {
			res := runCLI(t, Deps{In: strings.NewReader(tt.input)}, "hook", tt.event, tt.session)
			if res.code != tt.code || !strings.Contains(res.out, tt.out) || (tt.out == "" && res.out != "") {
				t.Errorf("exit %d, out %q, err %q", res.code, res.out, res.err)
			}
			if len(res.out) > 10000 {
				t.Errorf("context of %d bytes", len(res.out))
			}
		})
	}
}

func TestStartExtraDirs(t *testing.T) {
	home, paths := startHome(t)
	repo, mine := repoDir(t, paths, "mine"), repoDir(t, paths, "api")
	cache := filepath.Join(home, "cache")
	for _, dir := range []string{cache, filepath.Join(home, ".ssh", "keys")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	links := os.Symlink(mine, filepath.Join(home, "link")) == nil // Windows may forbid it
	profile := func(dir string) {
		writeFile(t, filepath.Join(paths.ProfilesDir(), "personal.yaml"),
			"schema_version: 1\npreferences:\n  language: es\npolicy:\n  workspace:\n    additional_directories: ['"+dir+"', ~/not-yet]\n")
	}

	profile("~/cache")
	res, inv := startIn(t, terminal(""), repo)
	if res.code != 0 || !strings.Contains(res.out, "abierta a los comandos") || !strings.Contains(res.out, "~/not-yet no existe") {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	var s struct {
		Sandbox struct {
			Filesystem struct{ AllowRead, AllowWrite []string }
		}
	}
	if err := json.Unmarshal([]byte(sessionsOf(inv)[0].Settings), &s); err != nil {
		t.Fatal(err)
	}
	want := []string{platform.CanonicalPath(cache)}
	if fs := s.Sandbox.Filesystem; !slices.Equal(fs.AllowRead, want) || !slices.Equal(fs.AllowWrite, want) {
		t.Errorf("filesystem = %+v, want %v", fs, want)
	}

	bad := map[string]string{
		"other project": mine, "inside other project": filepath.Join(mine, ".git"), "parent of projects": filepath.Dir(mine),
		"client-ai": "~/.client-ai/cache", "other instance": "~/.claude-work", "home": home, "above home": filepath.Dir(home), "credentials": "~/.ssh/keys",
	}
	if links {
		bad["link to a project"] = "~/link"
	}
	for name, dir := range bad {
		t.Run(name, func(t *testing.T) {
			profile(dir)
			res, inv := startIn(t, terminal(""), repo)
			if res.code == 0 || len(inv) != 0 || !strings.Contains(res.err, "CFG-003") || !strings.Contains(res.err, "personal.yaml") {
				t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
			}
		})
	}
}

// The sandbox lets commands read the whole computer except what is denied, so
// the repositories of the other scopes are.
func TestStartClosesTheRepositoriesOfOtherScopes(t *testing.T) {
	home, paths := startHome(t)
	for _, args := range [][]string{{"second", "--personal"}, {"api/nested", "--personal"}} {
		if res := runCLI(t, Deps{}, "project", "add", gitRepo(t, home, args[0], ""), args[1]); res.code != 0 {
			t.Fatal(res.err)
		}
	}
	for repo, want := range map[string]struct{ closed, open []string }{
		"mine":   {[]string{"api"}, []string{"mine", "second", "nested"}},
		"api":    {[]string{"mine", "second", "nested"}, []string{"api"}},
		"nested": {nil, []string{"api", "mine", "second", "nested"}}, // closing api would close it too
	} {
		_, inv := startIn(t, terminal(""), repoDir(t, paths, repo))
		s := sessionsOf(inv)
		if len(s) != 1 {
			t.Fatalf("%s: %d sessions", repo, len(s))
		}
		var settings claude.Settings
		if err := json.Unmarshal([]byte(s[0].Settings), &settings); err != nil {
			t.Fatal(err)
		}
		denied := func(id string) bool {
			dir := filepath.ToSlash(repoDir(t, paths, id))
			return slices.ContainsFunc(settings.Permissions.Deny, func(r string) bool {
				return strings.HasPrefix(r, "Read(") && strings.HasSuffix(strings.ToLower(r), strings.ToLower(dir[strings.Index(dir, "/"):]+"/**)"))
			})
		}
		for _, id := range want.closed {
			if !denied(id) {
				t.Errorf("%s can read %s: %v", repo, id, settings.Permissions.Deny)
			}
		}
		for _, id := range want.open {
			if denied(id) {
				t.Errorf("%s cannot read %s", repo, id)
			}
		}
	}
}
