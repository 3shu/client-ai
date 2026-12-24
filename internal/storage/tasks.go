package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/orchestrator"
	"github.com/3shu/client-ai/internal/review"
)

// As with the memories, every function takes the scope and the project and
// filters by both.

// TaskState is where a task is. Only an open one can be resumed.
type TaskState string

const (
	TaskOpen    TaskState = "open"
	TaskClosed  TaskState = "closed"
	TaskDropped TaskState = "dropped"
)

// Task is a piece of work that may take several sessions.
type Task struct {
	ID       int64
	Text     string
	State    TaskState
	Profile  orchestrator.Profile // the highest it reached
	Branch   string               // of its last session; empty is a detached HEAD
	Document string               // relative to the repository; empty if it has none
	UsedAt   time.Time
	Base     *string // commit where its change begins, "" before the first one; nil if it is unknown
	Check    *Check  // the last one, or nil
	Review   *Review // the last one, or nil
}

// Check is what a person did to verify a task.
type Check struct {
	Manual   bool   // the person wrote what they checked; no command ran
	Text     string // the command, or what the person wrote
	ExitCode int
	Duration time.Duration
	Head     string // commit
	Tree     string // fingerprint of the code; empty if it changed meanwhile
	At       time.Time
}

// Valid reports whether the check proves something about the code whose
// fingerprint is tree. testsRequired is quality.tests_required.
func (c *Check) Valid(tree string, testsRequired bool) bool {
	return c != nil && c.ExitCode == 0 && tree != "" && c.Tree == tree && !(c.Manual && testsRequired)
}

// Closing is what a task needs to be closed with the present code.
type Closing struct {
	Tree          string // fingerprint of the code
	TestsRequired bool   // quality.tests_required
	ReviewMinimum string // quality.review_minimum
	Approved      bool   // a person has just approved the change
}

// ErrNoTask means the project has no task with that number.
var ErrNoTask error = i18n.Error{En: "there is no task with that number in this project", Es: "no hay una tarea con ese número en este proyecto"}

// CreateTask stores a new task. document chooses its document, given which
// ones other tasks of the project already have.
func (s *Store) CreateTask(ctx context.Context, scope, project, text string, p orchestrator.Profile, branch, base string, at time.Time,
	document func(taken func(string) bool) string) (Task, error) {
	x := Task{Text: text, State: TaskOpen, Profile: p, Branch: branch, Base: &base, UsedAt: at}
	err := s.inTx(ctx, i18n.T("save the task", "guardar la tarea"), func(tx *sql.Tx) error {
		var failed error
		x.Document = document(func(path string) bool {
			var n int
			err := tx.QueryRowContext(ctx, `SELECT count(*) FROM tasks WHERE `+ofProject+` AND document = ?`, scope, project, path).Scan(&n)
			failed = errors.Join(failed, err)
			return err == nil && n > 0
		})
		if failed != nil {
			return failed
		}
		return tx.QueryRowContext(ctx, `INSERT INTO tasks (scope, project_id, text, profile, branch, document, created_at, used_at, base)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?7, ?8) RETURNING id`, scope, project, text, int(p), branch, x.Document, stamp(at), base).Scan(&x.ID)
	})
	return x, err
}

const selectTasks = `SELECT t.id, t.text, t.state, t.profile, t.branch, t.document, t.used_at, t.base,
		c.kind, c.text, c.exit_code, c.duration_ms, c.head, c.tree, c.created_at
	FROM tasks t LEFT JOIN task_checks c ON c.id = (SELECT max(id) FROM task_checks WHERE task_id = t.id)
	WHERE t.scope = ? AND t.project_id = ?`

// Task returns one task, in any state, with its last check.
func (s *Store) Task(ctx context.Context, scope, project string, id int64) (Task, error) {
	l, err := s.tasks(ctx, s.db, selectTasks+` AND t.id = ?`, scope, project, id)
	if err == nil && len(l) == 0 {
		err = ErrNoTask
	}
	if err != nil {
		return Task{}, err
	}
	return l[0], nil
}

