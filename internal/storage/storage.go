// Package storage keeps client-ai's structured state in SQLite
// (modernc.org/sqlite, without CGO). For the identity tables
// (organizations, projects and project_dependencies) the YAML files remain
// the source of truth; the rows are a copy for queries and foreign keys, and
// `doctor` reports any difference. sessions and audit_events live only here.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
)

// dsnParams are applied to every connection: foreign keys on, a wait
// instead of an immediate "database is locked", and write transactions
// that take the lock when they begin, so two processes that migrate at
// once never interleave.
const dsnParams = "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate"

// Store is an open client-ai database.
type Store struct {
	db   *sql.DB
	path string
}

// Open opens the database at path, creating the file with 0600 if it does
// not exist. The directory must already exist (`init` creates it). Open
// does not migrate: call Migrate before using the tables.
func Open(path string) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf(i18n.T("the database path %q is not absolute", "la ruta de la base de datos %q no es absoluta"), path)
	}
	if strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf(i18n.T("the database path %q contains '?'; move ~/.client-ai to a path without that character",
			"la ruta de la base de datos %q contiene '?'; mueve ~/.client-ai a una ruta sin ese carácter"), path)
	}
	path = filepath.Clean(path)
	dir := filepath.Dir(path)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf(i18n.T("the data folder %s does not exist; run client-ai init", "no existe la carpeta de datos %s; ejecuta client-ai init"), dir)
	}
	// Create the file ourselves so it gets 0600; SQLite would use 0644.
	// SQLite gives its journal files the same permissions as the database.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, platform.SecureFilePerm)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("%s cannot be opened: %w", "no se puede abrir %s: %w"), path, err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf(i18n.T("%s cannot be opened: %w", "no se puede abrir %s: %w"), path, err)
	}

	db, err := sql.Open("sqlite", path+dsnParams)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("the database %s cannot be opened: %w", "no se puede abrir la base de datos %s: %w"), path, err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf(i18n.T("the database %s cannot be opened; if it is damaged, move it to another folder and run client-ai init: %w",
			"no se puede abrir la base de datos %s; si está dañada, muévela a otra carpeta y ejecuta client-ai init: %w"), path, err)
	}
	return &Store{db: db, path: path}, nil
}

// OpenReadOnly opens an existing database without creating it, and with
// PRAGMA query_only so that nothing can be written. doctor uses it.
func OpenReadOnly(path string) (*Store, error) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf(i18n.T("invalid database path: %q", "ruta de base de datos no válida: %q"), path)
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("the database %s cannot be opened; run client-ai init: %w", "no se puede abrir la base de datos %s; ejecuta client-ai init: %w"), path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf(i18n.T("%s is not a file", "%s no es un archivo"), path)
	}
	db, err := sql.Open("sqlite", path+dsnParams+"&_pragma=query_only(1)")
	if err != nil {
		return nil, fmt.Errorf(i18n.T("the database %s cannot be opened: %w", "no se puede abrir la base de datos %s: %w"), path, err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf(i18n.T("the database %s cannot be opened: %w", "no se puede abrir la base de datos %s: %w"), path, err)
	}
	return &Store{db: db, path: path}, nil
}

// Path returns the database file.
func (s *Store) Path() string { return s.path }

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Version returns the schema version stored in PRAGMA user_version.
func (s *Store) Version(ctx context.Context) (int, error) {
	var v int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return 0, fmt.Errorf(i18n.T("the version of %s cannot be read: %w", "no se puede leer la versión de %s: %w"), s.path, err)
	}
	return v, nil
}

// Organization is the copy of an organization kept in SQLite.
type Organization struct {
	ID   string
	Name string
}

// Project is the copy of a project kept in SQLite.
type Project struct {
	ID string
	// Organization is the organization id; empty means personal.
	Organization string
	Path         string // absolute
	Remote       string // normalized remote; empty if the project has none
	DependsOn    []string
}

