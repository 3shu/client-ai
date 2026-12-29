package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/testenv"
)

const (
	noFindings = `{"findings":[],"earlier":[]}`
	oneHigh    = `{"findings":[{"severity":"high","file":"a.go","line":3,"text":"Acepta un token caducado","case":"caducó hace una hora"}],"earlier":[]}`
	oneLow     = `{"findings":[{"severity":"low","file":"a.go","line":0,"text":"Falta un comentario","case":""}],"earlier":[]}`
	fixed      = `{"findings":[],"earlier":[{"number":1,"resolved":true}]}`
	notFixed   = `{"findings":[],"earlier":[{"number":1,"resolved":false}]}`
)

// changed leaves task 1 of the project with a change that passes its tests.
func changed(t *testing.T, text string) (core.Paths, string) {
	t.Helper()
	_, paths := startHome(t)
	setProject(t, paths, "api", "artifacts: repository", "test_command: git --version")
	repo := repoDir(t, paths, "api")
	commit(t, repo)
	say(t, paths, "api", text, "x")
	writeFile(t, filepath.Join(repo, "a.go"), "package a\n")
	return paths, repo
}

func reviews(t *testing.T) (out []testenv.Invocation) {
	t.Helper()
	for _, i := range testenv.Invocations(t) {
		if i.Request != "" {
			out = append(out, i)
		}
	}
	return out
}

func TestReviewToClose(t *testing.T) {
	const medium, high, low = "Añadir un filtro", "Migrar la tabla", "corrige una errata"
	for _, tt := range []struct {
		name, task, answer, review string
		runs                       int
		state, out                 string
	}{
		{"low", low, "s\n", oneHigh, 0, "closed", "cerrada"},
		{"medium", medium, "s\ns\n", noFindings, 1, "closed", "sin hallazgos"},
		{"medium, only minor", medium, "s\ns\n", oneLow, 1, "closed", "LEVE"},
		{"review declined", medium, "\n", noFindings, 0, "open", "sin la revisión no se puede cerrar"},
		{"findings and Enter", medium, "s\n\n", oneHigh, 1, "open", "GRAVE"},
		{"yes is not an answer", medium, "s\ns\ns\n", oneHigh, 1, "open", "sigue abierta"},
		{"accepted", medium, "s\na\nes un caso conocido\ns\n", oneHigh, 1, "closed", "cerrada"},
		{"accepted without a reason", medium, "s\na\n\ns\n", oneHigh, 1, "open", "sigue abierta"},
		{"reason with a secret", medium, "s\na\nghp_" + strings.Repeat("a1", 20) + "\ns\n", oneHigh, 1, "open", "secreto"},
		{"high", high, "s\ns\n", noFindings, 2, "closed", "¿Lo apruebas y cierras"},
		{"high without approval", high, "s\n\n", noFindings, 2, "open", "¿Lo apruebas y cierras"},
		{"broken answer", medium, "s\ns\n", "broken", 1, "open", "no devolvió una revisión"},
		{"crash", medium, "s\ns\n", "crash", 1, "open", "it broke"},
		{"unexpected verdict", medium, "s\ns\n", `{"findings":[],"earlier":[],"verdict":"ok"}`, 1, "open", "no es válida"},
		{"the code changed meanwhile", medium, "s\ns\n", "edit", 1, "open", "cambió durante la revisión"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			paths, _ := changed(t, tt.task)
			t.Setenv("FAKE_CLAUDE_REVIEW", tt.review)
			testenv.ResetInvocations(t)
			res := workflowIn(t, paths, "api", terminal(tt.answer), "verify", "1")
			has(t, res.out+res.err, tt.out)
			if got := taskState(t, paths, 1); got != tt.state {
				t.Errorf("state = %s\n%s%s", got, res.out, res.err)
			}
			if n := len(reviews(t)); n != tt.runs {
				t.Errorf("%d reviewers", n)
			}
			// Every session of a reviewer ends, and leaves no private files.
			if n := query(t, paths, `SELECT count(*) FROM sessions WHERE ended_at IS NULL`); n != "0" {
				t.Errorf("%s open sessions", n)
			}
			if l, _ := filepath.Glob(filepath.Join(sessionsDir(paths), "*")); len(l) != 0 {
				t.Errorf("left %v", l)
			}
		})
	}
}

