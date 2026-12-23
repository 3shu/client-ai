package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
)

func TestStartTask(t *testing.T) {
	const migrate = "-Migrar la tabla de «sesiones» \"ya\"\ny probarla"
	allow := "schema_version: 1\npolicy:\n  models:\n    allowed: [haiku, sonnet]\n"
	tests := []struct {
		name, orgModels string
		args            []string
		model, task     string
		out             []string
	}{
		{"high", "", []string{"--task", migrate}, "opus", migrate, []string{"Tarea      #1; riesgo alto (migración); hasta 4 subagentes", "Modelo     opus"}},
		{"--model wins", "", []string{"--task", migrate, "--model", "haiku"}, "haiku", migrate, []string{"riesgo alto", "Modelo     haiku"}},
		{"adjusted to the policy", allow, []string{"--task", migrate}, "sonnet", migrate, []string{"AVI-302", "Modelo     sonnet"}},
		{"low", "", []string{"--task", "corrige una errata"}, "haiku", "corrige una errata", []string{"riesgo bajo (cambio pequeño); sin subagentes"}},
		{"medium keeps the preference", "", []string{"--task=--help"}, "sonnet", "--help", []string{"riesgo medio; hasta 2 subagentes"}},
		{"no task", "", nil, "sonnet", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, paths := startHome(t)
			if tt.orgModels != "" {
				writeFile(t, filepath.Join(paths.OrganizationsDir(), "acme", "models.yaml"), tt.orgModels)
			}
			res, inv := startIn(t, terminal(""), repoDir(t, paths, "api"), tt.args...)
			s := sessionsOf(inv)
			if res.code != 0 || len(s) != 1 {
				t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
			}
			args := s[0].Args
			if args[slices.Index(args, "--model")+1] != tt.model || !slices.Contains(args, "--agents") {
				t.Errorf("args = %q", args)
			}
			i := slices.Index(args, "--")
			if tt.task == "" {
				if i >= 0 || strings.Contains(res.out, "Tarea") {
					t.Errorf("args = %q\n%s", args, res.out)
				}
				return
			}
			if i != len(args)-2 || args[i+1] != tt.task {
				t.Errorf("args = %q", args)
			}
			for _, want := range tt.out {
				if !strings.Contains(res.out, want) {
					t.Errorf("output lacks %q:\n%s", want, res.out)
				}
			}
			// The audit log never has the text of the task.
			if got := query(t, paths, `SELECT group_concat(detail) FROM audit_events`); strings.Contains(got, "tabla") || strings.Contains(got, "errata") || !strings.Contains(got, "task_") && !strings.Contains(got, "signals") {
				t.Errorf("audit = %s", got)
			}
		})
	}
}

func TestStartRejectsTask(t *testing.T) {
	_, paths := startHome(t)
	dir := repoDir(t, paths, "api")
	for task, want := range map[string]string{"": "vacía", "  \n": "vacía", strings.Repeat("a", maxTask+1): "bytes",
		"usa ghp_" + strings.Repeat("a1", 20): "secreto"} {
		res, inv := startIn(t, terminal(""), dir, "--task", task)
		if res.code == 0 || len(inv) != 0 || !strings.Contains(res.err, want) || strings.Contains(res.err, "ghp_") {
			t.Errorf("%.20q: exit %d, %s", task, res.code, res.err)
		}
	}
}

// play runs a session in which the fake Claude triggers the given hooks, and
// returns what each one printed.
func play(t *testing.T, paths core.Paths, project string, args []string, script ...map[string]any) (result, []string) {
	t.Helper()
	data, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CLAUDE_SCRIPT", string(data))
	res, inv := startIn(t, terminal(""), repoDir(t, paths, project), args...)
	s := sessionsOf(inv)
	if res.code != 0 || len(s) != 1 {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	return res, s[0].Hooks
}

type m = map[string]any

func prompt(text string) m { return m{"hook_event_name": "UserPromptSubmit", "prompt": text} }
func pre(id, tool string, in m) m {
	return m{"hook_event_name": "PreToolUse", "tool_name": tool, "tool_use_id": id, "tool_input": in}
}
func agent(id, role string, extra ...string) m {
	in := m{"subagent_type": "client-ai-" + role, "prompt": "x"}
	for i := 0; i+1 < len(extra); i += 2 {
		in[extra[i]] = extra[i+1]
	}
	return pre(id, "Agent", in)
}
func started(id, agentID string) m {
	return m{"hook_event_name": "PostToolUse", "tool_name": "Agent", "tool_use_id": id, "tool_response": m{"status": "async_launched", "agentId": agentID, "resolvedModel": "claude-haiku-5-5"}}
}
func stopped(agentID, transcript string) m {
	return m{"hook_event_name": "SubagentStop", "agent_id": agentID, "agent_type": "client-ai-explorer", "agent_transcript_path": transcript}
}

// checkHooks compares each output with what it must contain; "" means nothing.
func checkHooks(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d outputs, want %d: %q", len(got), len(want), got)
	}
	for i := range got {
		if (want[i] == "") != (got[i] == "") || !strings.Contains(got[i], want[i]) {
			t.Errorf("hook %d = %q, want %q", i, got[i], want[i])
		}
	}
}

const denied = `"permissionDecision":"deny"`

func TestSessionSmallTask(t *testing.T) {
	_, paths := startHome(t)
	res, hooks := play(t, paths, "api", []string{"--task", "corrige una errata"}, agent("t1", "explorer"))
	checkHooks(t, hooks, "no subagents", denied)
	if !strings.Contains(res.out, "Subagentes ninguno") {
		t.Errorf("output:\n%s", res.out)
	}
}

func TestSessionComplexTask(t *testing.T) {
	home, paths := startHome(t)
	repo := repoDir(t, paths, "api")
	transcripts := filepath.Join(home, ".claude-work", "projects", "p", "s", "subagents")
	line := `{"type":"assistant","message":{"id":"%s","model":"claude-haiku-5-5","usage":{"input_tokens":100,"output_tokens":7}}}` + "\n"
	for _, id := range []string{"a1", "a2", "a3", "a4"} {
		writeFile(t, filepath.Join(transcripts, id+".jsonl"), fmt.Sprintf(line, id))
	}
	file := func(id string) string { return filepath.Join(transcripts, id+".jsonl") }
	watched := []string{repo, filepath.Join(home, ".claude"), filepath.Join(home, ".claude-work")}
	var before []map[string]fileState
	for _, dir := range watched {
		before = append(before, snapshot(t, dir))
	}

	res, hooks := play(t, paths, "api", []string{"--task", "Migrar la tabla de sesiones"},
		agent("t1", "explorer"), started("t1", "a1"), stopped("a1", file("a1")),
		agent("t2", "implementer"), agent("t3", "implementer"), // only one at a time
		stopped("a2", file("a2")), started("t2", "a2"), // in the foreground the end comes first
		agent("t4", "explorer", "model", "opus"),
		agent("t5", "explorer", "model", "opus", "prompt", "Busca.\nMotivo de escalamiento: no basta, API_KEY=abcdef123456"),
		started("t5", "a3"), stopped("a3", file("a3")),
		agent("t6", "architect"), started("t6", "a4"), stopped("a4", file("a4")),
		agent("t7", "explorer"), // over the budget
	)
	checkHooks(t, hooks, "high (migration)", "", "", "", "", denied, "", "", "Reason for escalation", "", "", "", "", "", "", "4 subagents")
	if want := "Subagentes 4 (explorer 2, implementer 1, architect 1); escalamientos: 1; tokens: 400 de entrada y 28 de salida"; !strings.Contains(res.out, want) {
		t.Errorf("output lacks %q:\n%s", want, res.out)
	}
	if got := query(t, paths, `SELECT group_concat(reason, '') FROM agent_runs`); !strings.Contains(got, "no basta") || strings.Contains(got, "abcdef") || strings.Contains(got, "Busca") {
		t.Errorf("reasons = %q", got)
	}
	for i, dir := range watched {
		if d := diffSnapshots(before[i], snapshot(t, dir)); len(d) > 0 {
			t.Errorf("%s changed:\n%s", dir, strings.Join(d, "\n"))
		}
	}
}

func TestSessionRequests(t *testing.T) {
	_, paths := startHome(t)
	const notification = "<task-notification>\n<task-id>a1</task-id>\n<summary>done</summary></task-notification>"
	_, hooks := play(t, paths, "api", nil,
		prompt("añade un filtro"), agent("t1", "explorer"), started("t1", "a1"), agent("t2", "explorer"), agent("t3", "explorer"),
		prompt(notification), agent("t4", "explorer"), // a notice is not a message of the user
		prompt("sí, sigue"), agent("t5", "explorer"),
		prompt("Integra los pagos"), prompt("corrige una errata"), // the profile stays high
	)
	checkHooks(t, hooks, "medium", "", "", "", denied, "", denied, "medium", "", "high", "never goes down: high. Budget: up to 4")

	// After scheduling something nothing starts the budget again.
	_, hooks = play(t, paths, "api", nil,
		prompt("x"), agent("t1", "explorer"), pre("c", "CronCreate", m{"cron": "* * * * *", "prompt": "x"}), agent("t2", "explorer"),
		prompt("x"), agent("t3", "explorer"))
	checkHooks(t, hooks, "medium", "", "", "", "medium", denied)

	// A message only reaches the subagents of the session.
	_, hooks = play(t, paths, "api", nil, prompt("x"), agent("t1", "explorer"), started("t1", "a1"),
		pre("m1", "SendMessage", m{"to": "a1", "message": "x"}), pre("m2", "SendMessage", m{"to": "other", "message": "x"}))
	checkHooks(t, hooks, "medium", "", "", "", "another scope")
}

func TestSessionWithoutSubagents(t *testing.T) {
	_, paths := startHome(t)
	writeFile(t, filepath.Join(paths.ProfilesDir(), "acme.yaml"), "schema_version: 1\npreferences:\n  language: es\n  topology: solo\n")
	res, hooks := play(t, paths, "api", []string{"--task", "Integra los pagos"}, agent("t1", "reviewer"))
	checkHooks(t, hooks, "no subagents", denied)
	if !strings.Contains(res.out, "riesgo alto (pagos); sin subagentes") {
		t.Errorf("output:\n%s", res.out)
	}
}

func TestUsageUnknown(t *testing.T) {
	home, paths := startHome(t)
	good := `{"type":"assistant","message":{"id":"m","model":"m","usage":{"input_tokens":1,"output_tokens":1}}}`
	dir := filepath.Join(home, ".claude-work", "projects", "p")
	writeFile(t, filepath.Join(dir, "cut.jsonl"), good+"\n"+good[:40])
	writeFile(t, filepath.Join(home, ".claude", "projects", "p", "a.jsonl"), good) // the other instance
	files := map[string]string{"cut": filepath.Join(dir, "cut.jsonl"), "missing": filepath.Join(dir, "no.jsonl"), "empty": "", "a folder": dir,
		"other instance": filepath.Join(home, ".claude", "projects", "p", "a.jsonl"), "relative": "a.jsonl",
		"dots": dir + "/../../../.claude/projects/p/a.jsonl"}
	if os.Symlink(filepath.Join(home, ".claude", "projects", "p", "a.jsonl"), filepath.Join(dir, "link.jsonl")) == nil {
		files["link to the other instance"] = filepath.Join(dir, "link.jsonl")
	}
	for name, file := range files {
		t.Run(name, func(t *testing.T) {
			res, hooks := play(t, paths, "api", nil, prompt("x"), agent("t1", "explorer"), started("t1", "a1"), stopped("a1", file))
			checkHooks(t, hooks, "medium", "", "", "")
			if !strings.Contains(res.out, "Subagentes 1 (explorer 1); escalamientos: 0; consumo desconocido") {
				t.Errorf("output:\n%s", res.out)
			}
		})
	}
}

func TestAgentHookFailures(t *testing.T) {
	_, paths := startHome(t)
	writeFile(t, filepath.Join(sessionsDir(paths), "s1-state.json"), `{"project":"api","scope":"acme","root":"/x","limits":{"models":["haiku"]},"subagents":{"max_escalations":2}}`)
	run := func(event, input string) result {
		return runCLI(t, Deps{In: strings.NewReader(input)}, "hook", event, "s1")
	}
	call := `{"tool_name":"Agent","tool_use_id":"t1","tool_input":{"subagent_type":"client-ai-explorer"}}`
	// The session is not in the database.
	tests := []struct {
		event, input string
		code         int
	}{
		{"pre-tool-use", call, 2},
		{"pre-tool-use", `{"tool_name":"Agent","tool_input":{"subagent_type":"x"}}`, 2},
		{"pre-tool-use", `{"tool_name":"CronCreate","tool_input":{}}`, 2},
		{"pre-tool-use", `{"tool_name":"SendMessage","tool_use_id":"t","tool_input":{}}`, 2},
		{"user-prompt-submit", `{"prompt":"x"}`, 1},
		{"user-prompt-submit", `{}`, 1},
		{"user-prompt-submit", `{`, 1},
		{"post-tool-use", `{"tool_use_id":"t1","tool_response":"text"}`, 1},
		{"post-tool-use", `{"tool_use_id":"t1","tool_response":{}}`, 1},
		{"post-tool-use-failure", `{"tool_use_id":"t1"}`, 1},
		{"subagent-stop", `{"agent_type":"x"}`, 1},
		{"subagent-stop", `{"agent_type":"","agent_id":"a"}`, 0},
	}
	for _, tt := range tests {
		if res := run(tt.event, tt.input); res.code != tt.code || res.out != "" {
			t.Errorf("%s %s: exit %d, %q, %s", tt.event, tt.input, res.code, res.out, res.err)
		}
	}
	if err := os.Remove(paths.Database()); err != nil {
		t.Fatal(err)
	}
	if res := run("pre-tool-use", call); res.code != 2 {
		t.Errorf("without a database: exit %d", res.code)
	}
	if res := run("user-prompt-submit", `{"prompt":"x"}`); res.code != 1 {
		t.Errorf("without a database: exit %d", res.code)
	}
	if _, err := os.Stat(paths.Database()); err == nil {
		t.Error("a hook created the database")
	}
}
