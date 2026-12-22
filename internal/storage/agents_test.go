package storage

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/3shu/client-ai/internal/orchestrator"
)

var at = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func withSession(t *testing.T, ids ...string) *Store {
	t.Helper()
	s := openMigrated(t)
	for _, id := range ids {
		if err := s.BeginSession(context.Background(), Session{ID: id, Project: "api", Scope: "acme", Instance: "work", Model: "sonnet", PolicyHash: "h", StartedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

var limits = orchestrator.Limits{MaxEscalations: 2, Models: map[string]string{"explorer": "haiku", "implementer": "sonnet"}}

const explorer, implementer = "client-ai-explorer", "client-ai-implementer"

func launch(t *testing.T, s *Store, tool, agent string) bool {
	t.Helper()
	denied, err := s.LaunchAgent(context.Background(), "s1", at, tool, orchestrator.Launch{Agent: agent}, limits.Decide)
	if err != nil {
		t.Fatal(err)
	}
	return denied == ""
}

func TestMigrate0003KeepsData(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	old := fstest.MapFS{}
	for _, name := range []string{"migrations/0001_identity.sql", "migrations/0002_sessions.sql"} {
		data, err := migrationFiles.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	if err := s.migrate(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO sessions (id, project_id, scope, instance, model, policy_hash, started_at) VALUES ('old', 'api', 'acme', 'work', 'sonnet', 'h', 'x')`); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var scope string
	var profile int
	if err := s.db.QueryRow(`SELECT scope, profile FROM sessions WHERE id = 'old'`).Scan(&scope, &profile); err != nil || scope != "acme" || profile != 0 {
		t.Errorf("session = %s, %d, %v", scope, profile, err)
	}
}

func TestRequests(t *testing.T) {
	s := withSession(t, "s1")
	ctx := context.Background()
	begin := func(p orchestrator.Profile, want orchestrator.Profile) {
		t.Helper()
		if got, err := s.BeginRequest(ctx, "s1", at, orchestrator.Classification{Profile: p}); err != nil || got != want {
			t.Errorf("profile = %v, %v; want %v", got, err, want)
		}
	}
	begin(orchestrator.Medium, orchestrator.Medium)
	if !launch(t, s, "t1", explorer) || !launch(t, s, "t2", explorer) || launch(t, s, "t3", explorer) {
		t.Error("the budget of medium is not 2")
	}
	begin(orchestrator.High, orchestrator.High)
	begin(orchestrator.Low, orchestrator.High) // it never goes down
	if !launch(t, s, "t4", explorer) {
		t.Error("a new request did not reset the budget")
	}
	// Once Claude schedules something, its firings look like the user's.
	if err := s.ShareBudget(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	begin(orchestrator.Medium, orchestrator.High)
	for i, want := range []bool{true, true, true, false} {
		if got := launch(t, s, fmt.Sprint("u", i), explorer); got != want {
			t.Errorf("launch %d = %v", i, got)
		}
	}
	if _, err := s.BeginRequest(ctx, "gone", at, orchestrator.Classification{Profile: orchestrator.Low}); err == nil {
		t.Error("accepted a session that does not exist")
	}
	if err := s.ShareBudget(ctx, "gone"); err == nil {
		t.Error("shared the budget of a session that does not exist")
	}
	if _, err := s.LaunchAgent(ctx, "gone", at, "t", orchestrator.Launch{Agent: explorer}, limits.Decide); err == nil {
		t.Error("launched in a session that does not exist")
	}
}

func TestSimultaneousLaunches(t *testing.T) {
	s := withSession(t, "s1")
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := range 12 {
		wg.Go(func() {
			// Each hook is a process with its own connection.
			own, err := Open(s.Path())
			if err != nil {
				t.Error(err)
				return
			}
			defer own.Close()
			denied, err := own.LaunchAgent(context.Background(), "s1", at, fmt.Sprint("t", i), orchestrator.Launch{Agent: explorer}, limits.Decide)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if denied == "" {
				allowed++
			}
		})
	}
	wg.Wait()
	if allowed != 2 {
		t.Errorf("%d launches, want 2", allowed)
	}
}

func TestAgentLifecycle(t *testing.T) {
	ctx := context.Background()
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Error(err)
		}
	}
	ends := map[string]func(s *Store){
		"background": func(s *Store) {
			do(s.AgentStarted(ctx, "s1", "t1", "a1", "claude-sonnet-5-6"))
			do(s.AgentEnded(ctx, "s1", "a1", at, "claude-sonnet-5-6", &Usage{Input: 10, Output: 2}))
		},
		"foreground: the end comes first": func(s *Store) {
			do(s.AgentEnded(ctx, "s1", "a1", at, "claude-sonnet-5-6", &Usage{Input: 10, Output: 2}))
			do(s.AgentStarted(ctx, "s1", "t1", "a1", "claude-sonnet-5-6"))
		},
		"stopped: only its notice": func(s *Store) {
			do(s.AgentStarted(ctx, "s1", "t1", "a1", "claude-sonnet-5-6"))
			do(s.AgentStopped(ctx, "s1", "a1", at))
		},
		"interrupted: only the next request": func(s *Store) {
			_, err := s.BeginRequest(ctx, "s1", at, orchestrator.Classification{Profile: orchestrator.Medium})
			do(err)
		},
		"rejected by Claude Code": func(s *Store) { do(s.AgentFailed(ctx, "s1", "t1")) },
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			s := withSession(t, "s1")
			if !launch(t, s, "t1", implementer) || launch(t, s, "t2", implementer) {
				t.Fatal("a second implementer must wait")
			}
			end(s)
			if !launch(t, s, "t3", implementer) {
				t.Error("the first implementer still counts as active")
			}
		})
	}

	s := withSession(t, "s1")
	launch(t, s, "t1", explorer)
	do(s.AgentFailed(ctx, "s1", "t1"))
	if !launch(t, s, "t2", explorer) || !launch(t, s, "t3", explorer) || launch(t, s, "t4", explorer) {
		t.Error("a rejected launch spent budget")
	}
	// The notice of something else, such as a background command.
	do(s.AgentStopped(ctx, "s1", "b123", at))
	if n := count(t, s, `SELECT count(*) FROM agent_ends`); n != 0 {
		t.Errorf("%d ends", n)
	}
}

func TestResume(t *testing.T) {
	ctx := context.Background()
	s := withSession(t, "s1", "s2")
	resume := func(tool, agent string) (bool, bool) {
		t.Helper()
		denied, known, err := s.ResumeAgent(ctx, "s1", at, tool, agent, limits.Decide)
		if err != nil {
			t.Fatal(err)
		}
		return denied == "", known
	}
	launch(t, s, "t1", explorer)
	if err := s.AgentStarted(ctx, "s1", "t1", "a1", "claude-haiku-5-5"); err != nil {
		t.Fatal(err)
	}
	// While it works, a message is not a new run.
	if ok, known := resume("m1", "a1"); !ok || !known || count(t, s, `SELECT count(*) FROM agent_runs`) != 1 {
		t.Error("a message to a working subagent was counted")
	}
	usage := &Usage{Input: 10, Output: 1}
	if err := s.AgentEnded(ctx, "s1", "a1", at, "claude-haiku-5-5", usage); err != nil {
		t.Fatal(err)
	}
	if ok, _ := resume("m2", "a1"); !ok {
		t.Error("the resume within the budget was denied")
	}
	// The transcript is cumulative: the second end replaces the first.
	if err := s.AgentEnded(ctx, "s1", "a1", at, "claude-haiku-5-5", &Usage{Input: 25, Output: 3}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := resume("m3", "a1"); ok {
		t.Error("resuming escapes the budget")
	}
	if _, known := resume("m4", "other-session"); known {
		t.Error("knows an agent nobody launched")
	}
	sum, err := s.Agents(ctx, "s1")
	if err != nil || sum.Usage != (Usage{Input: 25, Output: 3}) || sum.Unknown != 0 || len(sum.Runs) != 2 {
		t.Errorf("summary = %+v, %v", sum, err)
	}
}

func TestAgentsSummaryAndScope(t *testing.T) {
	ctx := context.Background()
	s := withSession(t, "s1")
	if sum, err := s.Agents(ctx, "s1"); err != nil || len(sum.Runs) != 0 || sum.Unknown != 0 {
		t.Errorf("empty summary = %+v, %v", sum, err)
	}
	reason := "Motivo de escalamiento: difícil"
	if denied, err := s.LaunchAgent(ctx, "s1", at, "t1", orchestrator.Launch{Agent: explorer, Model: "opus", Prompt: reason + "\nPROMPT"}, limits.Decide); denied != "" || err != nil {
		t.Fatal(denied, err)
	}
	launch(t, s, "t2", explorer)
	for i, u := range []*Usage{{Input: 5, Output: 1}, nil} {
		id := fmt.Sprint("a", i+1)
		if err := s.AgentStarted(ctx, "s1", fmt.Sprint("t", i+1), id, "m"); err != nil {
			t.Fatal(err)
		}
		if err := s.AgentEnded(ctx, "s1", id, at, "m", u); err != nil {
			t.Fatal(err)
		}
	}
	sum, err := s.Agents(ctx, "s1")
	if err != nil || len(sum.Runs) != 2 || !sum.Runs[0].Escalated || sum.Unknown != 1 {
		t.Errorf("summary = %+v, %v", sum, err)
	}
	if n := count(t, s, `SELECT count(*) FROM agent_runs WHERE scope = 'acme' AND project_id = 'api'`); n != 2 {
		t.Errorf("%d runs with their scope", n)
	}
	if n := count(t, s, `SELECT count(*) FROM agent_ends WHERE scope = 'acme' AND project_id = 'api'`); n != 2 {
		t.Errorf("%d ends with their scope", n)
	}
	if n := count(t, s, `SELECT count(*) FROM agent_runs WHERE reason = 'difícil'`); n != 1 {
		t.Error("the reason is not recorded alone")
	}
	for _, q := range []string{
		`INSERT INTO agent_runs (session_id, project_id, scope, request, tool_use_id, agent, started_at) VALUES ('s1', 'api', '', 1, 'x', 'a', 'x')`,
		`INSERT INTO agent_ends (session_id, project_id, scope, agent_id) VALUES ('s1', 'api', '', 'x')`,
		`INSERT INTO agent_ends (session_id, project_id, scope, agent_id) VALUES ('gone', 'api', 'acme', 'x')`,
	} {
		if _, err := s.db.Exec(q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
}

func count(t *testing.T, s *Store, q string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
