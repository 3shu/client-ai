package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/3shu/client-ai/internal/i18n"
)

// Approve keeps a command that a person approved for good in a project.
func (s *Store) Approve(ctx context.Context, scope, project, command string, at time.Time) error {
	return s.inTx(ctx, i18n.T("record the approval", "registrar la aprobación"), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO approvals (scope, project_id, command, created_at) VALUES (?, ?, ?, ?)
			ON CONFLICT DO NOTHING`, scope, project, command, stamp(at))
		return err
	})
}

// Approvals returns the approved commands of a project, the oldest first.
func (s *Store) Approvals(ctx context.Context, scope, project string) (out []string, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT command FROM approvals WHERE scope = ? AND project_id = ? ORDER BY created_at, command`, scope, project)
	if err == nil {
		defer rows.Close()
		for rows.Next() && err == nil {
			var c string
			err = rows.Scan(&c)
			out = append(out, c)
		}
		if err == nil {
			err = rows.Err()
		}
	}
	if err != nil {
		return nil, fmt.Errorf(i18n.T("the approved commands could not be read from %s: %w", "no se pudieron leer los comandos aprobados de %s: %w"), s.path, err)
	}
	return out, nil
}

// ForgetApprovals makes every command of a project ask again.
func (s *Store) ForgetApprovals(ctx context.Context, scope, project string) error {
	return s.inTx(ctx, i18n.T("forget the approvals", "olvidar las aprobaciones"), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM approvals WHERE scope = ? AND project_id = ?`, scope, project)
		return err
	})
}
