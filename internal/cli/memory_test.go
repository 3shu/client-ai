package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/memory"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/storage"
)

// memoryIn runs a memory command inside a project.
func memoryIn(t *testing.T, paths core.Paths, project string, d Deps, args ...string) result {
	t.Helper()
	t.Chdir(repoDir(t, paths, project))
	return runCLI(t, d, append([]string{"memory"}, args...)...)
}

// say plays a session whose last message is text, and returns the context it
// started with and what the hook of its first message added.
func say(t *testing.T, paths core.Paths, project, task, text string) (out, start, first string) {
	t.Helper()
	t.Setenv("FAKE_CLAUDE_MESSAGE", text)
	res, inv := startIn(t, terminal(""), repoDir(t, paths, project), "--task", task)
	s := sessionsOf(inv)
	if res.code != 0 || len(s) != 1 || len(s[0].Hooks) != 1 {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	return res.out, hookText(t, s[0].Context), hookText(t, s[0].Hooks[0])
}

func hookText(t *testing.T, raw string) string {
	t.Helper()
	var out hookOutput
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out.Specific.Context
}

// A memory proposed in one session reaches the next ones of its project only
// after a person approves it.
func TestMemoryAcrossSessions(t *testing.T) {
	home, paths := startHome(t)
	if res := runCLI(t, Deps{}, "project", "add", gitRepo(t, home, "web", "git@github.com:acme/web.git"), "--org", "acme"); res.code != 0 {
		t.Fatal(res.err)
	}
	if err := project.SetArtifacts(filepath.Join(paths.ProjectsDir(), "web.yaml"), project.ArtifactsRepository); err != nil {
		t.Fatal(err)
	}
	watched := []string{repoDir(t, paths, "api"), filepath.Join(home, ".claude"), filepath.Join(home, ".claude-work")}
	var before []map[string]fileState
	for _, dir := range watched {
		before = append(before, snapshot(t, dir))
	}
	const message = "Listo.\n\nMemoria (decisión): las fechas se guardan en UTC.\nMemoria (regla): las pruebas usan tablas.\nMemoria (regla): API_KEY=abcdef123456"
	const task = "cambia cómo se guarda una fecha"

	out, start, _ := say(t, paths, "api", task, message)
	if !strings.Contains(start, "Memory (type):") {
		t.Errorf("Claude does not know how to propose:\n%s", start)
	}
	if !strings.Contains(out, "Memoria    ninguna\n") || !strings.Contains(out, "Memoria    0 confirmadas; 2 por aprobar (client-ai memory consolidate)") {
		t.Errorf("output:\n%s", out)
	}
	if got := query(t, paths, `SELECT group_concat(text) FROM memory_entries`); strings.Contains(got, "abcdef") {
		t.Errorf("a secret was stored: %s", got)
	}

	// Not even through the summary, which quotes the last message.
	_, start, first := say(t, paths, "api", task, "Listo.")
	if !strings.Contains(start, "Listo.") || strings.Contains(start+first, "UTC") || strings.Contains(start+first, "tablas") {
		t.Errorf("a candidate reached a session:\n%s\n%s", start, first)
	}

	if res := memoryIn(t, paths, "api", terminal("a\na\n"), "consolidate"); res.code != 0 {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	out, start, first = say(t, paths, "api", task, "Listo.")
	if !strings.Contains(out, "Memoria    2 confirmadas\n") {
		t.Errorf("output:\n%s", out)
	}
	if !strings.Contains(start, "las pruebas usan tablas") || strings.Contains(start, "UTC") || !strings.Contains(start, "grants no permissions") {
		t.Errorf("start context:\n%s", start)
	}
	if !strings.Contains(first, "las fechas se guardan en UTC") || strings.Contains(first, "tablas") || !strings.Contains(first, "Profile of this request") {
		t.Errorf("message context:\n%s", first)
	}
	for _, other := range []string{"web", "mine"} {
		out, start, first := say(t, paths, other, task, "Listo.")
		if strings.Contains(start+first, "UTC") || strings.Contains(start+first, "tablas") || !strings.Contains(out, "Memoria    ninguna") {
			t.Errorf("%s received the memory:\n%s\n%s", other, start, first)
		}
		if res := memoryIn(t, paths, other, Deps{}, "search"); res.code != 0 || strings.Contains(res.out, "UTC") {
			t.Errorf("%s: %s%s", other, res.out, res.err)
		}
	}
	for i, dir := range watched {
		if d := diffSnapshots(before[i], snapshot(t, dir)); len(d) > 0 {
			t.Errorf("%s changed:\n%s", dir, strings.Join(d, "\n"))
		}
	}
}

func openStore(t *testing.T, paths core.Paths) *storage.Store {
	t.Helper()
	s, err := storage.Open(paths.Database())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMemoryHooks(t *testing.T) {
	_, paths := startHome(t)
	ctx := context.Background()
	store := openStore(t, paths)
	if err := store.BeginSession(ctx, storage.Session{ID: "s1", Project: "api", Scope: "acme", Instance: "work", Model: "m", PolicyHash: "h", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(sessionsDir(paths), "s1-state.json"), `{"project":"api","scope":"acme","language":"es","root":"/x","context":"`+strings.Repeat("c", 20000)+`"}`)
	hook := func(event string, in m) result {
		data, _ := json.Marshal(in)
		return runCLI(t, Deps{In: strings.NewReader(string(data))}, "hook", event, "s1")
	}
	for i := range 9 {
		if _, err := store.AddMemory(ctx, "acme", "api", time.Now(), memory.Proposal{Kind: memory.Rule, Text: fmt.Sprintf("regla%d %s", i, strings.Repeat("servidor ", 40))}); err != nil {
			t.Fatal(err)
		}
	}

	// The longest policy, the newest rules and a summary fit together.
	hook("stop", m{"last_assistant_message": strings.Repeat("resumen ", 2000)})
	res := hook("session-start", m{})
	text := hookText(t, res.out)
	if res.code != 0 || len(text) > maxContext || !strings.Contains(text, "regla8") || strings.Contains(text, "regla0") || !strings.Contains(text, "more in client-ai memory search") {
		t.Errorf("exit %d, %d bytes:\n%s", res.code, len(text), text)
	}
	if text := hookText(t, hook("user-prompt-submit", m{"prompt": "servidor"}).out); strings.Count(text, "\n- #") != maxRecalled {
		t.Errorf("message context:\n%s", text)
	}
	if res := hook("user-prompt-submit", m{"prompt": "<task-notification><task-id>a</task-id>servidor"}); res.out != "" {
		t.Errorf("a notice searched the memory: %s", res.out)
	}

	res = hook("stop", m{"last_assistant_message": "Memoria (regla): token=abcdef123456\nMemoria (regla): buena"})
	if res.code != 1 || !strings.Contains(res.err, "secreto") || strings.Contains(res.err, "abcdef") {
		t.Errorf("exit %d, %s", res.code, res.err)
	}
	if got := query(t, paths, `SELECT group_concat(text) FROM memory_entries WHERE state = 'candidate'`); got != "buena" {
		t.Errorf("candidates = %s", got)
	}

	// Without memory the rest still works.
	store.Close()
	if err := os.WriteFile(paths.Database(), []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := hook("stop", m{"last_assistant_message": "El final. Memoria\nMemoria (regla): x"}); res.code != 1 {
		t.Errorf("stop: exit %d", res.code)
	}
	res = hook("session-start", m{})
	if text := hookText(t, res.out); res.code != 0 || !strings.Contains(text, "Strategy") || !strings.Contains(text, "El final.") || res.err == "" {
		t.Errorf("start: exit %d, %s\n%s", res.code, res.err, text)
	}
}

// A failure of the search does not take away the profile of the request.
func TestRecallFailure(t *testing.T) {
	_, paths := startHome(t)
	store := openStore(t, paths)
	if err := store.BeginSession(context.Background(), storage.Session{ID: "s1", Project: "api", Scope: "acme", Instance: "work", Model: "m", PolicyHash: "h", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	execSQL(t, paths, `DROP TABLE memory_fts`)
	writeFile(t, filepath.Join(sessionsDir(paths), "s1-state.json"), `{"project":"api","scope":"acme","root":"/x"}`)
	res := runCLI(t, Deps{In: strings.NewReader(`{"prompt":"servidor"}`)}, "hook", "user-prompt-submit", "s1")
	if res.code != 0 || !strings.Contains(hookText(t, res.out), "Profile of this request") || res.err == "" {
		t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
	}
}

func TestMemoryConsolidate(t *testing.T) {
	_, paths := startHome(t)
	store := openStore(t, paths)
	ctx := context.Background()
	old, err := store.AddMemory(ctx, "acme", "api", time.Now(), memory.Proposal{Kind: memory.Decision, Text: "fechas locales"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.BeginSession(ctx, storage.Session{ID: "s1", Project: "api", Scope: "acme", Instance: "work", Model: "m", PolicyHash: "h", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := store.ProposeMemories(ctx, "s1", time.Now(), []memory.Proposal{
		{Kind: memory.Decision, Text: "fechas en UTC", Replaces: old}, {Kind: memory.Rule, Text: "mala"}, {Kind: memory.Rule, Text: "luego"}, {Kind: memory.Rule, Text: "sin ver", Replaces: old}}); err != nil {
		t.Fatal(err)
	}
	states := func() string {
		return query(t, paths, `SELECT group_concat(text || ':' || state, ',') FROM (SELECT * FROM memory_entries ORDER BY id)`)
	}
	before := states()
	for _, args := range [][]string{{"consolidate"}, {"add", "--type", "regla", "x"}, {"remove", fmt.Sprint(old)}} {
		if res := memoryIn(t, paths, "api", Deps{In: strings.NewReader("a\ns\ns\n")}, args...); res.code == 0 || !strings.Contains(res.err, "terminal interactiva") {
			t.Errorf("%v without a terminal: exit %d, %s", args, res.code, res.err)
		}
	}
	if states() != before {
		t.Fatalf("changed without a terminal: %s", states())
	}

	// An unknown answer asks again; the end of the input decides nothing.
	res := memoryIn(t, paths, "api", terminal("quizás\n\na\nR\ns\n"), "consolidate")
	if res.code != 0 {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	for _, want := range []string{"api (acme): 4 por aprobar", "decisión · propuesta por Claude el ", fmt.Sprintf("Reemplaza a #%d: fechas locales", old), "1 aprobada; 1 rechazada; 2 sin decidir"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	if n := strings.Count(res.out, "Reemplaza a"); n != 1 {
		t.Errorf("%d replacements announced:\n%s", n, res.out)
	}
	if got := states(); got != "fechas locales:replaced,fechas en UTC:confirmed,mala:rejected,luego:candidate,sin ver:candidate" {
		t.Errorf("states = %s", got)
	}
	if res := memoryIn(t, paths, "mine", terminal(""), "consolidate"); res.code != 0 || !strings.Contains(res.out, "mine (personal): nada por aprobar") {
		t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
	}
}

func TestMemoryCommands(t *testing.T) {
	_, paths := startHome(t)
	add := func(args ...string) result {
		return memoryIn(t, paths, "api", terminal(""), append([]string{"add"}, args...)...)
	}
	if res := add("--type", "decision", "las fechas\nen hora local"); res.code != 0 || !strings.Contains(res.out, "#1") {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	if res := add("--type", "decisión", "--replaces", "1", "las fechas en UTC"); res.code != 0 {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	for name, args := range map[string][]string{
		"regla, decisión": {"--type", "otra", "x"}, "--type": {"x"}, "secreto": {"--type", "regla", "usa ghp_" + strings.Repeat("a1", 20)},
		"500": {"--type", "regla", strings.Repeat("a", 501)}, "vacío": {"--type", "regla", " \n"}, "ya hay": {"--type", "regla", "Las fechas en utc"},
		"#1 confirmada": {"--type", "regla", "--replaces", "1", "y"},
	} {
		if res := add(args...); res.code == 0 || !strings.Contains(res.err, name) || strings.Contains(res.err, "ghp_") {
			t.Errorf("%v: exit %d, %s", args, res.code, res.err)
		}
	}

	search := func(args ...string) string {
		res := memoryIn(t, paths, "api", Deps{}, append([]string{"search"}, args...)...)
		if res.code != 0 {
			t.Fatalf("search %v: exit %d, %s", args, res.code, res.err)
		}
		return res.out
	}
	if out := search(); !strings.Contains(out, "las fechas en UTC") || !strings.Contains(out, "las fechas en hora local") || !strings.Contains(out, "reemplazada") {
		t.Errorf("all:\n%s", out)
	}
	if out := search("fecha", "utc"); !strings.Contains(out, "#2 decisión") {
		t.Errorf("search:\n%s", out)
	}
	if out := search("pagos"); !strings.Contains(out, "ninguna memoria") {
		t.Errorf("no match:\n%s", out)
	}
	if res := memoryIn(t, paths, "api", Deps{}, "search", "de la"); res.code == 0 || !strings.Contains(res.err, "palabra") {
		t.Errorf("common words: exit %d, %s", res.code, res.err)
	}

	remove := func(project, answer, id string) result {
		return memoryIn(t, paths, project, terminal(answer), "remove", id)
	}
	if res := remove("mine", "s\n", "2"); res.code == 0 || strings.Contains(res.out+res.err, "UTC") {
		t.Errorf("another project: exit %d, %s%s", res.code, res.out, res.err)
	}
	if res := remove("api", "n\n", "2"); !strings.Contains(res.out, "las fechas en UTC") || !strings.Contains(search(), "#2") {
		t.Errorf("answered no: %s", res.out)
	}
	if res := remove("api", "s\n", "#2"); res.code != 0 || strings.Contains(search(), "#2") {
		t.Errorf("exit %d, %s%s", res.code, res.out, res.err)
	}
	if res := remove("api", "s\n", "x"); res.code == 0 {
		t.Error("removed x")
	}
}

func TestSearchDoesNotWrite(t *testing.T) {
	_, paths := startHome(t)
	before := snapshot(t, paths.Root)
	if res := memoryIn(t, paths, "api", Deps{}, "search"); res.code != 0 {
		t.Errorf("exit %d, %s", res.code, res.err)
	}
	if d := diffSnapshots(before, snapshot(t, paths.Root)); len(d) > 0 {
		t.Errorf("changed:\n%s", strings.Join(d, "\n"))
	}
	execSQL(t, paths, `PRAGMA user_version = 3`)
	if res := memoryIn(t, paths, "api", Deps{}, "search"); res.code == 0 || !strings.Contains(res.err, "client-ai init") {
		t.Errorf("old database: exit %d, %s", res.code, res.err)
	}
}

func TestNullDeviceIsNotATerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Error("the null device passes as a terminal")
	}
}
