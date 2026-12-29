package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/orchestrator"
)

// Session is one run of Claude Code started by client-ai.
type Session struct {
	ID         string
	Project    string
	Scope      string // personal or the organization id
	Instance   string
	Model      string
	PolicyHash string
	Profile    orchestrator.Profile // of --task; Unknown without it
	StartedAt  time.Time
	Task       int64 // 0 if it has none
}

// Kinds of audit event.
const (
	AuditSessionStart    = "session_start"
	AuditSessionEnd      = "session_end"
	AuditRemoteConfirmed = "remote_confirmed" // the user accepted an ID-201
	AuditClassified      = "task_classified"
	AuditReviewStart     = "review_start" // of one reviewer, whose session it is
	AuditReviewEnd       = "review_end"
)

// Event is one row of the audit log. Detail must not contain secrets.
type Event struct {
	Kind   string
	Detail any
}

// BeginSession records a session and its first events in one transaction.
func (s *Store) BeginSession(ctx context.Context, x Session, events ...Event) error {
	return s.inTx(ctx, i18n.T("record session ", "registrar la sesión ")+x.ID, func(tx *sql.Tx) error {
		var task any
		if x.Task != 0 {
			task = x.Task
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO sessions (id, project_id, scope, instance, model, policy_hash, started_at, profile, task_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			x.ID, x.Project, x.Scope, x.Instance, x.Model, x.PolicyHash, stamp(x.StartedAt), int(x.Profile), task); err != nil {
			return err
		}
		for _, e := range events {
			if err := audit(ctx, tx, x.ID, x.StartedAt, e); err != nil {
				return err
			}
		}
		return nil
	})
}

// EndSession closes a session that is still open, after its last events.
func (s *Store) EndSession(ctx context.Context, id string, at time.Time, exitCode int, events ...Event) error {
	return s.inTx(ctx, i18n.T("close session ", "cerrar la sesión ")+id, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE sessions SET ended_at = ?, exit_code = ? WHERE id = ? AND ended_at IS NULL`, stamp(at), exitCode, id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.Join(errors.New(i18n.T("there is no open session with that id", "no hay una sesión abierta con ese id")), err)
		}
		for _, e := range append(events, Event{AuditSessionEnd, map[string]int{"exit_code": exitCode}}) {
			if err := audit(ctx, tx, id, at, e); err != nil {
				return err
			}
		}
		return nil
	})
}

// audit takes the project and the scope from the session, so an event can
// never land in another scope.
func audit(ctx context.Context, tx *sql.Tx, session string, at time.Time, e Event) error {
	detail, err := json.Marshal(e.Detail)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_events (at, session_id, project_id, scope, kind, detail)
		SELECT ?, id, project_id, scope, ?, ? FROM sessions WHERE id = ?`, stamp(at), e.Kind, string(detail), session)
	return err
}

func (s *Store) inTx(ctx context.Context, what string, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		if err = f(tx); err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		return fmt.Errorf(i18n.T("could not %s in %s: %w", "no se pudo %s en %s: %w"), what, s.path, err)
	}
	return nil
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }
