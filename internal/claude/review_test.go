package claude

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/testenv"
)

func TestRunReview(t *testing.T) {
	file := t.TempDir() + "/s.json"
	if created, err := core.CreateFile(file, []byte("{}")); err != nil || !created {
		t.Fatal(err)
	}
	run := func(ctx context.Context, answer string) (ReviewAnswer, error) {
		t.Setenv("FAKE_CLAUDE_REVIEW", answer)
		return RunReview(ctx, core.ClaudeInstance{Executable: testenv.FakeClaude()}, t.TempDir(), ReviewArgs(file, "sonnet", "{}"), strings.Repeat("diff\n", 90000))
	}
	a, err := run(t.Context(), "")
	if err != nil || a.Input != 13 || a.Output != 5 || len(a.Models) != 1 || !strings.Contains(string(a.Data), "findings") {
		t.Errorf("%+v, %v", a, err)
	}
	for _, answer := range []string{"broken", "crash"} {
		if a, err := run(t.Context(), answer); err == nil || a.Data != nil {
			t.Errorf("%s: %+v", answer, a)
		}
	}

	limited, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := run(limited, "hang"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	if d := time.Since(started); d > 20*time.Second {
		t.Errorf("it took %s", d)
	}
}

// The reviewer only reads, whatever the policy allows.
func TestReviewSettings(t *testing.T) {
	s := ReviewSettings(Session{Policy: effective(t, ""), Root: t.TempDir(), ClientDir: t.TempDir(), OtherScopes: []string{t.TempDir()}})
	deny := strings.Join(s.Permissions.Deny, "\n") + "\n"
	for _, tool := range []string{"Bash", "PowerShell", "Edit", "Write", "NotebookEdit", "WebFetch", "WebSearch", "Agent", "Task", "Skill", "mcp__*", "Read(**/.env)"} {
		if !strings.Contains(deny, tool+"\n") {
			t.Errorf("%s is not denied", tool)
		}
	}
	if len(s.Permissions.Allow)+len(s.Permissions.Ask)+len(s.Hooks) != 0 || !s.DisableAllHooks || !s.Permissions.BlockReads {
		t.Errorf("%+v", s)
	}
}
