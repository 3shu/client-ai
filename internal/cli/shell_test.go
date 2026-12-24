package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/shell"
	"github.com/3shu/client-ai/internal/testenv"
)

// The whole path: what is written on the screen reaches Claude in a session
// that is recorded and leaves no files.
func TestShell(t *testing.T) {
	_, paths := startHome(t)
	t.Chdir(repoDir(t, paths, "api"))
	testenv.ResetInvocations(t)
	d := terminal("")
	keyboard, in := io.Pipe()
	d.In, d.Screen = keyboard, true
	ended := make(chan result, 1)
	go func() { ended <- runCLI(t, d) }()
	go io.WriteString(in, "hello shell\r") // it blocks if no screen opens
	timeout := time.After(20 * time.Second)
	for {
		if text, err := lastSummary(paths, "acme", "api", 0, false); err == nil && strings.Contains(text, "hello shell") {
			break
		}
		select {
		case res := <-ended:
			t.Fatalf("it ended: %+v", res)
		case <-timeout:
			t.Fatal("the message did not arrive")
		case <-time.After(20 * time.Millisecond):
		}
	}
	io.WriteString(in, "/exit\r")
	select {
	case res := <-ended:
		if res.code != 0 || !strings.Contains(res.out, "Subagentes ninguno") {
			t.Fatalf("%+v", res)
		}
	case <-timeout:
		t.Fatal("it did not close")
	}
	if got := query(t, paths, "SELECT count(*) FROM sessions WHERE ended_at IS NOT NULL AND exit_code = 0"); got != "1" {
		t.Errorf("%s ended sessions", got)
	}
	if inv := sessionsOf(testenv.Invocations(t)); len(inv) != 1 {
		t.Errorf("%d processes", len(inv))
	}
	if left, _ := os.ReadDir(sessionsDir(paths)); len(left) != 0 {
		t.Errorf("files left: %v", left)
	}
}

// Without arguments the shell opens only if both ends are a terminal.
func TestShellNeedsTerminal(t *testing.T) {
	_, paths := startHome(t)
	t.Chdir(repoDir(t, paths, "api"))
	for name, d := range map[string]Deps{
		"no terminal":       {},
		"input redirected":  {Screen: true, In: strings.NewReader("")},
		"output redirected": {Interactive: true, In: strings.NewReader("")},
	} {
		testenv.ResetInvocations(t)
		res := runCLI(t, d)
		if res.code != 0 || !strings.Contains(res.out, "Usage:") {
			t.Errorf("%s: %+v", name, res)
		}
		if inv := testenv.Invocations(t); len(inv) != 0 {
			t.Errorf("%s: %d processes", name, len(inv))
		}
	}
	if got := query(t, paths, "SELECT count(*) FROM sessions"); got != "0" {
		t.Errorf("%s sessions", got)
	}
}

