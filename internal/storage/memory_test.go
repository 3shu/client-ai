package storage

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/3shu/client-ai/internal/memory"
)

var noon = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func beginIn(t *testing.T, s *Store, id, scope, project string) {
	t.Helper()
	if err := s.BeginSession(context.Background(), Session{ID: id, Project: project, Scope: scope, Instance: "i", Model: "m", PolicyHash: "h", StartedAt: noon}); err != nil {
		t.Fatal(err)
	}
}

func propose(t *testing.T, s *Store, session string, p ...memory.Proposal) {
	t.Helper()
	if err := s.ProposeMemories(context.Background(), session, noon, p); err != nil {
		t.Fatal(err)
	}
}

func rule(text string) memory.Proposal { return memory.Proposal{Kind: memory.Rule, Text: text} }

// show lists the memories of a project as "id:state:text", newest first.
func show(t *testing.T, s *Store, scope, project string, state memory.State) string {
	t.Helper()
	l, err := s.Memories(context.Background(), scope, project, state)
	if err != nil {
		t.Fatal(err)
	}
	return join(l)
}

func join(l []memory.Entry) string {
	var out []string
	for _, e := range l {
		out = append(out, fmt.Sprintf("%d:%s:%s", e.ID, e.State, e.Text))
	}
	return strings.Join(out, " ")
}

func search(t *testing.T, s *Store, scope, project, text string) string {
	t.Helper()
	l, err := s.SearchMemories(context.Background(), scope, project, memory.Confirmed, memory.Query(text), 5)
	if err != nil {
		t.Fatal(err)
	}
	return join(l)
}

