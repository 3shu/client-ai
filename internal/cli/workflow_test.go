package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/workflow"
)

func projectFile(paths core.Paths, id string) string {
	return filepath.Join(paths.ProjectsDir(), id+".yaml")
}

func readFile(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

// setProject replaces the answer about the documents with other lines.
func setProject(t *testing.T, paths core.Paths, id string, lines ...string) {
	t.Helper()
	text := ""
	for _, l := range lines {
		text += "  " + l + "\n"
	}
	file := projectFile(paths, id)
	writeFile(t, file, strings.Replace(readFile(t, file), "  artifacts: repository\n", text, 1))
}

func commit(t *testing.T, repo string) {
	t.Helper()
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
}

func has(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("lacks %q:\n%s", w, text)
		}
	}
}

const question = "¿Quieres versionar esos documentos"

func TestStartAsksAboutDocuments(t *testing.T) {
	tests := []struct {
		name, answer string
		artifacts    string // "" if it must not be stored
		ignore       string
		asked        int // times
		out          string
	}{
		{"yes", "s\n", "repository", "", 1, "Documentos .client-ai/work/, versionados con el repositorio"},
		{"no", "n\n", "local", "/.client-ai/\n", 1, "Documentos .client-ai/work/ sin versionar; se añadió /.client-ai/ al .gitignore"},
		{"Enter and nonsense repeat it", "\nquizás\nNo\n", "local", "/.client-ai/\n", 3, "sin versionar"},
		{"cancel", "", "", "", 1, ""},
		{"Enter and cancel", "\n", "", "", 2, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, paths := startHome(t)
			setProject(t, paths, "api")
			repo := repoDir(t, paths, "api")
			file := readFile(t, projectFile(paths, "api"))
			res, inv := startIn(t, terminal(tt.answer), repo, "--task", "Añadir un filtro")
			if n := strings.Count(res.out, "Respuesta [s/n]"); n != tt.asked || !strings.Contains(res.out, question) {
				t.Errorf("asked %d times:\n%s", n, res.out)
			}
			if got := readFile(t, filepath.Join(repo, ".gitignore")); got != tt.ignore {
				t.Errorf(".gitignore = %q", got)
			}
			if tt.artifacts == "" {
				if res.code == 0 || len(sessionsOf(inv)) != 0 || readFile(t, projectFile(paths, "api")) != file {
					t.Errorf("exit %d; a session or a change without an answer\n%s", res.code, res.err)
				}
				if n := query(t, paths, `SELECT count(*) FROM tasks`); n != "0" {
					t.Errorf("%s tasks", n)
				}
				return
			}
			has(t, res.out, tt.out, "Tarea      #1; riesgo medio")
			if res.code != 0 || len(sessionsOf(inv)) != 1 {
				t.Fatalf("exit %d: %s", res.code, res.err)
			}
			has(t, readFile(t, projectFile(paths, "api")), "  artifacts: "+tt.artifacts+"\n")

			before := snapshot(t, repo)
			res, _ = startIn(t, terminal(""), repo, "--task", "Otra")
			if res.code != 0 || strings.Contains(res.out, question) || strings.Contains(res.out, "se añadió") {
				t.Errorf("the second time: exit %d\n%s%s", res.code, res.out, res.err)
			}
			if d := diffSnapshots(before, snapshot(t, repo)); len(d) > 0 {
				t.Errorf("the second time changed %v", d)
			}
		})
	}
}