// screenText is what a shell under test has written.
type screenText struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *screenText) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *screenText) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A task is created, resumed and closed without leaving the shell; each step
// is its own session, with the model of its risk.
func TestShellTasks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("without a console, a read that was waiting takes what is written for the next screen")
	}
	_, paths := startHome(t)
	setProject(t, paths, "api", "artifacts: repository", "test_command: git --version")
	t.Chdir(repoDir(t, paths, "api"))
	testenv.ResetInvocations(t)
	keyboard, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer keyboard.Close()
	defer in.Close()
	d := terminal("")
	d.In = keyboard
	var out screenText
	ended := make(chan error, 1)
	go func() { ended <- runShell(context.Background(), d, &out, &out) }()
	until := func(what string, ok func() bool) {
		t.Helper()
		for timeout := time.After(20 * time.Second); !ok(); {
			select {
			case err := <-ended:
				t.Fatalf("it ended before %s: %v\n%s", what, err, out.String())
			case <-timeout:
				t.Fatalf("never: %s\n%q", what, out.String())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	summary := func(task int64, text string) func() bool {
		return func() bool {
			got, err := lastSummary(paths, "acme", "api", task, true)
			return err == nil && strings.Contains(got, text)
		}
	}
	asked := func(n int) func() bool {
		return func() bool { return strings.Count(out.String(), "[v]erificar ahora") == n }
	}

	io.WriteString(in, "/tarea Migrar la tabla\r")
	until("the task", summary(1, "Migrar la tabla"))
	// A command given before the turn ends is refused and stays in the box.
	// Repeating it too soon would answer the question that follows.
	command := func(text string, ok func() bool) {
		t.Helper()
		next := time.Now().Add(500 * time.Millisecond)
		until("the question after "+text, func() bool {
			if ok() {
				return true
			}
			if time.Now().After(next) {
				io.WriteString(in, "\r"+text+"\r")
				next = time.Now().Add(8 * time.Second)
			}
			return false
		})
	}
	command("/tarea Otra", asked(1))
	io.WriteString(in, "\n") // the first one stays open
	until("the second task", summary(2, "Otra"))
	command("/retomar 1", asked(2))
	io.WriteString(in, "d\ns\n")
	until("the first one again", summary(1, "Resume task #1"))
	command("/exit", asked(3))
	io.WriteString(in, "v\ns\n")
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("it did not close\n%q", out.String())
	}
	if a, b := taskState(t, paths, 1), taskState(t, paths, 2); a != "closed" || b != "dropped" {
		t.Errorf("tasks = %s, %s", a, b)
	}
	if got := query(t, paths, "SELECT group_concat(model) FROM (SELECT model FROM sessions ORDER BY started_at, rowid)"); got != "sonnet,opus,sonnet,opus" {
		t.Errorf("models = %s", got)
	}
	if got := query(t, paths, "SELECT count(*) FROM sessions WHERE ended_at IS NULL"); got != "0" {
		t.Errorf("%s sessions did not end", got)
	}
	if left, _ := os.ReadDir(sessionsDir(paths)); len(left) != 0 {
		t.Errorf("files left: %v", left)
	}
}

func TestStatus(t *testing.T) {
	_, paths := startHome(t)
	repo := repoDir(t, paths, "api")
	t.Chdir(repo)
	ctx := context.Background()
	var out bytes.Buffer
	s, err := prepareSession(ctx, terminal(""), &out, &out, startOptions{shell: true, task: "Migrar la tabla"})
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	defer s.close()
	rows := func() string {
		text := ""
		for _, r := range s.status(ctx) {
			text += r.Label + "=" + r.Value + "\n"
		}
		return text
	}
	branch := query(t, paths, "SELECT branch FROM tasks")
	has(t, rows(), "Carpeta=~", "Rama="+branch+"\n", "Cambios=ninguno\n", "Ámbito=trabajo · acme\n", "Tarea=#1 · alto\n", "Agentes=0 de 4\n", "Memoria=ninguna\n")

	writeFile(t, filepath.Join(repo, "a.txt"), "x")
	writeFile(t, filepath.Join(repo, "b.txt"), "x")
	execSQL(t, paths, `INSERT INTO agent_runs (session_id, project_id, scope, request, tool_use_id, agent, requested_model, escalated, reason, started_at)
		SELECT id, project_id, scope, request, 't1', 'client-ai-explorer', '', 0, '', started_at FROM sessions`)
	has(t, rows(), "Cambios=2 archivos\n", "Agentes=1 de 4\n")

	for next, want := range map[shell.Next]string{{Resume: 1}: "ya", {Resume: 7}: "#7", {Task: "ghp_" + strings.Repeat("a1", 20)}: "secreto", {Task: "Otra"}: ""} {
		if err := s.canOpen(ctx, next); (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v", next, err)
		}
	}

	s.store.Close() // what cannot be read is said, not guessed
	has(t, rows(), "Agentes=desconocido\n", "Memoria=desconocido\n")
}
