package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/orchestrator"
)

// Usage is what a subagent consumed. Input includes the cache.
type Usage struct{ Input, Output int64 }

// Decide judges a launch with what the request has already used.
type Decide func(orchestrator.Launch, orchestrator.Counts) (orchestrator.Run, string)

var errNoSession error = i18n.Error{En: "the session is not registered", Es: "la sesión no está registrada"}

// one requires a statement to have changed exactly one row.
func one(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(errNoSession, err)
	}
	return nil
}

// BeginRequest starts a request of the user: it raises the profile if the
// text asks for more, never lowers it, and starts the counts again. It
// returns the profile in force. A launch without an answer was interrupted.
func (s *Store) BeginRequest(ctx context.Context, session string, at time.Time, c orchestrator.Classification) (orchestrator.Profile, error) {
	p := c.Profile
	err := s.inTx(ctx, i18n.T("record the request", "registrar la solicitud"), func(tx *sql.Tx) error {
		if err := one(tx.ExecContext(ctx, `UPDATE sessions SET profile = max(profile, ?), request = request + (shared_budget = 0) WHERE id = ?`, int(p), session)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE agent_runs SET outcome = 'interrupted' WHERE session_id = ? AND agent_id IS NULL AND outcome IS NULL`, session); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT profile FROM sessions WHERE id = ?`, session).Scan(&p); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET profile = max(profile, ?) WHERE id = (SELECT task_id FROM sessions WHERE id = ?)`, int(p), session); err != nil {
			return err
		}
		// The signals and never the text.
		return audit(ctx, tx, session, at, Event{AuditClassified, map[string]any{"profile": c.Profile.String(), "in_force": p.String(), "signals": append([]string{}, c.Signals...)}})
	})
	return p, err
}

// ShareBudget makes the rest of the session one request. It is for scheduled
// prompts, which cannot be told from the ones the user writes.
func (s *Store) ShareBudget(ctx context.Context, session string) error {
	return s.inTx(ctx, i18n.T("set the budget of the session", "fijar el presupuesto de la sesión"), func(tx *sql.Tx) error {
		return one(tx.ExecContext(ctx, `UPDATE sessions SET shared_budget = 1 WHERE id = ?`, session))
	})
}

// LaunchAgent decides and records a launch in one transaction, so that
// simultaneous ones cannot exceed the budget. It returns why it is denied.
func (s *Store) LaunchAgent(ctx context.Context, session string, at time.Time, toolUse string, x orchestrator.Launch, decide Decide) (denied string, err error) {
	err = s.inTx(ctx, i18n.T("record the subagent", "registrar el subagente"), func(tx *sql.Tx) error {
		denied, err = launchAgent(ctx, tx, session, at, toolUse, nil, x, decide)
		return err
	})
	return denied, err
}

// ResumeAgent does the same for a message to a subagent. One that is still
// working just receives it. known is false if this session did not launch it.
func (s *Store) ResumeAgent(ctx context.Context, session string, at time.Time, toolUse, agentID string, decide Decide) (denied string, known bool, err error) {
	err = s.inTx(ctx, i18n.T("record the subagent", "registrar el subagente"), func(tx *sql.Tx) error {
		x := orchestrator.Launch{Resumed: true}
		var ended bool
		err := tx.QueryRowContext(ctx, `SELECT agent, requested_model,
				EXISTS (SELECT 1 FROM agent_ends e WHERE e.session_id = r.session_id AND e.agent_id = r.agent_id AND e.ended_at IS NOT NULL)
			FROM agent_runs r WHERE session_id = ? AND agent_id = ? ORDER BY id DESC LIMIT 1`, session, agentID).Scan(&x.Agent, &x.Model, &ended)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		known = err == nil
		if err != nil || !ended {
			return err
		}
		if denied, err = launchAgent(ctx, tx, session, at, toolUse, agentID, x, decide); err != nil || denied != "" {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE agent_ends SET ended_at = NULL WHERE session_id = ? AND agent_id = ?`, session, agentID)
		return err
	})
	return denied, known, err
}

func launchAgent(ctx context.Context, tx *sql.Tx, session string, at time.Time, toolUse string, agentID any, x orchestrator.Launch, decide Decide) (string, error) {
	var c orchestrator.Counts
	var request int
	err := tx.QueryRowContext(ctx, `SELECT profile, request, EXISTS (
			SELECT 1 FROM agent_runs r WHERE r.session_id = s.id AND r.agent = ? AND r.outcome IS NULL AND NOT EXISTS (
				SELECT 1 FROM agent_ends e WHERE e.session_id = r.session_id AND e.agent_id = r.agent_id AND e.ended_at IS NOT NULL))
		FROM sessions s WHERE id = ?`, orchestrator.Implementer, session).Scan(&c.Profile, &request, &c.Implementing)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNoSession
	}
	if err != nil {
		return "", err
	}
	if c.Runs, err = runs(ctx, tx, `session_id = ? AND request = ?`, session, request); err != nil {
		return "", err
	}
	run, denied := decide(x, c)
	if denied != "" {
		return denied, nil
	}
	return "", one(tx.ExecContext(ctx, `INSERT INTO agent_runs (session_id, project_id, scope, request, tool_use_id, agent_id, agent, requested_model, escalated, reason, started_at)
		SELECT id, project_id, scope, request, ?, ?, ?, ?, ?, ?, ? FROM sessions WHERE id = ?`,
		toolUse, agentID, run.Agent, run.Model, run.Escalated, run.Reason, stamp(at), session))
}

