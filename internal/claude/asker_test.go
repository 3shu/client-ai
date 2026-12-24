package claude

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/testenv"
)

func newAsker(t *testing.T) *Asker {
	t.Helper()
	a, err := NewAsker()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a
}

type reply struct {
	status int
	body   string
	err    error
}

// post sends a body as Claude Code does. token "" is the right one.
func post(ctx context.Context, a *Asker, token, body string) reply {
	server := a.Config().Servers[askServer]
	req, err := http.NewRequestWithContext(ctx, "POST", server.URL, strings.NewReader(body))
	if err != nil {
		return reply{err: err}
	}
	req.Header.Set("Authorization", server.Headers["Authorization"])
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return reply{err: err}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	return reply{res.StatusCode, string(data), err}
}

func call(tool, input string) string {
	return `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + askTool + `","arguments":{"tool_name":"` + tool + `","input":` + input + `,"tool_use_id":"t1"}}}`
}

func askFor(ctx context.Context, a *Asker, tool, input string) <-chan reply {
	out := make(chan reply, 1)
	go func() { out <- post(ctx, a, "", call(tool, input)) }()
	return out
}

func wait[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(20 * time.Second):
		t.Fatal("nothing arrived")
		panic("unreachable")
	}
}

type decision struct {
	Behavior     string
	Message      string
	UpdatedInput json.RawMessage
}

func decisionOf(t *testing.T, r reply) decision {
	t.Helper()
	var m struct {
		ID     int
		Result struct{ Content []struct{ Type, Text string } }
	}
	var d decision
	if r.err != nil || json.Unmarshal([]byte(r.body), &m) != nil || m.ID != 7 || len(m.Result.Content) != 1 ||
		json.Unmarshal([]byte(m.Result.Content[0].Text), &d) != nil {
		t.Fatalf("reply = %+v", r)
	}
	return d
}

func TestAskerPermission(t *testing.T) {
	a := newAsker(t)
	const input = `{"command":"docker ps","n":12345678901234567890}`

	got := askFor(t.Context(), a, "Bash", input)
	r := wait(t, a.Requests())
	if r.Tool != "Bash" || r.ID != "t1" || string(r.Input) != input || len(r.Questions) != 0 {
		t.Errorf("request = %+v", r)
	}
	if err := r.Allow("an answer nobody asked for"); err == nil {
		t.Error("accepts answers without questions")
	}
	select {
	case x := <-got:
		t.Fatalf("answered by itself: %+v", x)
	case <-time.After(50 * time.Millisecond):
	}
	if err := r.Allow(); err != nil {
		t.Fatal(err)
	}
	r.Deny() // too late
	if d := decisionOf(t, wait(t, got)); d.Behavior != "allow" || string(d.UpdatedInput) != input {
		t.Errorf("allowed = %+v", d)
	}
	wait(t, r.Done())

	got = askFor(t.Context(), a, "Bash", input)
	r = wait(t, a.Requests())
	r.Deny()
	r.Allow() // too late
	if d := decisionOf(t, wait(t, got)); d.Behavior != "deny" || d.Message == "" {
		t.Errorf("denied = %+v", d)
	}
}

func TestAskerQuestions(t *testing.T) {
	a := newAsker(t)
	got := askFor(t.Context(), a, "AskUserQuestion", `{"questions":[
		{"question":"Color?","header":"Color","options":[{"label":"Red","description":"warm"},{"label":"Blue"}]},
		{"question":"Sizes?","options":[{"label":"S"},{"label":"M"}],"multiSelect":true}]}`)
	r := wait(t, a.Requests())
	if q := r.Questions; len(q) != 2 || q[0].Text != "Color?" || q[0].Header != "Color" || q[0].Multi || !q[1].Multi ||
		len(q[0].Options) != 2 || q[0].Options[0] != (Option{"Red", "warm"}) {
		t.Fatalf("questions = %+v", q)
	}
	for _, bad := range [][]string{nil, {"Red"}, {"Red", " "}} {
		if err := r.Allow(bad...); err == nil {
			t.Errorf("accepts %q", bad)
		}
	}
	if err := r.Allow("Red", "S, M"); err != nil {
		t.Fatal(err)
	}
	d := decisionOf(t, wait(t, got))
	var in struct {
		Questions []any
		Answers   map[string]string
	}
	if json.Unmarshal(d.UpdatedInput, &in) != nil || d.Behavior != "allow" || len(in.Questions) != 2 || in.Answers["Color?"] != "Red" || in.Answers["Sizes?"] != "S, M" {
		t.Errorf("answered = %+v", d)
	}

	// Without questions to show there is nothing to approve.
	for _, input := range []string{`{}`, `{"questions":"x"}`, `{"questions":[{"question":""}]}`, `{"questions":[{"question":"a"},{"question":"a"}]}`} {
		if d := decisionOf(t, wait(t, askFor(t.Context(), a, "AskUserQuestion", input))); d.Behavior != "deny" {
			t.Errorf("%s = %+v", input, d)
		}
	}
}