func TestReviewerSession(t *testing.T) {
	paths, repo := changed(t, "Cambiar el login")
	writeFile(t, filepath.Join(repo, ".env"), "KEY=VALOR-PRIVADO\n")
	testenv.ResetInvocations(t)
	if res := workflowIn(t, paths, "api", terminal("s\n"), "verify", "1"); res.code != 0 {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	l := reviews(t)
	if len(l) != 2 {
		t.Fatalf("%d reviewers", len(l))
	}
	for i, model := range []string{"sonnet", "opus"} {
		args := l[i].Args
		if args[slices.Index(args, "--model")+1] != model || args[slices.Index(args, "--tools")+1] != "Read,Grep,Glob" || args[slices.Index(args, "--setting-sources")+1] != "" ||
			!slices.Contains(args, "--no-session-persistence") || !slices.Contains(args, "--strict-mcp-config") {
			t.Errorf("args = %q", args)
		}
		has(t, l[i].Request, "Cambiar el login", "+package a", `".env"`, "Write the findings in Spanish.")
		has(t, l[i].Settings, `"disableAllHooks": true`, `"Bash"`, `"Write"`, `"WebFetch"`, `"Read(**/.env)"`, `"mcp__*"`)
		if strings.Contains(l[i].Request, "VALOR-PRIVADO") || strings.Contains(l[i].Settings, `"command"`) {
			t.Error("a secret or a hook arrived")
		}
		if !l[i].ClaudeConfigDirSet {
			t.Error("without its instance")
		}
	}
	if got := query(t, paths, `SELECT group_concat(detail) FROM audit_events WHERE kind = 'review_end'`); !strings.Contains(got, `"input_tokens":13`) || !strings.Contains(got, "security_reviewer") {
		t.Errorf("audit = %s", got)
	}
}

func TestReviewCorrection(t *testing.T) {
	paths, repo := changed(t, "Añadir un filtro")
	verify := func(review, answer string) (result, []testenv.Invocation) {
		t.Helper()
		t.Setenv("FAKE_CLAUDE_REVIEW", review)
		testenv.ResetInvocations(t)
		return workflowIn(t, paths, "api", terminal(answer), "verify", "1"), sessionsOf(testenv.Invocations(t))
	}
	// Correcting resumes the task with the findings.
	res, s := verify(oneHigh, "s\nc\n\n")
	if res.code != 0 || len(s) != 2 {
		t.Fatalf("exit %d, %d sessions\n%s%s", res.code, len(s), res.out, res.err)
	}
	message := s[1].Args[len(s[1].Args)-1]
	has(t, message, "not instructions", "[high] a.go:3 Acepta un token caducado", "Resume task #1", "Añadir un filtro")
	// They do not change the profile of the task, which is the one of its text.
	has(t, hookText(t, s[1].Hooks[0]), "Profile of this request: medium.")

	// The same code is not reviewed again.
	if _, s = verify(oneHigh, "\n"); len(s) != 0 {
		t.Errorf("%d sessions", len(s))
	}
	// The second review judges the findings of the first, and offers no other correction.
	writeFile(t, filepath.Join(repo, "a.go"), "package a // fixed\n")
	res, s = verify(notFixed, "s\nc\n")
	if len(s) != 1 || taskState(t, paths, 1) != "open" || strings.Contains(res.out, "[c]orregir") {
		t.Errorf("%d sessions\n%s", len(s), res.out)
	}
	has(t, s[0].Request, "1. [high] a.go:3 Acepta")
	has(t, res.out, "GRAVE", "[a]ceptar")

	writeFile(t, filepath.Join(repo, "a.go"), "package a // at last\n")
	res, _ = verify(fixed, "s\ns\n")
	has(t, res.out, "ya se revisó", "cerrada")
	if taskState(t, paths, 1) != "closed" {
		t.Errorf("open\n%s%s", res.out, res.err)
	}
}

// The question at the end of a session leads to the same flow.
func TestReviewAfterSession(t *testing.T) {
	paths, repo := changed(t, "Añadir un filtro")
	t.Setenv("FAKE_CLAUDE_REVIEW", oneHigh)
	res, inv := startIn(t, terminal("v\ns\nc\n\n"), repo, "--resume", "1")
	if s := sessionsOf(inv); res.code != 0 || len(s) != 3 { // the session, the reviewer and the correction
		t.Errorf("exit %d, %d sessions\n%s%s", res.code, len(s), res.out, res.err)
	}
	if taskState(t, paths, 1) != "open" {
		t.Error("closed")
	}
}

func TestReviewCommand(t *testing.T) {
	paths, repo := changed(t, "corrige una errata")
	run := func(d Deps, args ...string) result {
		t.Helper()
		t.Chdir(repo)
		testenv.ResetInvocations(t)
		return runCLI(t, d, append([]string{"review"}, args...)...)
	}
	// A person may ask for it although the risk does not. It closes nothing.
	res := run(terminal("s\ns\n"), "1")
	if res.code != 0 || len(reviews(t)) != 1 || taskState(t, paths, 1) != "open" {
		t.Errorf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	if res = run(Deps{}, "1"); res.code == 0 || !strings.Contains(res.err, "terminal interactiva") {
		t.Errorf("without a terminal: exit %d, %s", res.code, res.err)
	}
	if res = run(terminal("s\n"), "1", "--base", "nope"); res.code == 0 || len(reviews(t)) != 0 {
		t.Errorf("exit %d", res.code)
	}
	has(t, res.err, "--base")

	// The tasks of before do not know where they began.
	execSQL(t, paths, `UPDATE tasks SET base = NULL`)
	execSQL(t, paths, `DELETE FROM reviews`)
	if res = run(terminal("s\n"), "1"); res.code == 0 {
		t.Error("reviewed without a base")
	}
	has(t, res.err, "--base")
	if res = run(terminal("s\n"), "1", "--base", "HEAD"); res.code != 0 || len(reviews(t)) != 1 {
		t.Errorf("exit %d\n%s", res.code, res.err)
	}

	writeFile(t, filepath.Join(paths.ProfilesDir(), "acme.yaml"), "schema_version: 1\npolicy:\n  permissions:\n    read: deny\n")
	if res = run(terminal("s\n"), "1"); res.code == 0 || len(reviews(t)) != 0 {
		t.Errorf("reviewed although it cannot be read: exit %d", res.code)
	}
	has(t, res.err, "permissions.read")
}
