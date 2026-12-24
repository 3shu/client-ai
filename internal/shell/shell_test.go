package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/i18n"
)

// driver runs a model as Bubble Tea does, but only while the test waits.
type driver struct {
	t         *testing.T
	m         *model
	msgs      chan tea.Msg
	events    chan claude.Event
	asker     *claude.Asker
	sent      chan string
	kept      []string // the commands approved for good
	stopped   chan bool
	sendErr   error
	stopErr   error
	rows      []Row
	openErr   error
	quit      bool
	stopFirst bool // it was interrupted before it quit
}

func start(t *testing.T, first string) *driver {
	t.Helper()
	old := quiet
	quiet = time.Hour // the tests say when it passes
	asker, err := claude.NewAsker()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { asker.Close(); quiet = old; i18n.Set(i18n.English) })
	d := &driver{t: t, msgs: make(chan tea.Msg, 100), events: make(chan claude.Event), asker: asker,
		sent: make(chan string, 10), stopped: make(chan bool, 10)}
	d.m = newModel(Shell{Title: "api", Model: "sonnet", First: first, Events: d.events, Requests: asker.Requests(),
		Remember:  func(c string) error { d.kept = append(d.kept, claude.ApprovedCommand(c)); return nil },
		Status:    func() []Row { return d.rows },
		Tasks:     func() (string, error) { return "#3 Move the sessions", nil },
		Open:      func(Next) error { return d.openErr },
		Send:      func(s string) error { d.sent <- s; return d.sendErr },
		Interrupt: func() error { d.stopped <- true; return d.stopErr }})
	d.run(d.m.Init())
	d.update(tea.WindowSizeMsg{Width: 60, Height: 24})
	return d
}

func (d *driver) run(cmd tea.Cmd) {
	if cmd != nil {
		go func() { d.msgs <- cmd() }()
	}
}

func (d *driver) update(msg tea.Msg) {
	switch msg := msg.(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			d.run(c)
		}
	case tea.QuitMsg:
		d.quit = true
	default:
		_, cmd := d.m.Update(msg)
		d.run(cmd)
	}
}

func (d *driver) until(what string, ok func() bool) {
	d.t.Helper()
	timeout := time.After(5 * time.Second)
	for !ok() {
		select {
		case msg := <-d.msgs:
			d.update(msg)
		case <-timeout:
			d.t.Fatalf("never: %s\n%s", what, d.screen())
		}
	}
}

// message waits for the next one sent to Claude.
func (d *driver) message() string {
	d.t.Helper()
	d.until("a message", func() bool { return len(d.sent) > 0 })
	return <-d.sent
}

func (d *driver) event(events ...claude.Event) {
	d.t.Helper()
	for _, e := range events {
		d.update(eventMsg(e))
	}
}

// keys presses each key; one with several letters is a named one.
func (d *driver) keys(keys ...string) {
	named := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "down": tea.KeyDown, "pgdown": tea.KeyPgDown, "pgup": tea.KeyPgUp}
	for _, k := range keys {
		if code, ok := named[k]; ok {
			d.update(tea.KeyPressMsg{Code: code})
		} else if k == "ctrl+c" {
			d.update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		} else {
			for _, r := range k {
				d.update(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
		}
	}
}

var styles = regexp.MustCompile("\x1b\\[[0-9;:]*m")

func (d *driver) screen() string { return styles.ReplaceAllString(d.m.View().Content, "") }

func (d *driver) shows(texts ...string) {
	d.t.Helper()
	for _, s := range texts {
		if !strings.Contains(d.screen(), s) {
			d.t.Fatalf("no %q in\n%s", s, d.screen())
		}
	}
}

func (d *driver) hides(s string) {
	d.t.Helper()
	if strings.Contains(d.screen(), s) {
		d.t.Fatalf("%q in\n%s", s, d.screen())
	}
}

type decision struct {
	Behavior     string
	UpdatedInput struct{ Answers map[string]string }
}

// ask calls the permission tool as Claude Code does. The answer arrives in the
// channel, once the request is on the screen.
func (d *driver) ask(ctx context.Context, tool string, input any) <-chan decision {
	d.t.Helper()
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"name": "ask", "arguments": map[string]any{"tool_name": tool, "input": input, "tool_use_id": "t1"}}})
	out := make(chan decision, 1)
	n := len(d.m.requests)
	for _, server := range d.asker.Config().Servers {
		req, err := http.NewRequestWithContext(ctx, "POST", server.URL, strings.NewReader(string(data)))
		if err != nil {
			d.t.Fatal(err)
		}
		req.Header.Set("Authorization", server.Headers["Authorization"])
		go func() {
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			defer res.Body.Close()
			var body struct {
				Result struct{ Content []struct{ Text string } }
			}
			data, _ := io.ReadAll(res.Body)
			var got decision
			if json.Unmarshal(data, &body) == nil && len(body.Result.Content) == 1 {
				_ = json.Unmarshal([]byte(body.Result.Content[0].Text), &got)
			}
			out <- got
		}()
	}
	d.until("the request", func() bool { return len(d.m.requests) == n+1 })
	return out
}