// OpenTasks lists the open tasks, the last one used first.
func (s *Store) OpenTasks(ctx context.Context, scope, project string) ([]Task, error) {
	return s.tasks(ctx, s.db, selectTasks+` AND t.state = 'open' ORDER BY t.used_at DESC, t.id DESC`, scope, project)
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) tasks(ctx context.Context, q querier, query string, args ...any) (out []Task, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf(i18n.T("the tasks in %s could not be read: %w", "no se pudieron leer las tareas en %s: %w"), s.path, err)
		}
	}()
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x Task
		var used string
		var base, kind, text, head, tree, at sql.NullString
		var code, ms sql.NullInt64
		if err := rows.Scan(&x.ID, &x.Text, &x.State, &x.Profile, &x.Branch, &x.Document, &used, &base, &kind, &text, &code, &ms, &head, &tree, &at); err != nil {
			return nil, err
		}
		if x.UsedAt, err = time.Parse(time.RFC3339, used); err != nil {
			return nil, err
		}
		if base.Valid {
			x.Base = &base.String
		}
		if kind.Valid {
			x.Check = &Check{Manual: kind.String == "manual", Text: text.String, ExitCode: int(code.Int64),
				Duration: time.Duration(ms.Int64) * time.Millisecond, Head: head.String, Tree: tree.String}
			if x.Check.At, err = time.Parse(time.RFC3339, at.String); err != nil {
				return nil, err
			}
		}
		out = append(out, x)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Review, err = lastReview(ctx, q, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ofOpenTask selects one open task of a project.
const ofOpenTask = ` WHERE id = ? AND ` + ofProject + ` AND state = 'open'`

func openTask(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(errors.New(i18n.T("the task is not open in this project", "la tarea no está abierta en este proyecto")), err)
	}
	return nil
}

// LeaveTask notes the branch of a session of the task that ends.
func (s *Store) LeaveTask(ctx context.Context, scope, project string, id int64, branch string, at time.Time) error {
	return s.inTx(ctx, i18n.T("update the task", "actualizar la tarea"), func(tx *sql.Tx) error {
		return openTask(tx.ExecContext(ctx, `UPDATE tasks SET branch = ?, used_at = ?`+ofOpenTask, branch, stamp(at), id, scope, project))
	})
}

// AddCheck stores the result of a verification.
func (s *Store) AddCheck(ctx context.Context, scope, project string, id int64, c Check) error {
	kind := "command"
	if c.Manual {
		kind = "manual"
	}
	return s.inTx(ctx, i18n.T("save the verification", "guardar la verificación"), func(tx *sql.Tx) error {
		return openTask(tx.ExecContext(ctx, `INSERT INTO task_checks (task_id, kind, text, exit_code, duration_ms, head, tree, created_at)
			SELECT id, ?, ?, ?, ?, ?, ?, ? FROM tasks`+ofOpenTask,
			kind, c.Text, c.ExitCode, c.Duration.Milliseconds(), c.Head, c.Tree, stamp(c.At), id, scope, project))
	})
}

// CloseTask closes a task only if its last check and, if its risk needs one,
// its last review are valid for the present code. Nothing else closes a task.
func (s *Store) CloseTask(ctx context.Context, scope, project string, id int64, at time.Time, c Closing) error {
	return s.inTx(ctx, i18n.T("close the task", "cerrar la tarea"), func(tx *sql.Tx) error {
		l, err := s.tasks(ctx, tx, selectTasks+` AND t.id = ?`, scope, project, id)
		if err != nil {
			return err
		}
		if len(l) == 0 {
			return ErrNoTask
		}
		if !l[0].Check.Valid(c.Tree, c.TestsRequired) {
			return errors.New(i18n.T("it has no current verification of the present code", "no tiene una verificación vigente del código actual"))
		}
		need := review.Needed(l[0].Profile, c.ReviewMinimum)
		if !l[0].Review.Valid(c.Tree, need) {
			return errors.New(i18n.T("it has no current review of the present code, or its findings are pending", "no tiene una revisión vigente del código actual, o sus hallazgos están pendientes"))
		}
		var approved any
		if need == review.Both {
			if !c.Approved {
				return errors.New(i18n.T("a change of high risk needs the approval of a person", "un cambio de riesgo alto necesita la aprobación de una persona"))
			}
			approved = stamp(at)
		}
		return openTask(tx.ExecContext(ctx, `UPDATE tasks SET state = 'closed', ended_at = ?, approved_at = ?`+ofOpenTask, stamp(at), approved, id, scope, project))
	})
}

// DropTask gives up a task. Its document stays.
func (s *Store) DropTask(ctx context.Context, scope, project string, id int64, at time.Time) error {
	return s.inTx(ctx, i18n.T("drop the task", "descartar la tarea"), func(tx *sql.Tx) error {
		return openTask(tx.ExecContext(ctx, `UPDATE tasks SET state = 'dropped', ended_at = ?`+ofOpenTask, stamp(at), id, scope, project))
	})
}