// UpsertOrganization inserts the organization or updates its name.
func (s *Store) UpsertOrganization(ctx context.Context, o Organization) error {
	if err := core.ValidateID(o.ID); err != nil {
		return err
	}
	if o.ID == core.PersonalScope {
		return fmt.Errorf(i18n.T("%q is reserved for the personal scope and cannot be an organization",
			"%q está reservado para el ámbito personal y no puede ser una organización"), o.ID)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO organizations (id, name) VALUES (?, ?)
		 ON CONFLICT (id) DO UPDATE SET name = excluded.name`, o.ID, o.Name)
	if err != nil {
		return fmt.Errorf(i18n.T("organization %s could not be saved in %s: %w", "no se pudo guardar la organización %s en %s: %w"), o.ID, s.path, err)
	}
	return nil
}

// ListOrganizations returns the organizations sorted by id.
func (s *Store) ListOrganizations(ctx context.Context) ([]Organization, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name FROM organizations ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("the organizations of %s cannot be read: %w", "no se pueden leer las organizaciones de %s: %w"), s.path, err)
	}
	defer rows.Close()
	var out []Organization
	for rows.Next() {
		var o Organization
		if err := rows.Scan(&o.ID, &o.Name); err != nil {
			return nil, fmt.Errorf(i18n.T("the organizations of %s cannot be read: %w", "no se pueden leer las organizaciones de %s: %w"), s.path, err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf(i18n.T("the organizations of %s cannot be read: %w", "no se pueden leer las organizaciones de %s: %w"), s.path, err)
	}
	return out, nil
}

// UpsertProject inserts the project or updates it, and replaces its
// dependencies, in one transaction. The organization and every dependency
// must already be stored, and dependencies must share the project's scope.
func (s *Store) UpsertProject(ctx context.Context, p Project) error {
	if err := validateProject(p); err != nil {
		return err
	}
	var org any // NULL for personal
	if p.Organization != "" {
		org = p.Organization
	}
	fail := func(err error) error {
		return fmt.Errorf(i18n.T("project %s could not be saved in %s: %w", "no se pudo guardar el proyecto %s en %s: %w"), p.ID, s.path, err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback()

	// Drop its own dependencies first, so a change of scope is only
	// refused when another project still depends on this one.
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_dependencies WHERE project_id = ?`, p.ID); err != nil {
		return fail(err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO projects (id, organization_id, path, remote) VALUES (?, ?, ?, ?)
		 ON CONFLICT (id) DO UPDATE SET
		     organization_id = excluded.organization_id,
		     path = excluded.path,
		     remote = excluded.remote`,
		p.ID, org, p.Path, p.Remote); err != nil {
		return fail(err)
	}
	for _, dep := range p.DependsOn {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO project_dependencies (project_id, depends_on) VALUES (?, ?)`, p.ID, dep); err != nil {
			return fail(fmt.Errorf(i18n.T("dependency %s: %w", "dependencia %s: %w"), dep, err))
		}
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return nil
}

// DeleteProject removes the copy of a project, its dependencies and its approved commands. Its
// sessions, tasks and memory stay. A project that is not stored is no error.
func (s *Store) DeleteProject(ctx context.Context, id string) error {
	fail := func(err error) error {
		return fmt.Errorf(i18n.T("project %s could not be removed from %s: %w", "no se pudo quitar el proyecto %s de %s: %w"), id, s.path, err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_dependencies WHERE project_id = ? OR depends_on = ?`, id, id); err != nil {
		return fail(err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM approvals WHERE project_id = ?`, id); err != nil {
		return fail(err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return nil
}

func validateProject(p Project) error {
	if err := core.ValidateID(p.ID); err != nil {
		return err
	}
	if p.Organization == core.PersonalScope {
		return fmt.Errorf(i18n.T("project %s: a personal project has no organization", "proyecto %s: un proyecto personal no lleva organización"), p.ID)
	}
	if p.Organization != "" {
		if err := core.ValidateID(p.Organization); err != nil {
			return fmt.Errorf(i18n.T("project %s: %w", "proyecto %s: %w"), p.ID, err)
		}
	}
	if !filepath.IsAbs(p.Path) {
		return fmt.Errorf(i18n.T("project %s: the path %q is not absolute", "proyecto %s: la ruta %q no es absoluta"), p.ID, p.Path)
	}
	seen := map[string]bool{}
	for _, dep := range p.DependsOn {
		if err := core.ValidateID(dep); err != nil {
			return fmt.Errorf(i18n.T("project %s: %w", "proyecto %s: %w"), p.ID, err)
		}
		if dep == p.ID {
			return fmt.Errorf(i18n.T("project %s: it cannot depend on itself", "proyecto %s: no puede depender de sí mismo"), p.ID)
		}
		if seen[dep] {
			return fmt.Errorf(i18n.T("project %s: the dependency %s is repeated", "proyecto %s: la dependencia %s está repetida"), p.ID, dep)
		}
		seen[dep] = true
	}
	return nil
}

// ListProjects returns the projects sorted by id, each with its
// dependencies sorted by id.
func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	fail := func(err error) error {
		return fmt.Errorf(i18n.T("the projects of %s cannot be read: %w", "no se pueden leer los proyectos de %s: %w"), s.path, err)
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fail(err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `SELECT id, organization_id, path, remote FROM projects ORDER BY id`)
	if err != nil {
		return nil, fail(err)
	}
	var out []Project
	index := map[string]int{}
	for rows.Next() {
		var p Project
		var org sql.NullString
		if err := rows.Scan(&p.ID, &org, &p.Path, &p.Remote); err != nil {
			rows.Close()
			return nil, fail(err)
		}
		p.Organization = org.String
		index[p.ID] = len(out)
		out = append(out, p)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fail(err)
	}

	deps, err := tx.QueryContext(ctx, `SELECT project_id, depends_on FROM project_dependencies ORDER BY project_id, depends_on`)
	if err != nil {
		return nil, fail(err)
	}
	defer deps.Close()
	for deps.Next() {
		var id, dep string
		if err := deps.Scan(&id, &dep); err != nil {
			return nil, fail(err)
		}
		if i, ok := index[id]; ok {
			out[i].DependsOn = append(out[i].DependsOn, dep)
		}
	}
	if err := deps.Err(); err != nil {
		return nil, fail(err)
	}
	return out, nil
}