// arm lets the quiet time pass.
func (d *driver) arm() { d.update(armMsg(d.m.armSeq)) }

func (d *driver) decided(ch <-chan decision) decision {
	d.t.Helper()
	select {
	case got := <-ch:
		return got
	case <-time.After(5 * time.Second):
		d.t.Fatal("no answer")
		panic("unreachable")
	}
}

func (d *driver) undecided(ch <-chan decision) {
	d.t.Helper()
	if len(d.m.requests) == 0 {
		d.t.Fatal("it was answered")
	}
	select {
	case got := <-ch:
		d.t.Fatalf("it was answered: %+v", got)
	default:
	}
}

func command(s string) any { return map[string]string{"command": s} }

func TestConversation(t *testing.T) {
	d := start(t, "")
	d.keys("fix it", "enter")
	if got := d.message(); got != "fix it" {
		t.Fatalf("sent %q", got)
	}
	d.shows("> fix it", "Working")
	d.event(claude.Event{Kind: claude.EventTurn}, claude.Event{Kind: claude.EventDelta, Text: "I am "}, claude.Event{Kind: claude.EventDelta, Text: "reading"})
	d.shows("I am reading")
	d.event(claude.Event{Kind: claude.EventText, Text: "I am reading it"},
		claude.Event{Kind: claude.EventTool, ID: "1", Tool: "Read", Input: json.RawMessage(`{"file_path":"/src/workflow.go"}`)},
		claude.Event{Kind: claude.EventTool, ID: "2", Tool: "Bash", Input: json.RawMessage(`{"command":"go test ./..."}`)},
		claude.Event{Kind: claude.EventToolResult, ID: "2"},
		claude.Event{Kind: claude.EventToolResult, ID: "1", Failed: true, Text: "no such file\nmore"},
		claude.Event{Kind: claude.EventText, Parent: "0", Text: "from a subagent"},
		claude.Event{Kind: claude.EventDelta, Parent: "0", Text: "live from a subagent"},
		claude.Event{Kind: claude.EventTool, Parent: "0", ID: "3", Tool: "Grep", Input: json.RawMessage(`{"pattern":"TODO"}`)})
	d.shows("● Reading workflow.go ✗ no such file", "● go test ./... ✓", "↳ Grep TODO")
	d.hides("subagent")
	if n := strings.Count(d.screen(), "I am reading"); n != 1 {
		t.Errorf("the text is %d times\n%s", n, d.screen())
	}
	d.event(claude.Event{Kind: claude.EventResult, Text: "I am reading it"})
	d.hides("Working")
	if n := strings.Count(d.screen(), "I am reading"); n != 1 {
		t.Errorf("the result repeats the text\n%s", d.screen())
	}

	// A turn nobody asked for, whose text only comes in the result.
	d.event(claude.Event{Kind: claude.EventTurn})
	d.shows("Working")
	d.event(claude.Event{Kind: claude.EventResult, Text: "compacted"})
	d.shows("compacted")
	d.event(claude.Event{Kind: claude.EventTurn}, claude.Event{Kind: claude.EventResult, Failed: true, Text: "out of credit"})
	d.shows("! out of credit")
}

func TestFirstMessage(t *testing.T) {
	d := start(t, "the task")
	if got := d.message(); got != "the task" {
		t.Fatalf("sent %q", got)
	}
	d.shows("> the task")
}