// Closing approves nothing, whether or not the request was already shown.
func TestAskerClose(t *testing.T) {
	a := newAsker(t)
	shown := askFor(t.Context(), a, "Bash", `{}`)
	r := wait(t, a.Requests())
	waiting := askFor(t.Context(), a, "Bash", `{}`)
	time.Sleep(50 * time.Millisecond)
	a.Close()
	r.Allow()
	for _, got := range []<-chan reply{shown, waiting} {
		if x := wait(t, got); strings.Contains(x.body, "allow") {
			t.Errorf("after closing: %+v", x)
		}
	}
	wait(t, r.Done())
	a.Close()
}

// If Claude Code goes away, as when interrupting, the request is withdrawn.
func TestAskerWithdrawn(t *testing.T) {
	a := newAsker(t)
	ctx, cancel := context.WithCancel(t.Context())
	askFor(ctx, a, "Bash", `{}`)
	r := wait(t, a.Requests())
	cancel()
	wait(t, r.Done())
}

func TestAskerRejects(t *testing.T) {
	a := newAsker(t)
	for _, token := range []string{"Bearer wrong", "Bearer ", a.token, "Bearer " + a.token + "x"} {
		if r := post(t.Context(), a, token, call("Bash", `{}`)); r.status != http.StatusUnauthorized {
			t.Errorf("token %q = %+v", token, r)
		}
	}
	for name, body := range map[string]string{
		"not json":       `{`,
		"another tool":   strings.Replace(call("Bash", `{}`), askTool, "other", 1),
		"no tool name":   call("", `{}`),
		"no input":       call("Bash", `null`),
		"input is text":  call("Bash", `"x"`),
		"unknown method": `{"jsonrpc":"2.0","id":7,"method":"resources/list"}`,
	} {
		if r := post(t.Context(), a, "", body); !strings.Contains(r.body, `"error"`) {
			t.Errorf("%s = %+v", name, r)
		}
	}
	select {
	case r := <-a.Requests():
		t.Errorf("a rejected call was shown: %+v", r)
	default:
	}
	if b := newAsker(t); a.token == b.token || len(a.token) < 26 {
		t.Error("weak token")
	}
	if u := a.Config().Servers[askServer].URL; !strings.HasPrefix(u, "http://127.0.0.1:") {
		t.Errorf("listens on %s", u)
	}
}

func TestAskerHandshake(t *testing.T) {
	a := newAsker(t)
	if r := post(t.Context(), a, "", `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`); !strings.Contains(r.body, `"protocolVersion":"2025-06-18"`) || !strings.Contains(r.body, `"id":0`) || !strings.Contains(r.body, `"tools":{}`) {
		t.Errorf("initialize = %+v", r)
	}
	if r := post(t.Context(), a, "", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); r.status != http.StatusAccepted || r.body != "" {
		t.Errorf("notification = %+v", r)
	}
	if r := post(t.Context(), a, "", `{"jsonrpc":"2.0","id":"x","method":"tools/list"}`); !strings.Contains(r.body, `"name":"`+askTool+`"`) || !strings.Contains(r.body, `"id":"x"`) {
		t.Errorf("tools/list = %+v", r)
	}
}

// A conversation asks through the tool it was given, and an interruption
// withdraws what it had asked.
func TestConversationAsks(t *testing.T) {
	a := newAsker(t)
	dir := t.TempDir()
	settings, mcp := filepath.Join(dir, "settings.json"), filepath.Join(dir, "mcp.json")
	config, err := json.Marshal(a.Config())
	if err != nil {
		t.Fatal(err)
	}
	for file, data := range map[string]string{settings: "{}", mcp: string(config)} {
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := NewConversation(t.Context(), core.ClaudeInstance{Executable: testenv.FakeClaude()}, dir, StreamArgs(settings, mcp, "sonnet", "", ""))
	defer c.Close()

	for _, yes := range []bool{true, false} {
		send(t, c, "ask")
		until(t, c, EventTool)
		if r := wait(t, a.Requests()); yes {
			r.Allow()
		} else {
			r.Deny()
		}
		for _, e := range until(t, c, EventResult) {
			if e.Kind == EventToolResult && e.Failed == yes {
				t.Errorf("yes = %v: %+v", yes, e)
			}
		}
	}

	send(t, c, "ask")
	until(t, c, EventTool)
	r := wait(t, a.Requests())
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	until(t, c, EventInterrupted)
	wait(t, r.Done())
}

// Through a proxy, the token would leave the computer.
func TestAvoidProxy(t *testing.T) {
	for _, c := range []struct{ upper, lower, want string }{
		{"", "", "127.0.0.1"},
		{"a.example, b.example", "", "a.example, b.example,127.0.0.1"},
		{"", "a.example", "a.example,127.0.0.1"},
		{"*", "", "*"},
	} {
		s := Settings{Env: map[string]string{"X": "1"}}
		s.AvoidProxy(func(k string) string { return map[string]string{"NO_PROXY": c.upper, "no_proxy": c.lower}[k] })
		if s.Env["NO_PROXY"] != c.want || s.Env["no_proxy"] != c.want || s.Env["X"] != "1" {
			t.Errorf("%+v: env = %v", c, s.Env)
		}
	}
}
