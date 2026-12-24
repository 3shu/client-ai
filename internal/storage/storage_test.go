package storage

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/3shu/client-ai/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "client-ai.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func openMigrated(t *testing.T) *Store {
	t.Helper()
	s := openTemp(t)
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return s
}

func version(t *testing.T, s *Store) int {
	t.Helper()
	v, err := s.Version(context.Background())
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	return v
}

func tables(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.db.Query(`SELECT name FROM sqlite_schema WHERE type = 'table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	return names
}

func TestEmbeddedMigrationsAreValid(t *testing.T) {
	ms, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 || LatestVersion() != len(ms) {
		t.Fatalf("LatestVersion = %d, migrations = %d", LatestVersion(), len(ms))
	}
}

func TestMigrateTwiceIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	if v := version(t, s); v != 0 {
		t.Fatalf("new database at version %d, want 0", v)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if v := version(t, s); v != LatestVersion() {
		t.Fatalf("version = %d, want %d", v, LatestVersion())
	}
	want := []string{"agent_ends", "agent_runs", "approvals", "audit_events", "findings", "memory_entries", "memory_fts", "memory_fts_config", "memory_fts_data", "memory_fts_docsize", "memory_fts_idx", "organizations", "project_dependencies", "projects", "reviews", "sessions", "sqlite_sequence", "task_checks", "tasks"}
	if got := tables(t, s); !reflect.DeepEqual(got, want) {
		t.Fatalf("tables = %v, want %v", got, want)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if v := version(t, s); v != LatestVersion() {
		t.Fatalf("version after second Migrate = %d, want %d", v, LatestVersion())
	}
	if got := tables(t, s); !reflect.DeepEqual(got, want) {
		t.Fatalf("tables after second Migrate = %v, want %v", got, want)
	}
}

func TestReopenKeepsData(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "client-ai.db")
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertProject(ctx, Project{ID: "my-app", Path: src("my-app")}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("Migrate on reopen: %v", err)
	}
	got, err := s.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "my-app" {
		t.Fatalf("projects after reopen = %+v", got)
	}
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name, path, wantErr string
	}{
		{"relative path", "data/client-ai.db", "no es absoluta"},
		{"missing directory", filepath.Join(dir, "missing", "client-ai.db"), "client-ai init"},
		{"question mark", filepath.Join(dir, "a?b.db"), "'?'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Open(tt.path)
			if err == nil {
				s.Close()
				t.Fatal("Open succeeded, want error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestOpenCreatesPrivateFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	s := openMigrated(t)
	info, err := os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("database permissions = %o, want 600", perm)
	}
}

func TestOpenKeepsPermissionsOfExistingFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	file := filepath.Join(t.TempDir(), "client-ai.db")
	if err := os.WriteFile(file, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	info, _ := os.Stat(file)
	if perm := info.Mode().Perm(); perm != 0o640 {
		t.Fatalf("Open changed permissions to %o; doctor reports them, Open does not fix them", perm)
	}
}

func TestMigrateRefusesNewerDatabase(t *testing.T) {
	s := openMigrated(t)
	newer := LatestVersion() + 1
	if _, err := s.db.Exec("PRAGMA user_version = " + strconv.Itoa(newer)); err != nil {
		t.Fatal(err)
	}
	err := s.Migrate(context.Background())
	if err == nil || !strings.Contains(err.Error(), "actualiza client-ai") {
		t.Fatalf("Migrate error = %v, want a request to update client-ai", err)
	}
	if v := version(t, s); v != newer {
		t.Fatalf("version changed to %d", v)
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	fsys := fstest.MapFS{
		"migrations/0001_one.sql": {Data: []byte("CREATE TABLE one (a TEXT) STRICT;")},
		"migrations/0002_two.sql": {Data: []byte("CREATE TABLE two (a TEXT) STRICT; INSERT INTO missing VALUES (1);")},
	}
	err := s.migrate(ctx, fsys)
	if err == nil || !strings.Contains(err.Error(), "0002_two.sql") || !strings.Contains(err.Error(), "versión 1") {
		t.Fatalf("migrate error = %v, want it to name 0002_two.sql and version 1", err)
	}
	if v := version(t, s); v != 1 {
		t.Fatalf("version = %d, want 1", v)
	}
	if got := tables(t, s); !reflect.DeepEqual(got, []string{"one"}) {
		t.Fatalf("tables = %v, want [one]: migration 2 must leave nothing behind", got)
	}
}

func TestLoadMigrationsRejectsBadNames(t *testing.T) {
	sql := &fstest.MapFile{Data: []byte("SELECT 1;")}
	tests := []struct {
		name    string
		fsys    fstest.MapFS
		wantErr string
	}{
		{"gap", fstest.MapFS{"migrations/0001_a.sql": sql, "migrations/0003_c.sql": sql}, "0002"},
		{"starts at two", fstest.MapFS{"migrations/0002_b.sql": sql}, "0001"},
		{"repeated number", fstest.MapFS{"migrations/0001_a.sql": sql, "migrations/0001_b.sql": sql}, "0002"},
		{"bad name", fstest.MapFS{"migrations/1_a.sql": sql}, "NNNN_nombre.sql"},
		{"other file", fstest.MapFS{"migrations/0001_a.sql": sql, "migrations/README.md": sql}, "README.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadMigrations(tt.fsys)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestUpsertOrganization(t *testing.T) {
	ctx := context.Background()
	s := openMigrated(t)
	tests := []struct {
		name    string
		org     Organization
		wantErr string
	}{
		{"new", Organization{ID: "acme", Name: "Acme"}, ""},
		{"update name", Organization{ID: "acme", Name: "Acme Corp"}, ""},
		{"second", Organization{ID: "globex"}, ""},
		{"personal is reserved", Organization{ID: "personal"}, "reservado"},
		{"invalid id", Organization{ID: "Acme"}, "identificador no válido"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := s.UpsertOrganization(ctx, tt.org)
			checkErr(t, err, tt.wantErr)
		})
	}
	got, err := s.ListOrganizations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Organization{{ID: "acme", Name: "Acme Corp"}, {ID: "globex"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("organizations = %+v, want %+v", got, want)
	}
}

func TestOrganizationTableRejectsPersonal(t *testing.T) {
	s := openMigrated(t)
	if _, err := s.db.Exec(`INSERT INTO organizations (id) VALUES ('personal')`); err == nil {
		t.Fatal("the table accepted the reserved id personal")
	}
}

func TestUpsertProject(t *testing.T) {
	ctx := context.Background()
	s := openMigrated(t)
	for _, o := range []string{"acme", "globex"} {
		if err := s.UpsertOrganization(ctx, Organization{ID: o}); err != nil {
			t.Fatal(err)
		}
	}
	// Cases run in order and build on each other.
	tests := []struct {
		name    string
		p       Project
		wantErr string
	}{
		{"personal", Project{ID: "notes", Path: src("notes")}, ""},
		{"organization", Project{ID: "api", Organization: "acme", Path: src("api"), Remote: "github.com/acme/api"}, ""},
		{"same-scope dependency", Project{ID: "web", Organization: "acme", Path: src("web"), DependsOn: []string{"api"}}, ""},
		{"unknown organization", Project{ID: "x", Organization: "initech", Path: src("x")}, "FOREIGN KEY"},
		{"missing dependency", Project{ID: "y", Organization: "acme", Path: src("y"), DependsOn: []string{"ghost"}}, "FOREIGN KEY"},
		{"dependency in another organization", Project{ID: "z", Organization: "globex", Path: src("z"), DependsOn: []string{"api"}}, "same scope"},
		{"personal depends on organization", Project{ID: "w", Path: src("w"), DependsOn: []string{"api"}}, "same scope"},
		{"organization depends on personal", Project{ID: "v", Organization: "acme", Path: src("v"), DependsOn: []string{"notes"}}, "same scope"},
		{"self dependency", Project{ID: "u", Path: src("u"), DependsOn: []string{"u"}}, "sí mismo"},
		{"repeated dependency", Project{ID: "u", Organization: "acme", Path: src("u"), DependsOn: []string{"api", "api"}}, "repetida"},
		{"duplicate path", Project{ID: "copy", Path: src("notes")}, "UNIQUE"},
		{"relative path", Project{ID: "rel", Path: "src/rel"}, "no es absoluta"},
		{"invalid id", Project{ID: "My App", Path: src("my-app")}, "identificador no válido"},
		{"organization personal", Project{ID: "p", Organization: "personal", Path: src("p")}, "no lleva organización"},
		{"scope change with dependents", Project{ID: "api", Organization: "globex", Path: src("api")}, "cannot change the scope"},
		{"scope change of a dependent", Project{ID: "web", Organization: "globex", Path: src("web")}, ""},
		{"update path and remote", Project{ID: "notes", Path: src("notes-2"), Remote: "github.com/me/notes"}, ""},
		{"replace dependencies", Project{ID: "api", Organization: "acme", Path: src("api"), Remote: "github.com/acme/api", DependsOn: []string{"sdk"}}, "FOREIGN KEY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkErr(t, s.UpsertProject(ctx, tt.p), tt.wantErr)
		})
	}

	got, err := s.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Project{
		{ID: "api", Organization: "acme", Path: src("api"), Remote: "github.com/acme/api"},
		{ID: "notes", Path: src("notes-2"), Remote: "github.com/me/notes"},
		{ID: "web", Organization: "globex", Path: src("web")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("projects =\n%+v\nwant\n%+v", got, want)
	}
}

func TestUpsertProjectReplacesDependencies(t *testing.T) {
	ctx := context.Background()
	s := openMigrated(t)
	for _, p := range []Project{
		{ID: "a", Path: src("a")},
		{ID: "b", Path: src("b")},
		{ID: "c", Path: src("c"), DependsOn: []string{"b", "a"}},
	} {
		if err := s.UpsertProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	got := projectByID(t, s, "c")
	if want := []string{"a", "b"}; !reflect.DeepEqual(got.DependsOn, want) {
		t.Fatalf("dependencies = %v, want %v (sorted)", got.DependsOn, want)
	}

	if err := s.UpsertProject(ctx, Project{ID: "c", Path: src("c"), DependsOn: []string{"b"}}); err != nil {
		t.Fatal(err)
	}
	if got := projectByID(t, s, "c"); !reflect.DeepEqual(got.DependsOn, []string{"b"}) {
		t.Fatalf("dependencies after update = %v, want [b]", got.DependsOn)
	}

	// A failed update leaves the previous dependencies in place.
	if err := s.UpsertProject(ctx, Project{ID: "c", Path: src("c"), DependsOn: []string{"ghost"}}); err == nil {
		t.Fatal("dependency on a missing project accepted")
	}
	if got := projectByID(t, s, "c"); !reflect.DeepEqual(got.DependsOn, []string{"b"}) {
		t.Fatalf("dependencies after failed update = %v, want [b]", got.DependsOn)
	}
}

func TestListProjectsEmpty(t *testing.T) {
	s := openMigrated(t)
	got, err := s.ListProjects(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("ListProjects = %v, %v; want empty", got, err)
	}
}

func TestTablesNeedMigration(t *testing.T) {
	s := openTemp(t)
	if _, err := s.ListProjects(context.Background()); err == nil {
		t.Fatal("ListProjects worked on a database without tables")
	}
}

func projectByID(t *testing.T, s *Store, id string) Project {
	t.Helper()
	all, err := s.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range all {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("project %s not found", id)
	return Project{}
}

func checkErr(t *testing.T, err error, want string) {
	t.Helper()
	switch {
	case want == "" && err != nil:
		t.Fatalf("unexpected error: %v", err)
	case want != "" && err == nil:
		t.Fatalf("no error, want one containing %q", want)
	case want != "" && !strings.Contains(err.Error(), want):
		t.Fatalf("error %q does not contain %q", err, want)
	}
}

func TestOpenReadOnly(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if _, err := OpenReadOnly(filepath.Join(dir, "missing.db")); err == nil {
		t.Fatal("OpenReadOnly created or opened a missing database")
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.db")); err == nil {
		t.Fatal("OpenReadOnly created the file")
	}

	file := filepath.Join(dir, "client-ai.db")
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s.Close()

	ro, err := OpenReadOnly(file)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if v := version(t, ro); v != LatestVersion() {
		t.Fatalf("version = %d", v)
	}
	if err := ro.UpsertOrganization(ctx, Organization{ID: "acme"}); err == nil {
		t.Fatal("a read-only store accepted a write")
	}
}

// src returns an absolute repository path on every system.
func src(name string) string { return filepath.Join(testenv.Home(), "src", name) }