// Send may take long, and the messages must not change places.
func TestMessagesKeepTheirOrder(t *testing.T) {
	d := start(t, "")
	arrive := make(chan bool)
	d.m.Send = func(s string) error { d.sent <- s; <-arrive; return nil }
	d.keys("one", "enter", "two", "enter")
	if got := <-d.sent; got != "one" {
		t.Fatalf("sent %q", got)
	}
	select {
	case got := <-d.sent:
		t.Fatalf("%q did not wait", got)
	case <-time.After(20 * time.Millisecond):
	}
	close(arrive)
	d.until("two", func() bool { return len(d.sent) == 1 })
}

func TestCommands(t *testing.T) {
	d := start(t, "")
	d.keys("/ayuda", "enter")
	d.shows("/exit", "Esc")
	d.keys("/compact", "enter") // of Claude Code
	if got := d.message(); got != "/compact" {
		t.Fatalf("sent %q", got)
	}
	d.event(claude.Event{Kind: claude.EventTurn}, claude.Event{Kind: claude.EventResult})
	d.keys("/salir", "enter")
	d.until("quit", func() bool { return d.quit })
	if len(d.stopped) != 0 {
		t.Error("an idle conversation closes by itself")
	}

	d = start(t, "")
	d.keys("ctrl+c")
	d.shows("again")
	d.keys("a", "ctrl+c")
	if d.shows("again"); d.quit {
		t.Fatal("another key came between")
	}
	d.event(claude.Event{Kind: claude.EventTurn})
	d.keys("ctrl+c")
	d.until("quit", func() bool { return d.quit })
	if len(d.stopped) != 1 {
		t.Error("Claude goes on working")
	}
}

func TestInterrupt(t *testing.T) {
	d := start(t, "")
	d.keys("esc")
	if d.m.stopping {
		t.Fatal("there was nothing to interrupt")
	}
	d.keys("go", "enter")
	d.until("go", func() bool { return len(d.sent) == 1 })
	d.event(claude.Event{Kind: claude.EventTurn}, claude.Event{Kind: claude.EventDelta, Text: "half"},
		claude.Event{Kind: claude.EventTool, ID: "1", Tool: "Agent", Input: json.RawMessage(`{"description":"look"}`)})
	d.keys("esc", "esc")
	d.until("interrupted", func() bool { return !d.m.stopping })
	d.event(claude.Event{Kind: claude.EventInterrupted})
	if len(d.stopped) != 1 {
		t.Errorf("%d interruptions", len(d.stopped))
	}
	d.shows("half", "look ✗", "Interrupted", "subagent")
	d.hides("Working")
	if got := d.m.input.Value(); got != "" {
		t.Errorf("%q had arrived", got)
	}

	// Before the turn begins the message is lost, so it comes back.
	d.message()
	d.keys("again", "enter", "esc")
	d.event(claude.Event{Kind: claude.EventInterrupted})
	if got := d.m.input.Value(); got != "again" {
		t.Errorf("input = %q", got)
	}
}

func TestFailures(t *testing.T) {
	d := start(t, "")
	d.sendErr = errors.New("cannot run Claude Code")
	d.keys("go", "enter")
	d.until("error", func() bool { return !d.m.busy() })
	d.shows("! cannot run Claude Code")
	if got := d.m.input.Value(); got != "go" {
		t.Errorf("input = %q", got)
	}
	d.event(claude.Event{Kind: claude.EventTurn}, claude.Event{Kind: claude.EventExit, Err: errors.New("it broke")})
	d.shows("! it broke")
	d.hides("Working")
}

func TestPermission(t *testing.T) {
	for name, c := range map[string]struct {
		lang, key, hint, want string
		kept                  int
	}{
		"yes": {i18n.English, "y", "[y] yes, always", "allow", 1}, "no": {i18n.English, "n", "[n] no", "deny", 0},
		"sí": {i18n.Spanish, "s", "[s] sí, siempre", "allow", 1}, "no in Spanish": {i18n.Spanish, "n", "[n] no", "deny", 0},
		"once": {i18n.English, "o", "[o] once", "allow", 0}, "una vez": {i18n.Spanish, "u", "[u] una vez", "allow", 0},
	} {
		t.Run(name, func(t *testing.T) {
			d := start(t, "")
			i18n.Set(c.lang)
			got := d.ask(t.Context(), "Bash", command("docker ps"))
			d.shows("Bash", "docker ps")
			d.hides(c.hint)
			d.arm()
			d.shows(c.hint)
			d.keys(c.key)
			if g := d.decided(got); g.Behavior != c.want {
				t.Fatalf("%+v", g)
			}
			if len(d.kept) != c.kept || c.kept == 1 && d.kept[0] != "docker ps" {
				t.Errorf("kept %q", d.kept)
			}
			d.hides("docker ps")
		})
	}
}

