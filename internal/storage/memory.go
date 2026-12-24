package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/memory"
)

// Every function here takes the scope and the project, or the session that
// has them, and filters by both. There is no search across projects.

const ofProject = `scope = ? AND project_id = ?`

// ProposeMemories stores what Claude proposed in a session as candidates. A
// text that is already a candidate, confirmed or rejected is ignored, and so
// is the number of a memory that cannot be replaced.
func (s *Store) ProposeMemories(ctx context.Context, session string, at time.Time, ps []memory.Proposal) error {
	return s.inTx(ctx, i18n.T("save the proposed memories", "guardar las memorias propuestas"), func(tx *sql.Tx) error {
		for _, p := range ps {
			if _, err := tx.ExecContext(ctx, `INSERT INTO memory_entries (scope, project_id, session_id, kind, text, key, state, origin, replaces, created_at)
				SELECT s.scope, s.project_id, s.id, ?, ?, ?, 'candidate', 'claude',
					(SELECT id FROM memory_entries m WHERE m.id = ? AND m.scope = s.scope AND m.project_id = s.project_id AND m.state = 'confirmed'), ?
				FROM sessions s WHERE s.id = ?
				ON CONFLICT DO NOTHING`, string(p.Kind), p.Text, memory.Key(p.Text), p.Replaces, stamp(at), session); err != nil {
				return err
			}
		}
		// The insert cannot tell an unknown session from a repeated text.
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE id = ?`, session).Scan(&n); err != nil || n != 1 {
			return errors.Join(errNoSession, err)
		}
		return nil
	})
}

// AddMemory stores a memory a person wrote, already confirmed. If its text
// was a candidate or had been rejected, that one becomes confirmed.
func (s *Store) AddMemory(ctx context.Context, scope, project string, at time.Time, p memory.Proposal) (id int64, err error) {
	err = s.inTx(ctx, i18n.T("save the memory", "guardar la memoria"), func(tx *sql.Tx) error {
		if p.Replaces != 0 {
			if err := replace(ctx, tx, scope, project, p.Replaces); err != nil {
				return err
			}
		}
		var replaces any
		if p.Replaces != 0 {
			replaces = p.Replaces
		}
		err := tx.QueryRowContext(ctx, `INSERT INTO memory_entries (scope, project_id, kind, text, key, state, origin, replaces, created_at, decided_at)
			VALUES (?1, ?2, ?3, ?4, ?5, 'confirmed', 'person', ?6, ?7, ?7)
			ON CONFLICT (scope, project_id, key) WHERE state <> 'replaced' DO UPDATE SET kind = excluded.kind, text = excluded.text, state = 'confirmed',
				origin = 'person', session_id = NULL, replaces = excluded.replaces, created_at = excluded.created_at, decided_at = excluded.decided_at
				WHERE state <> 'confirmed'
			RETURNING id`, scope, project, string(p.Kind), p.Text, memory.Key(p.Text), replaces, stamp(at)).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New(i18n.T("there is already a confirmed memory with that text", "ya hay una memoria confirmada con ese texto"))
		}
		return err
	})
	return id, err
}

func replace(ctx context.Context, tx *sql.Tx, scope, project string, id int64) error {
	return found(id, i18n.T("confirmed", "confirmada"))(tx.ExecContext(ctx, `UPDATE memory_entries SET state = 'replaced' WHERE id = ? AND `+ofProject+` AND state = 'confirmed'`, id, scope, project))
}

func found(id int64, state string) func(sql.Result, error) error {
	return func(res sql.Result, err error) error {
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.Join(fmt.Errorf(i18n.T("this project has no %[2]s memory #%[1]d", "este proyecto no tiene una memoria #%d %s"), id, state), err)
		}
		return nil
	}
}

// DecideMemory confirms or rejects a candidate. Confirming one that replaces
// another changes both. If the other is no longer confirmed, there is nothing
// left to replace.
func (s *Store) DecideMemory(ctx context.Context, scope, project string, id int64, at time.Time, approve bool) error {
	return s.inTx(ctx, i18n.T("save the decision", "guardar la decisión"), func(tx *sql.Tx) error {
		state := memory.Rejected
		if approve {
			state = memory.Confirmed
			if _, err := tx.ExecContext(ctx, `UPDATE memory_entries SET state = 'replaced' WHERE `+ofProject+` AND state = 'confirmed'
				AND id = (SELECT replaces FROM memory_entries WHERE id = ? AND `+ofProject+` AND state = 'candidate')`, scope, project, id, scope, project); err != nil {
				return err
			}
		}
		return found(id, i18n.T("pending", "por aprobar"))(tx.ExecContext(ctx, `UPDATE memory_entries SET state = ?, decided_at = ? WHERE id = ? AND `+ofProject+` AND state = 'candidate'`,
			string(state), stamp(at), id, scope, project))
	})
}

// RemoveMemory deletes a memory in any state.
func (s *Store) RemoveMemory(ctx context.Context, scope, project string, id int64) error {
	return s.inTx(ctx, i18n.T("delete the memory", "borrar la memoria"), func(tx *sql.Tx) error {
		return found(id, "")(tx.ExecContext(ctx, `DELETE FROM memory_entries WHERE id = ? AND `+ofProject, id, scope, project))
	})
}

const selectMemories = `SELECT m.id, m.kind, m.text, m.state, m.origin = 'claude', m.created_at, coalesce(r.id, 0), coalesce(r.text, '')
	FROM memory_entries m
	LEFT JOIN memory_entries r ON r.id = m.replaces AND r.scope = m.scope AND r.project_id = m.project_id AND r.state = 'confirmed'`

// Memories lists the memories of a project, the newest first. An empty state
// is any.
func (s *Store) Memories(ctx context.Context, scope, project string, state memory.State) ([]memory.Entry, error) {
	return s.memories(ctx, selectMemories+` WHERE m.scope = ?1 AND m.project_id = ?2 AND (?3 = '' OR m.state = ?3) ORDER BY m.id DESC`, scope, project, string(state))
}

// SearchMemories returns the memories that match an expression of
// memory.Query, by relevance and then by date. An empty one matches nothing.
func (s *Store) SearchMemories(ctx context.Context, scope, project string, state memory.State, query string, limit int) ([]memory.Entry, error) {
	if query == "" {
		return nil, nil
	}
	return s.memories(ctx, selectMemories+` JOIN memory_fts f ON f.rowid = m.id
		WHERE memory_fts MATCH ?4 AND m.scope = ?1 AND m.project_id = ?2 AND (?3 = '' OR m.state = ?3) ORDER BY f.rank, m.id DESC LIMIT ?5`,
		scope, project, string(state), query, limit)
}

func (s *Store) memories(ctx context.Context, query string, args ...any) (out []memory.Entry, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf(i18n.T("the memory in %s could not be read: %w", "no se pudo leer la memoria en %s: %w"), s.path, err)
		}
	}()
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e memory.Entry
		var at string
		if err := rows.Scan(&e.ID, &e.Kind, &e.Text, &e.State, &e.ByClaude, &at, &e.Replaces, &e.ReplacedText); err != nil {
			return nil, err
		}
		if e.At, err = time.Parse(time.RFC3339, at); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CountMemories returns how many are confirmed and how many wait for a
// decision.
func (s *Store) CountMemories(ctx context.Context, scope, project string) (confirmed, candidates int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE state = 'confirmed'), count(*) FILTER (WHERE state = 'candidate')
		FROM memory_entries WHERE `+ofProject, scope, project).Scan(&confirmed, &candidates)
	if err != nil {
		err = fmt.Errorf(i18n.T("the memory in %s could not be read: %w", "no se pudo leer la memoria en %s: %w"), s.path, err)
	}
	return confirmed, candidates, err
}
