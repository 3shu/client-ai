package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/review"
)

// Review is a finished review of a task. One that fails is not stored.
type Review struct {
	ID       int64
	Round    int // 1 is the first of the task
	Level    review.Level
	Base     string
	Tree     string // fingerprint of the code
	Partial  bool   // some file did not fit
	Accepted string // why a person accepts it as it is
	Findings []review.Finding
	At       time.Time
}

// Pending reports whether a person has to correct or accept something.
func (r *Review) Pending() bool {
	return r != nil && r.Accepted == "" && (r.Partial || review.Blocks(r.Findings))
}

// Valid reports whether the review lets the code whose fingerprint is tree be
// closed when it needs that level.
func (r *Review) Valid(tree string, need review.Level) bool {
	return need == review.None || r != nil && tree != "" && r.Tree == tree && r.Level >= need && !r.Pending()
}

// AddReview stores a review and its findings. Round and ID are set here.
func (s *Store) AddReview(ctx context.Context, scope, project string, task int64, r Review) (Review, error) {
	err := s.inTx(ctx, i18n.T("save the review", "guardar la revisión"), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO reviews (task_id, level, base, tree, partial, created_at)
			SELECT id, ?, ?, ?, ?, ? FROM tasks`+ofOpenTask, int(r.Level), r.Base, r.Tree, r.Partial, stamp(r.At), task, scope, project)
		if err := openTask(res, err); err != nil {
			return err
		}
		if r.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		for _, f := range r.Findings {
			if _, err := tx.ExecContext(ctx, `INSERT INTO findings (review_id, role, severity, file, line, text, example) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				r.ID, f.Role, f.Severity, f.File, f.Line, f.Text, f.Case); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `SELECT count(*) FROM reviews WHERE task_id = ?`, task).Scan(&r.Round)
	})
	return r, err
}

// AcceptReview notes why a person accepts the last review of an open task.
func (s *Store) AcceptReview(ctx context.Context, scope, project string, task, id int64, reason string, at time.Time) error {
	return s.inTx(ctx, i18n.T("accept the review", "aceptar la revisión"), func(tx *sql.Tx) error {
		if reason == "" {
			return errors.New(i18n.T("it needs a reason", "hace falta un motivo"))
		}
		return openTask(tx.ExecContext(ctx, `UPDATE reviews SET accepted = ?, accepted_at = ?
			WHERE accepted = '' AND id = ? AND id = (SELECT max(id) FROM reviews WHERE task_id = (SELECT id FROM tasks`+ofOpenTask+`))`,
			reason, stamp(at), id, task, scope, project))
	})
}

// lastReview returns nil if the task has none.
func lastReview(ctx context.Context, q querier, task int64) (*Review, error) {
	rows, err := q.QueryContext(ctx, `SELECT r.id, (SELECT count(*) FROM reviews WHERE task_id = r.task_id), r.level, r.base, r.tree, r.partial, r.accepted, r.created_at,
			f.role, f.severity, f.file, f.line, f.text, f.example
		FROM reviews r LEFT JOIN findings f ON f.review_id = r.id
		WHERE r.id = (SELECT max(id) FROM reviews WHERE task_id = ?) ORDER BY f.id`, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var r *Review
	for rows.Next() {
		var x Review
		var at string
		var role, severity, file, text, example sql.NullString
		var line sql.NullInt64
		if err := rows.Scan(&x.ID, &x.Round, &x.Level, &x.Base, &x.Tree, &x.Partial, &x.Accepted, &at, &role, &severity, &file, &line, &text, &example); err != nil {
			return nil, err
		}
		if r == nil {
			if x.At, err = time.Parse(time.RFC3339, at); err != nil {
				return nil, err
			}
			r = &x
		}
		if role.Valid {
			r.Findings = append(r.Findings, review.Finding{Role: role.String, Severity: severity.String, File: file.String,
				Line: int(line.Int64), Text: text.String, Case: example.String})
		}
	}
	return r, rows.Err()
}
