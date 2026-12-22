package storage

import (
	"context"
	"testing"
	"testing/fstest"
	"time"
)

func TestMigrate0002KeepsData(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	first, err := migrationFiles.ReadFile("migrations/0001_identity.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx, fstest.MapFS{"migrations/0001_identity.sql": {Data: first}}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertProject(ctx, Project{ID: "my-app", Path: src("my-app")}); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if v := version(t, s); v != LatestVersion() {
		t.Errorf("version = %d", v)
	}
	if p := projectByID(t, s, "my-app"); p.Path != src("my-app") {
		t.Errorf("project = %+v", p)
	}
}

func TestSessionsAndAudit(t *testing.T) {
	s := openMigrated(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	x := Session{ID: "s1", Project: "api", Scope: "acme", Instance: "work", Model: "sonnet", PolicyHash: "h", StartedAt: now}
	if err := s.BeginSession(ctx, x, Event{AuditSessionStart, map[string]any{"policy_hash": "h"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginSession(ctx, x); err == nil {
		t.Error("accepted a repeated id")
	}
	if err := s.EndSession(ctx, "s1", now.Add(time.Minute), 3); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"s1", "nope"} {
		if err := s.EndSession(ctx, id, now, 0); err == nil {
			t.Errorf("closed %s, which is not open", id)
		}
	}
	var n, code int
	if err := s.db.QueryRow(`SELECT count(*), max(json_extract(detail, '$.exit_code')) FROM audit_events WHERE session_id = 's1' AND scope = 'acme' AND project_id = 'api'`).Scan(&n, &code); err != nil || n != 2 || code != 3 {
		t.Errorf("events = %d, exit = %d, %v", n, code, err)
	}
	for _, q := range []string{
		`UPDATE audit_events SET kind = 'x'`,
		`DELETE FROM audit_events`,
		`INSERT OR REPLACE INTO audit_events (id, at, session_id, project_id, scope, kind, detail) VALUES (1, 'x', 's1', 'api', 'acme', 'x', '{}')`,
		`DELETE FROM sessions`,
		`INSERT INTO audit_events (at, session_id, project_id, scope, kind, detail) VALUES ('x', 's1', 'api', '', 'x', '{}')`,
	} {
		if _, err := s.db.Exec(q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM audit_events WHERE kind IN ('session_start', 'session_end')`).Scan(&n); err != nil || n != 2 {
		t.Errorf("the log changed: %d, %v", n, err)
	}
}