// RequestCounts returns the profile in force and what the current request has
// launched.
func (s *Store) RequestCounts(ctx context.Context, session string) (orchestrator.Counts, error) {
	var c orchestrator.Counts
	err := s.inTx(ctx, i18n.T("read the subagents", "leer los subagentes"), func(tx *sql.Tx) error {
		var request int
		err := tx.QueryRowContext(ctx, `SELECT profile, request FROM sessions WHERE id = ?`, session).Scan(&c.Profile, &request)
		if err != nil {
			return err
		}
		c.Runs, err = runs(ctx, tx, `session_id = ? AND request = ?`, session, request)
		return err
	})
	return c, err
}

// runs leaves out the launches Claude Code rejected.
func runs(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]orchestrator.Run, error) {
	rows, err := tx.QueryContext(ctx, `SELECT agent, requested_model, escalated, reason FROM agent_runs
		WHERE outcome IS NOT 'failed' AND `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []orchestrator.Run
	for rows.Next() {
		var r orchestrator.Run
		if err := rows.Scan(&r.Agent, &r.Model, &r.Escalated, &r.Reason); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AgentStarted stores the id and the real model of a launch.
func (s *Store) AgentStarted(ctx context.Context, session, toolUse, agentID, model string) error {
	return s.inTx(ctx, i18n.T("record the start of the subagent", "registrar el inicio del subagente"), func(tx *sql.Tx) error {
		return one(tx.ExecContext(ctx, `UPDATE agent_runs SET agent_id = ?, model = ? WHERE session_id = ? AND tool_use_id = ?`, agentID, model, session, toolUse))
	})
}

// AgentFailed marks a launch that Claude Code rejected.
func (s *Store) AgentFailed(ctx context.Context, session, toolUse string) error {
	return s.inTx(ctx, i18n.T("record the failure of the subagent", "registrar el fallo del subagente"), func(tx *sql.Tx) error {
		return one(tx.ExecContext(ctx, `UPDATE agent_runs SET outcome = 'failed' WHERE session_id = ? AND tool_use_id = ?`, session, toolUse))
	})
}

// AgentEnded stores the end of a subagent. A nil usage is unknown.
func (s *Store) AgentEnded(ctx context.Context, session, agentID string, at time.Time, model string, u *Usage) error {
	var input, output any
	if u != nil {
		input, output = u.Input, u.Output
	}
	return s.inTx(ctx, i18n.T("record the end of the subagent", "registrar el final del subagente"), func(tx *sql.Tx) error {
		return one(tx.ExecContext(ctx, `INSERT INTO agent_ends (session_id, project_id, scope, agent_id, model, ended_at, input_tokens, output_tokens)
			SELECT id, project_id, scope, ?, ?, ?, ?, ? FROM sessions WHERE id = ?
			ON CONFLICT DO UPDATE SET model = excluded.model, ended_at = excluded.ended_at,
				input_tokens = excluded.input_tokens, output_tokens = excluded.output_tokens`,
			agentID, model, stamp(at), input, output, session))
	})
}

// AgentStopped closes a subagent that gave no end, such as one stopped
// halfway. An id this session did not launch is ignored: other background
// tasks give the same notice.
func (s *Store) AgentStopped(ctx context.Context, session, agentID string, at time.Time) error {
	return s.inTx(ctx, i18n.T("record the end of the subagent", "registrar el final del subagente"), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO agent_ends (session_id, project_id, scope, agent_id, ended_at)
			SELECT session_id, project_id, scope, agent_id, ? FROM agent_runs WHERE session_id = ? AND agent_id = ? LIMIT 1
			ON CONFLICT DO UPDATE SET ended_at = coalesce(ended_at, excluded.ended_at)`, stamp(at), session, agentID)
		return err
	})
}

// AgentSummary is what the subagents of a session did.
type AgentSummary struct {
	Runs    []orchestrator.Run
	Usage   Usage
	Unknown int // subagents whose usage is not known
}

// Agents returns the summary of a session.
func (s *Store) Agents(ctx context.Context, session string) (AgentSummary, error) {
	var out AgentSummary
	err := s.inTx(ctx, i18n.T("read the subagents", "leer los subagentes"), func(tx *sql.Tx) (err error) {
		if out.Runs, err = runs(ctx, tx, `session_id = ?`, session); err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, `SELECT coalesce(sum(input_tokens), 0), coalesce(sum(output_tokens), 0) FROM agent_ends WHERE session_id = ?`,
			session).Scan(&out.Usage.Input, &out.Usage.Output); err != nil {
			return err
		}
		// A launch without an id counts by itself.
		return tx.QueryRowContext(ctx, `SELECT count(DISTINCT coalesce(r.agent_id, r.tool_use_id)) FROM agent_runs r
			LEFT JOIN agent_ends e ON e.session_id = r.session_id AND e.agent_id = r.agent_id
			WHERE r.session_id = ? AND r.outcome IS NOT 'failed' AND (e.ended_at IS NULL OR e.input_tokens IS NULL)`, session).Scan(&out.Unknown)
	})
	return out, err
}
