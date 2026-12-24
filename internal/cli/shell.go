package cli

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os/signal"
	"slices"
	"syscall"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/session"
	"github.com/3shu/client-ai/internal/shell"
	"github.com/3shu/client-ai/internal/workflow"
)

// runShell asks what is missing and opens the shell, one session after another.
func runShell(ctx context.Context, d Deps, out, errOut io.Writer) error {
	screen := d.In // the terminal itself
	if d.In != nil {
		d.In = bufio.NewReader(d.In) // one for all the answers: it reads ahead
	}
	if d.Interactive && d.In != nil {
		if err := setup(ctx, d, out); err != nil {
			return err
		}
	}
	accepted := ""
	for next := (shell.Next{}); ; {
		var err error
		next, err = shellSession(ctx, d, screen, out, errOut, startOptions{shell: true, task: next.Task, resume: next.Resume, accepted: &accepted})
		if err != nil || next == (shell.Next{}) {
			return err
		}
	}
}

// shellSession is one session on the screen. A task is of one session at a
// time, so creating or resuming one ends it and returns the next.
func shellSession(ctx context.Context, d Deps, screen io.Reader, out, errOut io.Writer, o startOptions) (shell.Next, error) {
	// Closing the window of the terminal only closes the screen, so that the
	// session is recorded and its private files are deleted.
	window, stop := signal.NotifyContext(ctx, syscall.SIGHUP)
	defer stop()
	s, err := prepareSession(ctx, d, out, errOut, o)
	if err != nil {
		return shell.Next{}, err
	}
	defer s.close()
	var notice bytes.Buffer // the screen would cover it
	s.print(ctx, &notice, &notice)

	c := claude.NewConversation(ctx, s.inst, s.root, claude.StreamArgs(s.settingsFile, s.mcpFile, s.model, s.plugin, claude.Agents(s.eff)))
	asking, stopAsking := context.WithCancel(ctx)
	defer stopAsking()
	next, runErr := shell.Shell{Title: s.project.ID, Model: s.model, Notice: notice.String(), First: s.first,
		Events: c.Events(), Requests: s.asks(asking), Send: c.Send, Interrupt: c.Interrupt,
		Remember: func(command string) error {
			return s.store.Approve(ctx, s.project.Scope(), s.project.ID, command, d.now())
		},
		Status: func() []shell.Row { return s.status(ctx) },
		Tasks: func() (string, error) {
			var list bytes.Buffer
			err := listTasks(ctx, s.work(d, &list))
			return list.String(), err
		},
		Open: func(n shell.Next) error { return s.canOpen(ctx, n) }}.Run(window, screen, out)
	s.asker.Close() // nobody can answer now
	if err := c.Close(); err != nil {
		fmt.Fprintf(errOut, i18n.T("WARNING  %v\n", "AVISO  %v\n"), err)
	}
	code := 0
	if runErr != nil {
		code = -1
	}
	if s.finish(ctx, d, out, errOut, code, runErr) {
		if next != (shell.Next{}) { // the person had already asked for another task
			fmt.Fprintf(out, i18n.T("The findings of task #%d wait for you to resume it.\n", "Los hallazgos de la tarea #%d esperan a que la retomes.\n"), s.task.ID)
		} else {
			next.Resume = s.task.ID
		}
	}
	if runErr != nil {
		return next, fmt.Errorf(i18n.T("the shell failed; client-ai start still works: %w", "el shell falló; client-ai start sigue funcionando: %w"), runErr)
	}
	return next, nil
}

// canOpen finds out, before this session ends, why another could not open.
func (s *preparedSession) canOpen(ctx context.Context, n shell.Next) error {
	if n.Task != "" {
		return checkTask(n.Task)
	}
	if n.Resume == s.task.ID {
		return fmt.Errorf(i18n.T("this session is already on task #%d", "esta sesión ya es de la tarea #%d"), n.Resume)
	}
	_, err := openTaskOf(ctx, s.store, s.project, n.Resume)
	return err
}

// status is what the panel shows of Git, the database and the policy. It says
// what it could not read; the failure itself appears when the session ends.
func (s *preparedSession) status(ctx context.Context) []shell.Row {
	unknown, none := i18n.T("unknown", "desconocido"), i18n.T("none", "ninguno")
	branch := session.Branch(ctx, s.root)
	if branch == "" {
		branch = i18n.T("none (detached HEAD)", "ninguna (HEAD separado)")
	}
	changes := unknown
	if n, err := session.Changes(ctx, s.root); err == nil {
		switch n {
		case 0:
			changes = none
		case 1:
			changes = i18n.T("1 file", "1 archivo")
		default:
			changes = fmt.Sprintf(i18n.T("%d files", "%d archivos"), n)
		}
	}
	task, agents := i18n.T("none", "ninguna"), unknown
	counts, err := s.store.RequestCounts(ctx, s.id)
	if err == nil {
		if budget := counts.Profile.Budget(); budget == 0 || s.state.Subagents.Disabled {
			agents = none
		} else {
			agents = fmt.Sprintf(i18n.T("%d of %d", "%d de %d"), counts.Spent(), budget)
		}
	}
	if s.task.ID != 0 {
		task = fmt.Sprintf("#%d", s.task.ID)
		if err == nil {
			task += " · " + counts.Profile.Label()
		}
	}
	memory := unknown
	if confirmed, candidates, err := s.store.CountMemories(ctx, s.project.Scope(), s.project.ID); err == nil {
		memory = i18n.T("none", "ninguna")
		if confirmed+candidates > 0 {
			memory = fmt.Sprintf(i18n.T("%d approved", "%d aprobadas"), confirmed)
		}
		if candidates > 0 {
			memory += fmt.Sprintf(i18n.T(", %d to review", ", %d por revisar"), candidates)
		}
	}
	rows := []shell.Row{
		{Label: i18n.T("Folder", "Carpeta"), Value: s.st.display(s.root)},
		{Label: i18n.T("Branch", "Rama"), Value: branch},
		{Label: i18n.T("Changes", "Cambios"), Value: changes},
		{Label: i18n.T("Scope", "Ámbito"), Value: s.label},
		{Label: i18n.T("Task", "Tarea"), Value: task},
		{Label: i18n.T("Agents", "Agentes"), Value: agents},
		{Label: i18n.T("Memory", "Memoria"), Value: memory},
	}
	if s.task.ID != 0 {
		// The risk of the task may have gone up in this session.
		value := unknown
		t, err := s.store.Task(ctx, s.project.Scope(), s.project.ID, s.task.ID)
		if tree, treeErr := workflow.Fingerprint(ctx, s.root); err == nil && treeErr == nil {
			if value = reviewText(t, tree, reviewMinimum(s.eff)); value == "" {
				value = i18n.T("not needed", "no hace falta")
			}
		}
		rows = slices.Insert(rows, 5, shell.Row{Label: i18n.T("Review", "Revisión"), Value: value})
	}
	return rows
}