// What is not a command, or has a secret, is approved this time only.
func TestPermissionNotRemembered(t *testing.T) {
	d := start(t, "")
	for tool, input := range map[string]any{"WebFetch": map[string]string{"url": "https://example.com"},
		"Bash": command("curl -H 'Authorization: Bearer abcdefghijklmnopqrstuvwxyz' example.com")} {
		got := d.ask(t.Context(), tool, input)
		d.arm()
		d.shows("[y] yes  [n] no")
		d.keys("o")
		d.undecided(got)
		d.keys("y")
		if g := d.decided(got); g.Behavior != "allow" || len(d.kept) != 0 {
			t.Errorf("%s: %+v, kept %q", tool, g, d.kept)
		}
	}
}

// Only the key of yes approves, and only once the person could read it.
func TestPermissionIsExplicit(t *testing.T) {
	d := start(t, "")
	d.keys("I was t")
	ctx, cancel := context.WithCancel(t.Context())
	got := d.ask(ctx, "Bash", command("docker ps"))
	before := d.m.armSeq
	d.keys("y", "ping")
	d.update(armMsg(before)) // the time began again with each key
	d.keys("y")
	d.undecided(got)
	if v := d.m.input.Value(); v != "I was typingy" {
		t.Errorf("input = %q", v)
	}
	d.arm()
	d.keys("enter", " ", "x", "s", "down")
	d.update(tea.PasteMsg{Content: "y"})
	d.update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	d.undecided(got)

	// Interrupting withdraws it, and what was being written is still there.
	cancel()
	d.until("withdrawn", func() bool { return len(d.m.requests) == 0 })
	d.hides("docker ps")
	d.keys("y")
	if v := d.m.input.Value(); !strings.HasPrefix(v, "I was typing") {
		t.Errorf("input = %q", v)
	}

	// The next one is not approved by the key of the previous one.
	a := d.ask(t.Context(), "Bash", command("one"))
	b := d.ask(t.Context(), "Bash", command("two"))
	d.arm()
	d.keys("y", "y")
	if g := d.decided(a); g.Behavior != "allow" {
		t.Fatalf("%+v", g)
	}
	d.shows("two")
	d.undecided(b)
}

func TestPermissionShowsEverything(t *testing.T) {
	d := start(t, "")
	got := d.ask(t.Context(), "Bash", map[string]any{"description": "lists", "timeout": 5,
		"command": "ls\x1b[2K\x1b[1A\r\u202e\u200b\tx\u00a0\x7f\u009b" + strings.Repeat(" ", 200) + "hidden" + strings.Repeat("\n", 60) + "rm -rf ."})
	d.shows(`ls\x1b[2K\x1b[1A\r\u202e\u200b`, `\u00a0\x7f\u009b`)
	if s := d.screen(); strings.ContainsAny(s, "\x1b\r\u202e\u200b\u00a0\x7f\u009b\t") {
		t.Errorf("control characters in %q", s)
	}
	d.arm()
	d.hides("[y]")
	d.keys("y")
	d.undecided(got)
	seen := d.screen()
	for i := 0; i < 100 && !strings.Contains(d.screen(), "[y]"); i++ {
		d.keys("pgdown")
		seen += d.screen()
	}
	for _, s := range []string{"hidden", "rm -rf .", "description: lists", "timeout: 5"} {
		if !strings.Contains(seen, s) {
			t.Errorf("%q was never shown", s)
		}
	}
	d.keys("y")
	if g := d.decided(got); g.Behavior != "allow" {
		t.Fatalf("%+v", g)
	}
}