func TestStartDocumentsWithoutQuestion(t *testing.T) {
	_, paths := startHome(t)
	setProject(t, paths, "api")
	repo := repoDir(t, paths, "api")
	before := snapshot(t, repo)
	file := readFile(t, projectFile(paths, "api"))

	// Without --task nothing is asked, touched or created.
	res, inv := startIn(t, terminal(""), repo)
	if res.code != 0 || strings.Contains(res.out, question) || strings.Contains(res.out, "Tarea") || strings.Contains(hookText(t, sessionsOf(inv)[0].Context), "Documento") {
		t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	has(t, hookText(t, sessionsOf(inv)[0].Context), "Flujo:", "obligatorios: verify")

	// Claude could not create the document.
	writeFile(t, filepath.Join(paths.ProfilesDir(), "acme.yaml"), "schema_version: 1\npolicy:\n  permissions:\n    write: deny\n")
	res, inv = startIn(t, terminal(""), repo, "--task", "Investigar un fallo")
	if res.code != 0 || strings.Contains(res.out, question) || strings.Contains(hookText(t, sessionsOf(inv)[0].Context), "Documento") {
		t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	if d := diffSnapshots(before, snapshot(t, repo)); len(d) > 0 || readFile(t, projectFile(paths, "api")) != file {
		t.Errorf("changed %v", d)
	}
	if got := query(t, paths, `SELECT count(*) || group_concat(document) FROM tasks`); got != "1" {
		t.Errorf("tasks = %s", got)
	}
}

func TestStartDocumentWarnings(t *testing.T) {
	_, paths := startHome(t)
	repo := repoDir(t, paths, "api")
	writeFile(t, filepath.Join(repo, ".client-ai", "work", "old.md"), "x")
	writeFile(t, filepath.Join(repo, "a.txt"), "x")
	commit(t, repo)

	setProject(t, paths, "api", "artifacts: local")
	res, _ := startIn(t, terminal(""), repo, "--task", "x")
	has(t, res.out, "git rm -r --cached .client-ai", "se añadió")

	file := projectFile(paths, "api")
	writeFile(t, file, strings.Replace(readFile(t, file), "artifacts: local", "artifacts: repository", 1))
	res, _ = startIn(t, terminal(""), repo, "--task", "x")
	has(t, res.out, "el repositorio los ignora")

	// If the line cannot be added, the session does not open.
	setProject(t, paths, "mine", "artifacts: local")
	mine := repoDir(t, paths, "mine")
	if err := os.Mkdir(filepath.Join(mine, ".gitignore"), 0o700); err != nil {
		t.Fatal(err)
	}
	res, inv := startIn(t, terminal(""), mine, "--task", "x")
	if res.code == 0 || len(sessionsOf(inv)) != 0 {
		t.Errorf("exit %d", res.code)
	}
	has(t, res.err, "a mano", "La sesión no se inició")
}

// One answer to each question, in order, from the same input.
func TestStartRemoteAndDocuments(t *testing.T) {
	_, paths := startHome(t)
	setProject(t, paths, "api")
	repo := repoDir(t, paths, "api")
	setRemote(t, repo, "git@github.com:acme/other.git")
	res, _ := startIn(t, terminal("s\nn\n"), repo, "--task", "x")
	if res.code != 0 {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	has(t, readFile(t, projectFile(paths, "api")), "artifacts: local")
}

func TestResume(t *testing.T) {
	_, paths := startHome(t)
	repo := repoDir(t, paths, "api")
	commit(t, repo)
	_, start, _ := say(t, paths, "api", "Migrar la tabla de sesiones", "Quedó la migración a medias.")
	has(t, start, "Tarea #1 de client-ai: Migrar la tabla", "-migrar-la-tabla-de-sesiones.md", "retomar con el diff")
	_, start, _ = say(t, paths, "api", "corrige una errata", "Falta la errata del título.")
	has(t, start, "migración a medias") // a new task still gets the last summary of the project
	if res, _ := startIn(t, terminal(""), repo); !strings.Contains(res.out, "2 abiertas (client-ai workflow list)") {
		t.Errorf("output:\n%s", res.out)
	}

	resume := func(d Deps, args ...string) (result, string, string, []string) {
		t.Helper()
		t.Setenv("FAKE_CLAUDE_MESSAGE", "")
		res, inv := startIn(t, d, repo, append([]string{"--resume"}, args...)...)
		s := sessionsOf(inv)
		if res.code != 0 || len(s) != 1 {
			t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
		}
		return res, hookText(t, s[0].Context), hookText(t, s[0].Hooks[0]), s[0].Args
	}
	t.Setenv("FAKE_CLAUDE_MESSAGE", "Falta la errata del título.")
	res, start, first, args := resume(terminal(""), "1")
	has(t, start, "migración a medias", "Tarea #1")
	if strings.Contains(start, "errata") {
		t.Errorf("the summary of the other task arrived:\n%s", start)
	}
	has(t, res.out, "Tarea      #1; riesgo alto; hasta 4 subagentes", "Modelo     opus", "última sesión de la tarea")
	message := args[len(args)-1]
	has(t, message, "Retoma la tarea #1", ".client-ai/work/", "Texto original de la tarea:\nMigrar la tabla de sesiones")
	has(t, first, "alto (migración)")

	// The text around the task does not change its profile.
	res, start, first, args = resume(terminal(""), "2")
	has(t, start, "errata del título")
	has(t, first, "bajo (cambio pequeño)", "sin subagentes")
	has(t, res.out, "Modelo     haiku")
	if strings.Contains(res.out, "Rama ") {
		t.Errorf("same branch:\n%s", res.out)
	}
	if _, _, _, args = resume(terminal(""), "2", "--model", "sonnet"); args[slices.Index(args, "--model")+1] != "sonnet" {
		t.Errorf("--model lost: %q", args)
	}

	if out, err := exec.Command("git", "-C", repo, "checkout", "-q", "-b", "other").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	res, _, _, _ = resume(terminal(""), "2")
	has(t, res.out, "Rama ", "other")
	res, _, _, _ = resume(terminal(""), "2")
	if strings.Contains(res.out, "Rama ") {
		t.Errorf("the branch of the last session was not kept:\n%s", res.out)
	}
}

func TestResumeRejected(t *testing.T) {
	_, paths := startHome(t)
	say(t, paths, "api", "Uno", "x")
	say(t, paths, "mine", "secreto personal", "x")
	say(t, paths, "api", "Tres", "x")
	execSQL(t, paths, `UPDATE tasks SET state = 'closed' WHERE id = 3`)
	repo := repoDir(t, paths, "api")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--resume", "2"}, "no tiene una tarea #2"}, // of another scope
		{[]string{"--resume", "9"}, "no tiene una tarea #9"},
		{[]string{"--resume", "3"}, "cerrada"},
		{[]string{"--resume", "0"}, "número"},
		{[]string{"--resume", "1", "--task", "x"}, "--task"},
	} {
		res, inv := startIn(t, terminal(""), repo, tt.args...)
		if res.code == 0 || len(sessionsOf(inv)) != 0 || !strings.Contains(res.err, tt.want) || strings.Contains(res.err+res.out, "personal") {
			t.Errorf("%v: exit %d, %s", tt.args, res.code, res.err)
		}
	}
	if res, _ := startIn(t, Deps{}, repo, "--resume", "1"); res.code == 0 || !strings.Contains(res.err, "terminal interactiva") {
		t.Errorf("no terminal: exit %d, %s", res.code, res.err)
	}
}

// After /clear a new task already has a summary of its own.
func TestSummaryOfNewTask(t *testing.T) {
	_, paths := startHome(t)
	writeFile(t, filepath.Join(sessionsDir(paths), "s1-state.json"), `{"project":"api","scope":"acme","root":"/x","task":7}`)
	hook := func(event, in string) string {
		return runCLI(t, Deps{In: strings.NewReader(in)}, "hook", event, "s1").out
	}
	say(t, paths, "api", "otra", "de otra tarea")
	has(t, hookText(t, hook("session-start", "{}")), "de otra tarea")
	hook("stop", `{"last_assistant_message":"de esta tarea"}`)
	say(t, paths, "api", "otra más", "de otra tarea")
	text := hookText(t, hook("session-start", "{}"))
	has(t, text, "de esta tarea")
	if strings.Contains(text, "de otra tarea") {
		t.Errorf("the summary of another task:\n%s", text)
	}
}

// The largest policy, rules, guide and task leave room for a summary.
func TestContextFits(t *testing.T) {
	_, paths := startHome(t)
	for i := range 9 {
		if res := memoryIn(t, paths, "api", terminal(""), "add", "--type", "regla", fmt.Sprintf("regla%d %s", i, strings.Repeat("servidor ", 40))); res.code != 0 {
			t.Fatal(res.err)
		}
	}
	doc := workflow.WorkDir + "/2026-12-22-" + strings.Repeat("a", 40) + "-12.md"
	steps := []string{"explore", "diagnose", "proposal", "specification", "design", "tasks", "plan", "implement", "apply", "verify"}
	state := fmt.Sprintf(`{"project":"api","scope":"acme","root":"/x","task":1,"subagents":{"models":{"explorer":"sonnet","implementer":"sonnet","reviewer":"sonnet","architect":"sonnet","security_reviewer":"sonnet"}},"context":%q,"guide":%q}`,
		strings.Repeat("c", 20000), workflow.Guide(steps, true)+workflow.Context(99999, strings.Repeat("ñ", 500), doc))
	writeFile(t, filepath.Join(sessionsDir(paths), "s1-state.json"), state)
	run := func(event, in string) result {
		return runCLI(t, Deps{In: strings.NewReader(in)}, "hook", event, "s1")
	}
	run("stop", `{"last_assistant_message":"`+strings.Repeat("resumen ", 2000)+`"}`)
	text := hookText(t, run("session-start", "{}").out)
	has(t, text, "regla8", "Flujo:", doc, "resumen_sesion_anterior")
	_, summary, _ := strings.Cut(text, "<resumen_sesion_anterior>")
	if len(text) > maxContext || len(summary) < 500 {
		t.Errorf("%d bytes, %d of summary", len(text), len(summary))
	}
}

// workflowIn runs a workflow command inside a project.
func workflowIn(t *testing.T, paths core.Paths, id string, d Deps, args ...string) result {
	t.Helper()
	t.Chdir(repoDir(t, paths, id))
	return runCLI(t, d, append([]string{"workflow"}, args...)...)
}

func taskState(t *testing.T, paths core.Paths, id int) string {
	t.Helper()
	return query(t, paths, fmt.Sprintf(`SELECT state FROM tasks WHERE id = %d`, id))
}

func TestWorkflowVerify(t *testing.T) {
	tests := []struct {
		name, command, answer string
		code                  int
		out, state            string
		checks                string
	}{
		{"passes and closes", "git --version", "s\n", 0, "cerrada", "closed", "1"},
		{"passes and stays open", "git --version", "\n", 0, "sigue abierta", "open", "1"},
		{"passes without an answer", "git --version", "", 0, "sigue abierta", "open", "1"},
		{"fails", "git rev-parse --verify nope", "s\n", 1, "código 128", "open", "1"},
		{"does not exist", "no-such-program x", "s\n", 1, "no se pudo ejecutar", "open", "0"},
		{"relative that does not exist", "./no-such-program", "s\n", 1, "no se pudo ejecutar", "open", "0"},
		{"changes the code", "git config -f new.txt a.b c", "s\n", 1, "cambió mientras", "open", "1"},
		{"needs a shell", "git --version && git --version", "s\n", 1, "script", "open", "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, paths := startHome(t)
			setProject(t, paths, "api", "artifacts: repository", "test_command: "+tt.command)
			commit(t, repoDir(t, paths, "api"))
			say(t, paths, "api", "Uno", "x")
			res := workflowIn(t, paths, "api", terminal(tt.answer), "verify", "1")
			if res.code != tt.code {
				t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
			}
			has(t, res.out+res.err, tt.out)
			if got := taskState(t, paths, 1); got != tt.state {
				t.Errorf("state = %s", got)
			}
			if got := query(t, paths, `SELECT count(*) FROM task_checks`); got != tt.checks {
				t.Errorf("%s checks", got)
			}
		})
	}
}

func TestWorkflowManual(t *testing.T) {
	_, paths := startHome(t)
	say(t, paths, "api", "Uno", "x")
	for answer, want := range map[string]string{"": "sin verificar", "\n": "sin verificar", "token ghp_" + strings.Repeat("a1", 20) + "\ns\n": "secreto"} {
		res := workflowIn(t, paths, "api", terminal(answer), "verify", "1")
		if res.code == 0 || taskState(t, paths, 1) != "open" || query(t, paths, `SELECT count(*) FROM task_checks`) != "0" {
			t.Errorf("%q: exit %d\n%s", answer, res.code, res.out)
		}
		has(t, res.out+res.err, want)
	}
	// Evidence of a person is not enough where tests are required.
	workflows := filepath.Join(paths.OrganizationsDir(), "acme", "workflows.yaml")
	writeFile(t, workflows, "schema_version: 1\npolicy:\n  quality:\n    tests_required: true\n")
	res := workflowIn(t, paths, "api", terminal("lo abrí\ns\n"), "verify", "1")
	if res.code == 0 || taskState(t, paths, 1) != "open" {
		t.Errorf("exit %d\n%s", res.code, res.out)
	}
	has(t, res.err, "tests_required", "test_command")

	writeFile(t, workflows, "schema_version: 1\n")
	res = workflowIn(t, paths, "api", terminal("lo abrí en el navegador\ns\n"), "verify", "1")
	if res.code != 0 || taskState(t, paths, 1) != "closed" || query(t, paths, `SELECT kind || text FROM task_checks`) != "manuallo abrí en el navegador" {
		t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
	}
}

func TestWorkflowExecuteDenied(t *testing.T) {
	_, paths := startHome(t)
	setProject(t, paths, "api", "artifacts: repository", "test_command: git config -f ran.txt a.b c")
	say(t, paths, "api", "Uno", "x")
	writeFile(t, filepath.Join(paths.ProfilesDir(), "acme.yaml"), "schema_version: 1\npolicy:\n  permissions:\n    execute: deny\n")
	res := workflowIn(t, paths, "api", terminal("s\n"), "verify", "1")
	if res.code == 0 || taskState(t, paths, 1) != "open" {
		t.Errorf("exit %d\n%s", res.code, res.out)
	}
	has(t, res.err, "permissions.execute")
	if _, err := os.Stat("ran.txt"); err == nil {
		t.Error("the command ran")
	}
}

func TestWorkflowListAndDrop(t *testing.T) {
	_, paths := startHome(t)
	repo := repoDir(t, paths, "api")
	if res := workflowIn(t, paths, "api", Deps{}, "list"); res.code != 0 || !strings.Contains(res.out, "ninguna tarea abierta") {
		t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	setProject(t, paths, "api", "artifacts: repository", "test_command: git --version")
	commit(t, repo)
	say(t, paths, "api", "Migrar la tabla", "x")
	say(t, paths, "api", "Añadir un filtro", "x")
	say(t, paths, "mine", "Tarea personal", "x")
	branch := query(t, paths, `SELECT branch FROM tasks WHERE id = 1`)
	list := func(want ...string) {
		t.Helper()
		before, data := snapshot(t, repo), snapshot(t, paths.Root)
		res := workflowIn(t, paths, "api", Deps{}, "list")
		if res.code != 0 || strings.Contains(res.out, "personal") {
			t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
		}
		has(t, res.out, want...)
		if d := append(diffSnapshots(before, snapshot(t, repo)), diffSnapshots(data, snapshot(t, paths.Root))...); len(d) > 0 {
			t.Errorf("list wrote %v", d)
		}
	}
	list("2 tareas abiertas", "#1 Migrar la tabla", "#2 Añadir un filtro", "rama "+branch, "sin verificar")
	workflowIn(t, paths, "api", terminal("\n"), "verify", "1")
	list("· verificada con git --version")
	writeFile(t, filepath.Join(repo, "later.txt"), "x")
	list("el código cambió desde la última verificación")

	// Without a terminal, or in another project, nothing is written.
	for _, args := range [][]string{{"verify", "1"}, {"drop", "1"}} {
		if res := workflowIn(t, paths, "api", Deps{In: strings.NewReader("s\n")}, args...); res.code == 0 || !strings.Contains(res.err, "terminal interactiva") {
			t.Errorf("%v: exit %d, %s", args, res.code, res.err)
		}
		if res := workflowIn(t, paths, "mine", terminal("s\n"), args...); res.code == 0 || !strings.Contains(res.err, "no tiene una tarea #1") {
			t.Errorf("%v: exit %d, %s", args, res.code, res.err)
		}
	}
	doc := filepath.Join(repo, filepath.FromSlash(query(t, paths, `SELECT document FROM tasks WHERE id = 1`)))
	writeFile(t, doc, "avance")
	if res := workflowIn(t, paths, "api", terminal("\n"), "drop", "1"); res.code != 0 || taskState(t, paths, 1) != "open" {
		t.Errorf("exit %d\n%s", res.code, res.out)
	}
	if res := workflowIn(t, paths, "api", terminal("s\n"), "drop", "#1"); res.code != 0 || taskState(t, paths, 1) != "dropped" || readFile(t, doc) != "avance" {
		t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	if res := workflowIn(t, paths, "api", terminal("s\n"), "verify", "1"); res.code == 0 || !strings.Contains(res.err, "descartó") {
		t.Errorf("exit %d, %s", res.code, res.err)
	}
	if res := workflowIn(t, paths, "api", terminal("s\n"), "drop", "x"); res.code == 0 || !strings.Contains(res.err, "número") {
		t.Errorf("exit %d, %s", res.code, res.err)
	}
}

func TestStartAsksAtTheEnd(t *testing.T) {
	tests := []struct {
		name, command, answer string
		exit                  int
		out, state            string
	}{
		{"verify and close", "git --version", "v\ns\n", 0, "cerrada", "closed"},
		{"verify and fail", "git rev-parse --verify nope", "v\n", 0, "código 128", "open"},
		{"verify what does not exist", "no-such-program", "v\n", 0, "no se pudo ejecutar", "open"},
		{"drop", "git --version", "d\ns\n", 0, "descartada", "dropped"},
		{"drop and regret", "git --version", "d\n\n", 0, "No se descartó", "open"},
		{"Enter", "git --version", "\n", 0, "sigue abierta", "open"},
		{"another answer", "git --version", "s\ns\n", 0, "sigue abierta", "open"},
		{"no answer", "git --version", "", 0, "sigue abierta", "open"},
		{"Claude Code failed", "git --version", "v\ns\n", 7, "sigue abierta", "open"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, paths := startHome(t)
			setProject(t, paths, "api", "artifacts: repository", "test_command: "+tt.command)
			t.Setenv("FAKE_CLAUDE_SESSION_EXIT", fmt.Sprint(tt.exit))
			res, _ := startIn(t, terminal(tt.answer), repoDir(t, paths, "api"), "--task", "Uno")
			if res.code != tt.exit {
				t.Errorf("exit %d\n%s", res.code, res.err)
			}
			has(t, res.out+res.err, tt.out)
			if strings.Contains(res.out, "[v]erificar") != (tt.exit == 0) {
				t.Errorf("question:\n%s", res.out)
			}
			if got := taskState(t, paths, 1); got != tt.state {
				t.Errorf("state = %s\n%s%s", got, res.out, res.err)
			}
		})
	}
}
