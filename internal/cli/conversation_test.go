package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/testenv"
)

// A conversation of a prepared session, with its real settings and hooks: an
// interruption stays in the same session and does not repeat the context.
func TestConversationOfASession(t *testing.T) {
	_, paths := startHome(t)
	t.Chdir(repoDir(t, paths, "api"))
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	testenv.ResetInvocations(t)
	ctx := context.Background()
	var out, errOut bytes.Buffer
	s, err := prepareSession(ctx, terminal(""), &out, &errOut, startOptions{shell: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut.String())
	}
	defer s.close()
	c := claude.NewConversation(ctx, s.inst, s.root, claude.StreamArgs(s.settingsFile, s.mcpFile, s.model, s.plugin, claude.Agents(s.eff)))
	defer c.Close()
	send := func(text string) {
		t.Helper()
		if err := c.Send(text); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(kind claude.EventKind) {
		t.Helper()
		timeout := time.After(20 * time.Second)
		for {
			select {
			case e := <-c.Events():
				if e.Kind == kind {
					return
				}
			case <-timeout:
				t.Fatalf("no %s", kind)
			}
		}
	}
	send("wait")
	wait(claude.EventDelta)
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	wait(claude.EventInterrupted)
	send("next")
	wait(claude.EventResult)
	send("ask")
	wait(claude.EventTool)
	(<-s.asker.Requests()).Allow()
	wait(claude.EventResult)

	inv := sessionsOf(testenv.Invocations(t))
	if len(inv) != 2 || !strings.Contains(inv[0].Context, "Project api") || inv[1].Context != "" {
		t.Fatalf("processes = %+v", inv)
	}
	if n := query(t, paths, "SELECT count(*) FROM sessions"); n != "1" {
		t.Errorf("%s sessions", n)
	}
	if text, err := lastSummary(paths, "acme", "api", 0, false); err != nil || !strings.Contains(text, "ask") {
		t.Errorf("summary = %q, %v", text, err)
	}

	if !strings.Contains(inv[0].Settings, `"NO_PROXY": "127.0.0.1"`) {
		t.Error("the requests may go through a proxy")
	}
	// The token lives in a private file, deleted with the others.
	if found, err := platform.CheckPrivate(filepath.Dir(s.mcpFile)); err != nil || len(found) != 0 {
		t.Errorf("open files: %v, %v", found, err)
	}
	if err := c.Close(); err != nil {
		t.Error(err)
	}
	s.close()
	if left, _ := os.ReadDir(sessionsDir(paths)); len(left) != 0 {
		t.Errorf("files left: %v", left)
	}
}
