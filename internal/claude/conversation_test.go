package claude

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/testenv"
)

func talk(t *testing.T) *Conversation {
	t.Helper()
	testenv.ResetInvocations(t)
	settings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settings, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	inst := core.ClaudeInstance{Name: "personal", Executable: testenv.FakeClaude()}
	c := NewConversation(context.Background(), inst, t.TempDir(), StreamArgs(settings, "mcp.json", "sonnet", "", ""))
	t.Cleanup(func() { c.Close() })
	return c
}

func send(t *testing.T, c *Conversation, text string) {
	t.Helper()
	if err := c.Send(text); err != nil {
		t.Fatal(err)
	}
}

// until returns the events up to the first of a kind.
func until(t *testing.T, c *Conversation, kind EventKind) []Event {
	t.Helper()
	var got []Event
	timeout := time.After(20 * time.Second)
	for {
		select {
		case e, ok := <-c.Events():
			if !ok {
				t.Fatalf("closed before %v: %+v", kind, got)
			}
			if got = append(got, e); e.Kind == kind {
				return got
			}
		case <-timeout:
			t.Fatalf("no %v: %+v", kind, got)
		}
	}
}

func kinds(l []Event) (k []EventKind) {
	for _, e := range l {
		k = append(k, e.Kind)
	}
	return k
}

var plainTurn = []EventKind{EventTurn, EventDelta, EventDelta, EventText, EventResult}

func TestConversationTurns(t *testing.T) {
	c := talk(t)
	for _, text := range []string{"one", "two\nlines «ñ»"} {
		send(t, c, text)
		got := until(t, c, EventResult)
		if !slices.Equal(kinds(got), plainTurn) {
			t.Fatalf("events = %+v", got)
		}
		if got[0].Model != "claude-sonnet-5-6" || got[1].Text+got[2].Text != "echo: "+text || got[3].Text != "echo: "+text {
			t.Errorf("events = %+v", got)
		}
		if r := got[4]; r.Failed || r.Tokens != 2007 || r.Window != 200000 || r.Cost != 0.5 {
			t.Errorf("result = %+v", r)
		}
	}
	if err := c.Close(); err != nil {
		t.Error(err)
	}
	if e, ok := <-c.Events(); ok {
		t.Errorf("after closing: %+v", e)
	}
	if err := c.Send("more"); err == nil {
		t.Error("a closed conversation accepts messages")
	}
	inv := testenv.Invocations(t)
	if len(inv) != 1 {
		t.Fatalf("%d processes for two turns", len(inv))
	}
	if a := strings.Join(inv[0].Args, " "); !strings.HasPrefix(a, "-p --input-format stream-json --output-format stream-json --verbose --include-partial-messages ") ||
		!strings.Contains(a, "--strict-mcp-config") || !strings.Contains(a, "--mcp-config mcp.json --permission-prompt-tool mcp__client-ai__ask ") || !strings.Contains(a, "--session-id ") || strings.Contains(a, "one") {
		t.Errorf("args = %s", a)
	}
}

func TestConversationEvents(t *testing.T) {
	c := talk(t)
	send(t, c, "noise")
	if got := until(t, c, EventResult); !slices.Equal(kinds(got), plainTurn) {
		t.Errorf("noise = %v", kinds(got))
	}

	send(t, c, "tool")
	got := until(t, c, EventResult)
	if len(got) != 10 {
		t.Fatalf("tool = %+v", got)
	}
	if e := got[2]; e.Kind != EventTool || e.ID != "t1" || e.Tool != "Bash" || string(e.Input) != `{"command":"go test"}` {
		t.Errorf("tool = %+v", e)
	}
	if e := got[3]; e.Kind != EventText || e.Parent != "t0" || e.Text != "from below" {
		t.Errorf("subagent = %+v", e)
	}
	if e := got[4]; e.Kind != EventToolResult || e.ID != "t1" || !e.Failed || e.Text != "no" {
		t.Errorf("failed tool = %+v", e)
	}
	if e := got[5]; e.Kind != EventToolResult || e.ID != "t2" || e.Failed || e.Text != "yes" {
		t.Errorf("tool result = %+v", e)
	}
	if e := got[9]; e.Tokens != 2007 { // the ones of the subagent do not count
		t.Errorf("tokens = %d", e.Tokens)
	}

	send(t, c, "later")
	until(t, c, EventResult)
	if got := until(t, c, EventResult); !slices.Equal(kinds(got), plainTurn) || got[3].Text != "echo: on my own" {
		t.Errorf("turn without a message = %+v", got)
	}

	send(t, c, "fail")
	got = until(t, c, EventResult)
	if e := got[len(got)-1]; !e.Failed || e.Text != "one\ntwo" {
		t.Errorf("failed turn = %+v", e)
	}
}

func TestConversationExit(t *testing.T) {
	c := talk(t)
	send(t, c, "crash")
	got := until(t, c, EventExit)
	if e := got[len(got)-1]; e.Err == nil || !strings.Contains(e.Err.Error(), "it broke") {
		t.Errorf("exit = %+v", e)
	}
	send(t, c, "again") // the same conversation
	until(t, c, EventResult)
	checkProcesses(t, "--session-id", "--resume")
}

func TestConversationInterrupt(t *testing.T) {
	c := talk(t)
	if err := c.Interrupt(); err != nil { // nothing to stop
		t.Error(err)
	}
	send(t, c, "wait")
	until(t, c, EventDelta)
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	if got := until(t, c, EventInterrupted); len(got) != 1 {
		t.Errorf("interrupted = %+v", got)
	}
	send(t, c, "next")
	if got := until(t, c, EventResult); !slices.Equal(kinds(got), plainTurn) {
		t.Errorf("after interrupting = %+v", got)
	}
	checkProcesses(t, "--session-id", "--resume")
}

// Before init there is no conversation to resume: it starts again.
func TestConversationInterruptedBeforeInit(t *testing.T) {
	c := talk(t)
	send(t, c, "hang")
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	until(t, c, EventInterrupted)
	send(t, c, "next")
	until(t, c, EventResult)
	for _, i := range testenv.Invocations(t) { // the first may not have got to be recorded
		if slices.Contains(i.Args, "--resume") {
			t.Errorf("args = %q", i.Args)
		}
	}
}

// Closing does not need anyone to read the events, nor waits for an answer.
func TestConversationCloseBusy(t *testing.T) {
	old := closeGrace
	closeGrace = 200 * time.Millisecond
	t.Cleanup(func() { closeGrace = old })
	c := talk(t)
	send(t, c, "wait")
	done := make(chan error, 1)
	go func() { done <- c.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not return")
	}
}

func TestConversationDoesNotStart(t *testing.T) {
	c := NewConversation(context.Background(), core.ClaudeInstance{Executable: filepath.Join(t.TempDir(), "none")}, t.TempDir(), nil)
	defer c.Close()
	if err := c.Send("hello"); err == nil {
		t.Error("no error")
	}
}

// checkProcesses compares the flag that chose the conversation in each
// process, and that all of them name the same one.
func checkProcesses(t *testing.T, flags ...string) {
	t.Helper()
	inv := testenv.Invocations(t)
	if len(inv) != len(flags) {
		t.Fatalf("%d processes, want %d", len(inv), len(flags))
	}
	ids := map[string]bool{}
	for n, flag := range flags {
		i := slices.Index(inv[n].Args, flag)
		if i < 0 {
			t.Fatalf("process %d without %s: %q", n, flag, inv[n].Args)
		}
		ids[inv[n].Args[i+1]] = true
	}
	if len(ids) != 1 {
		t.Errorf("conversations = %v", ids)
	}
}