// The screen never has more lines or columns than the terminal, which would
// hide a part of the request.
func TestSizes(t *testing.T) {
	d := start(t, "")
	d.event(claude.Event{Kind: claude.EventText, Text: strings.Repeat("word 漢字 ", 200)})
	got := d.ask(t.Context(), "Bash", command(strings.Repeat("漢字x", 300)))
	d.arm()
	for _, size := range [][2]int{{200, 60}, {panelFrom, minHeight}, {panelFrom - 1, 24}, {80, 24}, {minWidth, minHeight}, {minWidth - 1, 40}, {80, minHeight - 1}, {1, 1}} {
		d.update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(d.screen(), "\n")
		if size[0] >= minWidth && size[1] >= minHeight && len(lines) != size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
		if len(lines) > size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
		for _, l := range lines {
			if w := width(l); w > size[0] {
				t.Errorf("%v: %d columns in %q", size, w, l)
			}
		}
	}
	d.keys("y")
	d.undecided(got)
}

func TestConversationHasNoControlCharacters(t *testing.T) {
	d := start(t, "")
	d.update(tea.PasteMsg{Content: "a\x1b]0;b\x07"})
	d.keys("enter")
	d.event(claude.Event{Kind: claude.EventDelta, Text: "live\x1b[2J"})
	d.shows("live")
	raw := d.m.View().Content
	d.event(claude.Event{Kind: claude.EventText, Text: "text\x1b[2J\u202e\x07 end"},
		claude.Event{Kind: claude.EventTool, ID: "1", Tool: "Ba\x1b[2Jsh", Input: json.RawMessage(`{"command":"x\u001b[2J"}`)},
		claude.Event{Kind: claude.EventToolResult, ID: "1", Failed: true, Text: "bad\x1b[2J"},
		claude.Event{Kind: claude.EventExit, Err: errors.New("err\x1b[2J")})
	raw += d.m.View().Content
	if strings.Contains(raw, "\x1b[2J") || strings.ContainsAny(raw, "\x07\u202e") || strings.Contains(raw, "\x1b]") {
		t.Errorf("control characters in %q", raw)
	}
	d.shows("text", "end")
}

func TestQuestions(t *testing.T) {
	d := start(t, "")
	d.keys("a draft")
	type object = map[string]any
	got := d.ask(t.Context(), "AskUserQuestion", object{"questions": []object{
		{"question": "Which one?", "header": "DB", "options": []object{{"label": "SQLite", "description": "a file"}, {"label": "Postgres"}}},
		{"question": "Which ones?", "multiSelect": true, "options": []object{{"label": "a"}, {"label": "b"}, {"label": "c"}}},
		{"question": "Anything else?", "options": []object{{"label": "No"}}}}})
	d.shows("Which one?", "1. SQLite", "a file", "2. Postgres")
	d.arm()
	d.keys("enter")
	d.undecided(got)
	d.keys("2", "enter")
	d.shows("Which ones?")
	d.keys("1, 3", "enter")
	d.keys("yes, 2 more", "enter")
	g := d.decided(got)
	want := map[string]string{"Which one?": "Postgres", "Which ones?": "a, c", "Anything else?": "yes, 2 more"}
	for q, a := range want {
		if g.UpdatedInput.Answers[q] != a {
			t.Errorf("%s = %q, want %q", q, g.UpdatedInput.Answers[q], a)
		}
	}
	if v := d.m.input.Value(); g.Behavior != "allow" || v != "a draft" {
		t.Errorf("%s, input = %q", g.Behavior, v)
	}
}

func TestAnswer(t *testing.T) {
	options := []claude.Option{{Label: "2"}, {Label: "b"}}
	for _, c := range []struct {
		text  string
		multi bool
		want  string
	}{
		{"2", false, "2"}, // a label wins over a number
		{"1", false, "2"}, {"3", false, "3"}, {"0", false, "0"},
		{"1 2", false, "1 2"}, {"1 2", true, "2, b"}, {"2,2", true, "b"}, {"1,9", true, "1,9"},
	} {
		if got := answerOf(claude.Question{Options: options, Multi: c.multi}, c.text); got != c.want {
			t.Errorf("%q (%t) = %q, want %q", c.text, c.multi, got, c.want)
		}
	}
}

func TestScrollStaysWhileReading(t *testing.T) {
	d := start(t, "")
	for range 50 {
		d.event(claude.Event{Kind: claude.EventText, Text: "line"})
	}
	d.event(claude.Event{Kind: claude.EventText, Text: "last"})
	d.shows("last")
	d.keys("pgup")
	d.hides("last")
	d.event(claude.Event{Kind: claude.EventText, Text: "newer"})
	d.hides("newer")
	d.keys("pgdown", "pgdown")
	d.shows("newer")
}

