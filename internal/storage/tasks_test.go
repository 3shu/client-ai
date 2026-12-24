package storage

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"
	"time"

	"github.com/3shu/client-ai/internal/orchestrator"
	"github.com/3shu/client-ai/internal/review"
)

// newTask creates a task whose document is its text, or text-2 if taken.
func newTask(t *testing.T, s *Store, scope, project, text string) Task {
	t.Helper()
	x, err := s.CreateTask(context.Background(), scope, project, text, orchestrator.Medium, "main", "base", noon, func(taken func(string) bool) string {
		if taken(text) {
			return text + "-2"
		}
		return text
	})
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func passed(tree string) Check { return Check{Text: "go test", Tree: tree, At: noon} }

func addCheck(t *testing.T, s *Store, id int64, c Check) {
	t.Helper()
	if err := s.AddCheck(context.Background(), "acme", "api", id, c); err != nil {
		t.Fatal(err)
	}
}

func TestMigrate0005KeepsData(t *testing.T) {
	s, ctx := openTemp(t), context.Background()
	old := fstest.MapFS{}
	for _, name := range []string{"0001_identity.sql", "0002_sessions.sql", "0003_agents.sql", "0004_memory.sql"} {
		data, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		old["migrations/"+name] = &fstest.MapFile{Data: data}
	}
	if err := s.migrate(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO sessions (id, project_id, scope, instance, model, policy_hash, started_at) VALUES ('s1', 'api', 'acme', 'i', 'm', 'h', '2026-12-22T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	propose(t, s, "s1", rule("a"))
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM sessions WHERE id = 's1' AND task_id IS NULL`); n != 1 {
		t.Error("the session was lost")
	}
	if got := show(t, s, "acme", "api", ""); got != "1:candidate:a" {
		t.Errorf("memories = %s", got)
	}
	if x := newTask(t, s, "acme", "api", "t"); x.ID != 1 || x.State != TaskOpen {
		t.Errorf("task = %+v", x)
	}
}

func TestTaskIsolation(t *testing.T) {
	s, ctx := openMigrated(t), context.Background()
	x := newTask(t, s, "acme", "api", "t")
	addCheck(t, s, x.ID, passed("tree"))
	for _, o := range [][2]string{{"acme", "web"}, {"personal", "api"}} {
		if _, err := s.Task(ctx, o[0], o[1], x.ID); !errors.Is(err, ErrNoTask) {
			t.Errorf("%v reads it: %v", o, err)
		}
		if l, err := s.OpenTasks(ctx, o[0], o[1]); len(l) != 0 || err != nil {
			t.Errorf("%v lists %v, %v", o, l, err)
		}
		for name, err := range map[string]error{
			"check": s.AddCheck(ctx, o[0], o[1], x.ID, passed("tree")),
			"close": s.CloseTask(ctx, o[0], o[1], x.ID, noon, Closing{Tree: "tree"}),
			"drop":  s.DropTask(ctx, o[0], o[1], x.ID, noon),
			"leave": s.LeaveTask(ctx, o[0], o[1], x.ID, "other", noon),
			"session": s.BeginSession(ctx, Session{ID: "s-" + o[0] + o[1], Project: o[1], Scope: o[0], Instance: "i", Model: "m", PolicyHash: "h",
				StartedAt: noon, Task: x.ID}),
		} {
			if err == nil {
				t.Errorf("%v could %s it", o, name)
			}
		}
		// The same document in another project is another file.
		if y := newTask(t, s, o[0], o[1], "t"); y.Document != "t" {
			t.Errorf("document = %s", y.Document)
		}
	}
	if err := s.BeginSession(ctx, Session{ID: "own", Project: "api", Scope: "acme", Instance: "i", Model: "m", PolicyHash: "h", StartedAt: noon, Task: x.ID}); err != nil {
		t.Error(err)
	}
	for _, q := range []string{`UPDATE sessions SET scope = 'personal' WHERE id = 'own'`, `UPDATE tasks SET project_id = 'web' WHERE id = 1`} {
		if _, err := s.db.Exec(q); err == nil {
			t.Errorf("allowed: %s", q)
		}
	}
	if got, _ := s.Task(ctx, "acme", "api", x.ID); got.State != TaskOpen || got.Branch != "main" {
		t.Errorf("task = %+v", got)
	}
}

func TestTaskLifecycle(t *testing.T) {
	s, ctx := openMigrated(t), context.Background()
	a, b := newTask(t, s, "acme", "api", "t"), newTask(t, s, "acme", "api", "t")
	if a.Document != "t" || b.Document != "t-2" {
		t.Errorf("documents = %s, %s", a.Document, b.Document)
	}
	begin := func(id string, p orchestrator.Profile) {
		t.Helper()
		if err := s.BeginSession(ctx, Session{ID: id, Project: "api", Scope: "acme", Instance: "i", Model: "m", PolicyHash: "h", StartedAt: noon, Profile: p, Task: a.ID}); err != nil {
			t.Fatal(err)
		}
	}
	// The profile of the task goes up with its sessions and never down.
	begin("s1", a.Profile)
	for _, p := range []orchestrator.Profile{orchestrator.High, orchestrator.Low} {
		if _, err := s.BeginRequest(ctx, "s1", noon, orchestrator.Classification{Profile: p}); err != nil {
			t.Fatal(err)
		}
	}
	later := noon.Add(time.Hour)
	if err := s.LeaveTask(ctx, "acme", "api", a.ID, "feature", later); err != nil {
		t.Fatal(err)
	}
	got, err := s.Task(ctx, "acme", "api", a.ID)
	if err != nil || got.Profile != orchestrator.High || got.Branch != "feature" || !got.UsedAt.Equal(later) || got.Text != "t" || got.Check != nil {
		t.Errorf("task = %+v, %v", got, err)
	}
	// The last one used goes first.
	l, err := s.OpenTasks(ctx, "acme", "api")
	if err != nil || len(l) != 2 || l[0].ID != a.ID {
		t.Errorf("open = %+v, %v", l, err)
	}

	if err := s.DropTask(ctx, "acme", "api", b.ID, noon); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{"drop": s.DropTask(ctx, "acme", "api", b.ID, noon), "check": s.AddCheck(ctx, "acme", "api", b.ID, passed("x")),
		"leave": s.LeaveTask(ctx, "acme", "api", b.ID, "x", noon)} {
		if err == nil {
			t.Errorf("%s of a dropped task", name)
		}
	}
	if l, _ = s.OpenTasks(ctx, "acme", "api"); len(l) != 1 {
		t.Errorf("open = %+v", l)
	}
	if y, err := s.Task(ctx, "acme", "api", b.ID); err != nil || y.State != TaskDropped {
		t.Errorf("dropped = %+v, %v", y, err)
	}
}

func TestCloseTask(t *testing.T) {
	manual := Check{Manual: true, Text: "la abrí", Tree: "now", At: noon}
	failed := Check{Text: "go test", ExitCode: 1, Tree: "now", At: noon}
	tests := []struct {
		name     string
		checks   []Check
		tests    bool // quality.tests_required
		tree     string
		want     bool
		wantLast string
	}{
		{"never checked", nil, false, "now", false, ""},
		{"valid", []Check{passed("now")}, true, "now", true, "go test"},
		{"the code changed", []Check{passed("old")}, false, "now", false, "go test"},
		{"the code changed during the tests", []Check{passed("")}, false, "now", false, "go test"},
		{"unknown fingerprint", []Check{passed("")}, false, "", false, "go test"},
		{"failed", []Check{failed}, false, "now", false, "go test"},
		{"failed after passing", []Check{passed("now"), failed}, false, "now", false, "go test"},
		{"passed after failing", []Check{failed, passed("now")}, false, "now", true, "go test"},
		{"manual", []Check{manual}, false, "now", true, "la abrí"},
		{"manual, but tests are required", []Check{manual}, true, "now", false, "la abrí"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, ctx := openMigrated(t), context.Background()
			x := newTask(t, s, "acme", "api", "t")
			for _, c := range tt.checks {
				addCheck(t, s, x.ID, c)
			}
			before, err := s.Task(ctx, "acme", "api", x.ID)
			if err != nil {
				t.Fatal(err)
			}
			if (before.Check == nil) != (tt.wantLast == "") || before.Check != nil && before.Check.Text != tt.wantLast {
				t.Errorf("last check = %+v", before.Check)
			}
			if before.Check.Valid(tt.tree, tt.tests) != tt.want {
				t.Errorf("Valid = %v", !tt.want)
			}
			if _, err := s.AddReview(ctx, "acme", "api", x.ID, Review{Level: review.One, Tree: "now", At: noon}); err != nil {
				t.Fatal(err)
			}
			err = s.CloseTask(ctx, "acme", "api", x.ID, noon, Closing{Tree: tt.tree, TestsRequired: tt.tests, ReviewMinimum: "low"})
			after, _ := s.Task(ctx, "acme", "api", x.ID)
			if (err == nil) != tt.want || (after.State == TaskClosed) != tt.want {
				t.Errorf("err = %v, state = %s", err, after.State)
			}
		})
	}
}
