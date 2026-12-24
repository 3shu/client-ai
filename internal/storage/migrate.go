package storage

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"

	"github.com/3shu/client-ai/internal/i18n"
)

// Migrations live in migrations/NNNN_name.sql, numbered from 0001 without
// gaps. Migration N leaves PRAGMA user_version = N. A migration file is
// never edited once released: changes go in a new file.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

var migrationName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

type migration struct {
	version int
	name    string
	sql     string
}

// LatestVersion is the schema version this build of client-ai expects.
func LatestVersion() int {
	ms, err := loadMigrations(migrationFiles)
	if err != nil {
		panic(err) // the embedded files are checked by the tests
	}
	return len(ms)
}

func loadMigrations(fsys fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, "migrations")
	if err != nil {
		return nil, fmt.Errorf(i18n.T("storage: read migrations: %w", "storage: no se pueden leer las migraciones: %w"), err)
	}
	var ms []migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil {
			return nil, fmt.Errorf(i18n.T("storage: unexpected migration file %q: use NNNN_name.sql", "storage: archivo de migración no esperado %q: usa NNNN_nombre.sql"), e.Name())
		}
		v, _ := strconv.Atoi(m[1])
		body, err := fs.ReadFile(fsys, path.Join("migrations", e.Name()))
		if err != nil {
			return nil, fmt.Errorf(i18n.T("storage: read migration %s: %w", "storage: no se puede leer la migración %s: %w"), e.Name(), err)
		}
		ms = append(ms, migration{version: v, name: e.Name(), sql: string(body)})
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i].version < ms[j].version })
	for i, m := range ms {
		if m.version != i+1 {
			return nil, fmt.Errorf(i18n.T("storage: migration %s should be number %04d: numbers start at 0001 and have no gaps", "storage: la migración %s debería ser la número %04d: los números empiezan en 0001 y no tienen huecos"), m.name, i+1)
		}
	}
	return ms, nil
}

// Migrate brings the schema up to LatestVersion. Each migration runs in
// its own transaction together with its user_version, so a failure leaves
// the database at the previous version. Running it again is harmless. A
// database written by a newer client-ai is refused, not touched.
func (s *Store) Migrate(ctx context.Context) error {
	return s.migrate(ctx, migrationFiles)
}

func (s *Store) migrate(ctx context.Context, fsys fs.FS) error {
	ms, err := loadMigrations(fsys)
	if err != nil {
		return err
	}
	current, err := s.Version(ctx)
	if err != nil {
		return err
	}
	if current > len(ms) {
		return fmt.Errorf(i18n.T("the database %s has version %d and this client-ai only knows up to %d; update client-ai",
			"la base de datos %s tiene la versión %d y este client-ai solo conoce hasta la %d; actualiza client-ai"), s.path, current, len(ms))
	}
	for _, m := range ms[current:] {
		if err := s.apply(ctx, m); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) apply(ctx context.Context, m migration) error {
	fail := func(err error) error {
		return fmt.Errorf(i18n.T("migration %s could not be applied to %s; the database stays at version %d: %w",
			"no se pudo aplicar la migración %s a %s; la base sigue en la versión %d: %w"), m.name, s.path, m.version-1, err)
	}
	tx, err := s.db.BeginTx(ctx, nil) // BEGIN IMMEDIATE: see dsnParams
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback()

	// Another process may have migrated while we waited for the lock.
	var v int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return fail(err)
	}
	if v >= m.version {
		return nil
	}
	if v != m.version-1 {
		return fail(fmt.Errorf(i18n.T("unexpected version %d", "versión inesperada %d"), v))
	}
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return fail(err)
	}
	// PRAGMA does not accept parameters; m.version is an int.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", m.version)); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return nil
}