func TestMigrate0004KeepsData(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	old := fstest.MapFS{}
	for _, name := range []string{"0001_identity.sql", "0002_sessions.sql", "0003_agents.sql"} {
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
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	propose(t, s, "s1", rule("a"))
	if got := show(t, s, "acme", "api", ""); got != "1:candidate:a" {
		t.Errorf("got %s", got)
	}
}

func TestMemoryIsolation(t *testing.T) {
	s := openMigrated(t)
	ctx := context.Background()
	places := [][2]string{{"acme", "api"}, {"acme", "web"}, {"personal", "api"}}
	for i, p := range places { // the same text everywhere
		if _, err := s.AddMemory(ctx, p[0], p[1], noon, rule("las fechas en UTC")); err != nil {
			t.Fatal(err)
		}
		beginIn(t, s, fmt.Sprint("s", i), p[0], p[1])
	}
	for i, p := range places {
		want := fmt.Sprintf("%d:confirmed:las fechas en UTC", i+1)
		if got := show(t, s, p[0], p[1], ""); got != want {
			t.Errorf("%v: %s", p, got)
		}
		if got := search(t, s, p[0], p[1], "fecha"); got != want {
			t.Errorf("%v: search = %s", p, got)
		}
	}
	// Nothing of another project can be touched or replaced.
	other := int64(3)
	if err := s.DecideMemory(ctx, "acme", "api", other, noon, true); err == nil {
		t.Error("decided on a memory of another scope")
	}
	if err := s.RemoveMemory(ctx, "acme", "api", other); err == nil {
		t.Error("removed a memory of another scope")
	}
	if _, err := s.AddMemory(ctx, "acme", "api", noon, memory.Proposal{Kind: memory.Rule, Text: "x", Replaces: other}); err == nil {
		t.Error("replaced a memory of another scope")
	}
	propose(t, s, "s0", memory.Proposal{Kind: memory.Rule, Text: "y", Replaces: other})
	if l, _ := s.Memories(ctx, "acme", "api", memory.Candidate); len(l) != 1 || l[0].Replaces != 0 || l[0].ReplacedText != "" {
		t.Errorf("candidate = %+v", l)
	}
	for _, q := range []string{
		`UPDATE memory_entries SET replaces = 3 WHERE id = 1`,
		`UPDATE memory_entries SET replaces = 2 WHERE id = 1`,
		`UPDATE memory_entries SET scope = 'personal' WHERE id = 1`,
		`UPDATE memory_entries SET project_id = 'other' WHERE id = 1`,
		`INSERT INTO memory_entries (scope, project_id, kind, text, key, state, origin, replaces, created_at) VALUES ('acme', 'api', 'regla', 'z', 'z', 'confirmed', 'person', 3, 'x')`,
	} {
		if _, err := s.db.Exec(q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
}

func TestMemoryStates(t *testing.T) {
	s := openMigrated(t)
	ctx := context.Background()
	beginIn(t, s, "s1", "acme", "api")
	propose(t, s, "s1", rule("fechas en hora local"), rule("Fechas en hora LOCAL."), rule("otra"))
	if got := show(t, s, "acme", "api", ""); got != "2:candidate:otra 1:candidate:fechas en hora local" && got != "3:candidate:otra 1:candidate:fechas en hora local" {
		t.Fatalf("got %s", got)
	}
	if got := search(t, s, "acme", "api", "fechas"); got != "" {
		t.Errorf("a candidate was found: %s", got)
	}
	l, _ := s.Memories(ctx, "acme", "api", memory.Candidate)
	dates, rejected := l[1].ID, l[0].ID
	if err := s.DecideMemory(ctx, "acme", "api", rejected, noon, false); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideMemory(ctx, "acme", "api", dates, noon, true); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideMemory(ctx, "acme", "api", dates, noon, false); err == nil {
		t.Error("decided twice")
	}
	propose(t, s, "s1", rule("otra"), rule("fechas en hora local")) // both are known
	if got := show(t, s, "acme", "api", memory.Candidate); got != "" {
		t.Errorf("asked again: %s", got)
	}

	propose(t, s, "s1", memory.Proposal{Kind: memory.Decision, Text: "fechas en UTC", Replaces: dates})
	l, _ = s.Memories(ctx, "acme", "api", memory.Candidate)
	if len(l) != 1 || l[0].Replaces != dates || l[0].ReplacedText != "fechas en hora local" || !l[0].ByClaude || !l[0].At.Equal(noon) {
		t.Fatalf("candidate = %+v", l)
	}
	if got := search(t, s, "acme", "api", "fechas"); !strings.Contains(got, "local") {
		t.Errorf("replaced before the approval: %s", got)
	}
	if err := s.DecideMemory(ctx, "acme", "api", l[0].ID, noon, true); err != nil {
		t.Fatal(err)
	}
	if got := search(t, s, "acme", "api", "fechas"); got != fmt.Sprintf("%d:confirmed:fechas en UTC", l[0].ID) {
		t.Errorf("after replacing: %s", got)
	}
	if c, p, err := s.CountMemories(ctx, "acme", "api"); err != nil || c != 1 || p != 0 {
		t.Errorf("counts = %d, %d, %v", c, p, err)
	}

	// Removing the replaced one keeps the other.
	if err := s.RemoveMemory(ctx, "acme", "api", dates); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMemory(ctx, "acme", "api", dates); err == nil {
		t.Error("removed twice")
	}
	if got := search(t, s, "acme", "api", "fechas"); !strings.Contains(got, "UTC") {
		t.Errorf("after removing: %s", got)
	}
}

func TestRejectingKeepsTheReplaced(t *testing.T) {
	s := openMigrated(t)
	ctx := context.Background()
	beginIn(t, s, "s1", "acme", "api")
	id, err := s.AddMemory(ctx, "acme", "api", noon, rule("a"))
	if err != nil {
		t.Fatal(err)
	}
	propose(t, s, "s1", memory.Proposal{Kind: memory.Rule, Text: "b", Replaces: id})
	l, _ := s.Memories(ctx, "acme", "api", memory.Candidate)
	if err := s.DecideMemory(ctx, "acme", "api", l[0].ID, noon, false); err != nil {
		t.Fatal(err)
	}
	if got := show(t, s, "acme", "api", memory.Confirmed); got != fmt.Sprintf("%d:confirmed:a", id) {
		t.Errorf("got %s", got)
	}
}

func TestAddMemory(t *testing.T) {
	s := openMigrated(t)
	ctx := context.Background()
	beginIn(t, s, "s1", "acme", "api")
	propose(t, s, "s1", rule("a"))
	// A person confirms by writing it what was a candidate.
	id, err := s.AddMemory(ctx, "acme", "api", noon, memory.Proposal{Kind: memory.Decision, Text: "A"})
	if err != nil {
		t.Fatal(err)
	}
	if got := show(t, s, "acme", "api", ""); got != fmt.Sprintf("%d:confirmed:A", id) {
		t.Errorf("got %s", got)
	}
	if _, err := s.AddMemory(ctx, "acme", "api", noon, rule("a")); err == nil {
		t.Error("added twice")
	}
	if _, err := s.AddMemory(ctx, "acme", "api", noon, memory.Proposal{Kind: memory.Rule, Text: "c", Replaces: 99}); err == nil {
		t.Error("replaced a memory that does not exist")
	}
	b, err := s.AddMemory(ctx, "acme", "api", noon, memory.Proposal{Kind: memory.Rule, Text: "b", Replaces: id})
	if err != nil {
		t.Fatal(err)
	}
	if got := show(t, s, "acme", "api", memory.Confirmed); got != fmt.Sprintf("%d:confirmed:b", b) {
		t.Errorf("got %s", got)
	}
	// What was replaced may come back.
	if _, err := s.AddMemory(ctx, "acme", "api", noon, rule("a")); err != nil {
		t.Error(err)
	}
	checkIndex(t, s) // the text of the candidate changed
}

func TestSearchMemories(t *testing.T) {
	s := openMigrated(t)
	ctx := context.Background()
	ids := map[string]int64{}
	for _, text := range []string{"la migración usa un servidor", "los servidores están en dos zonas", "nada que ver", "servidor servidor servidor", "x1 servidor", "x2 servidor", "x3 servidor"} {
		id, err := s.AddMemory(ctx, "personal", "app", noon, rule(text))
		if err != nil {
			t.Fatal(err)
		}
		ids[text] = id
	}
	if got := search(t, s, "personal", "app", "MIGRACION"); !strings.HasSuffix(got, "la migración usa un servidor") {
		t.Errorf("got %s", got)
	}
	// The plural is found too; it is rarer, so it comes first. Then the ones
	// equally relevant, the newest first. The sixth is over the limit.
	l, err := s.SearchMemories(ctx, "personal", "app", memory.Confirmed, memory.Query("¿qué servidor?"), 5)
	var order []string
	for _, e := range l {
		order = append(order, e.Text)
	}
	if want := []string{"los servidores están en dos zonas", "servidor servidor servidor", "x3 servidor", "x2 servidor", "x1 servidor"}; err != nil || !slices.Equal(order, want) {
		t.Errorf("order = %q, %v", order, err)
	}
	if err := s.RemoveMemory(ctx, "personal", "app", ids["la migración usa un servidor"]); err != nil {
		t.Fatal(err)
	}
	if got := search(t, s, "personal", "app", "migración"); got != "" {
		t.Errorf("the index kept a removed memory: %s", got)
	}
	checkIndex(t, s)
}

func checkIndex(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO memory_fts (memory_fts, rank) VALUES ('integrity-check', 1)`); err != nil {
		t.Errorf("index: %v", err)
	}
}