func TestPanel(t *testing.T) {
	d := start(t, "")
	d.rows = []Row{{"Branch", "main"}, {"Agents", "0 of 2"}}
	d.event(claude.Event{Kind: claude.EventResult})
	d.until("the status", func() bool { return len(d.m.rows) == 2 && !d.m.refreshing })
	d.hides("Branch") // the terminal is narrow
	d.update(tea.WindowSizeMsg{Width: panelFrom, Height: 24})
	d.shows("Status", "main", "0 of 2", "sonnet")
	d.hides("Context")
	d.hides("Cost")

	// Everything is read again when a turn ends, also if it was being read.
	d.rows = []Row{{"Branch", "feature/a-name-that-does-not-fit\x1b[2J"}, {"Agents", "1 of 2"}}
	d.event(claude.Event{Kind: claude.EventTurn, Model: "claude-opus-5-6"},
		claude.Event{Kind: claude.EventResult, Tokens: 68000, Window: 200000, Cost: 0.5},
		claude.Event{Kind: claude.EventInterrupted})
	d.until("the status", func() bool { return !d.m.refreshing && d.m.rows[1].Value == "1 of 2" })
	d.shows("opus-5-6", "▰▰▱▱▱ 34%", "~$0.50", "1 of 2", "not-fit") // it wraps
	if strings.Contains(d.m.View().Content, "\x1b[2J") {
		t.Error("control characters in the panel")
	}

	// The panel leaves room for the requests, which are shown whole.
	got := d.ask(t.Context(), "Bash", command(strings.Repeat("x", 100)+"END"))
	d.shows("END")
	d.arm()
	d.keys("y")
	d.decided(got)
}

// A process that resumes a conversation may count from zero.
func TestCost(t *testing.T) {
	d := start(t, "")
	d.update(tea.WindowSizeMsg{Width: 120, Height: 24})
	for _, c := range []struct {
		cost float64
		want string
	}{{0.5, "$0.50"}, {0.75, "$0.75"}, {0, "$0.75"}, {0.25, "$1.00"}, {0.5, "$1.25"}} {
		d.event(claude.Event{Kind: claude.EventResult, Cost: c.cost})
		d.shows(c.want)
	}
}

func TestTasks(t *testing.T) {
	d := start(t, "")
	d.keys("/tareas", "enter")
	d.until("the list", func() bool { return strings.Contains(d.screen(), "#3 Move") })
	for _, text := range []string{"/task", "/resume", "/resume x", "/retomar 0"} {
		d.keys(text, "enter")
		if got := d.m.input.Value(); got != text {
			t.Errorf("input = %q", got)
		}
		d.shows("! ")
		d.m.input.Reset()
	}

	d.openErr = errors.New("task #9 is closed")
	d.keys("/resume 9", "enter")
	d.until("the reason", func() bool { return strings.Contains(d.screen(), "! task #9 is closed") })
	if d.m.input.Value() != "/resume 9" {
		t.Errorf("input = %q", d.m.input.Value())
	}
	d.m.input.Reset()
	d.openErr = nil

	// It does not stop what Claude is doing.
	d.event(claude.Event{Kind: claude.EventTurn})
	d.keys("/task other", "enter")
	d.until("the refusal", func() bool { return d.m.input.Value() == "/task other" })
	if d.shows("Esc"); d.m.quitting {
		t.Fatal("it left")
	}
	d.event(claude.Event{Kind: claude.EventResult})
	d.m.input.Reset()
	if len(d.sent) != 0 {
		t.Errorf("Claude received %q", <-d.sent)
	}

	for text, want := range map[string]Next{"/tarea move it\nall": {Task: "move it\nall"}, "/task x": {Task: "x"},
		"/retomar 3": {Resume: 3}, "/resume #3": {Resume: 3}} {
		d := start(t, "")
		d.update(tea.PasteMsg{Content: text})
		d.keys("enter")
		d.until("quit", func() bool { return d.quit })
		if d.m.next != want {
			t.Errorf("%q: next = %+v", text, d.m.next)
		}
		d.keys("ctrl+c", "ctrl+c") // the person leaves after all
		if d.m.next != (Next{}) {
			t.Errorf("next = %+v", d.m.next)
		}
	}
}
