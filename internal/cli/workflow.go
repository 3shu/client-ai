package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/memory"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/policy"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/review"
	"github.com/3shu/client-ai/internal/session"
	"github.com/3shu/client-ai/internal/storage"
	"github.com/3shu/client-ai/internal/workflow"
)

func newWorkflowCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workflow",
		Short: i18n.T("See, verify and close the tasks of the project", "Consulta, verifica y cierra las tareas del proyecto"),
		Long: i18n.T(`Tasks are created with client-ai start --task and resumed with client-ai start --resume. A task
is closed only if the tests of the project pass with the current code, and a person runs them.`,
			`Las tareas se crean con client-ai start --task y se retoman con client-ai start --resume. Una tarea
se cierra solo si las pruebas del proyecto pasan con el código actual, y las ejecuta una persona.`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(&cobra.Command{
		Use: "list",
		Short: i18n.T("Show the open tasks, with their branch and their verification",
			"Muestra las tareas abiertas, con su rama y su verificación"),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withPolicy(cmd, d, false, listTasks)
		},
	}, &cobra.Command{
		Use: i18n.T("verify <number>", "verify <número>"),
		Short: i18n.T("Run the tests of the project and, if they pass, offer to close the task",
			"Ejecuta las pruebas del proyecto y, si pasan, ofrece cerrar la tarea"),
		Long: i18n.T(`Runs project.test_command at the root of the repository, without a shell and outside the sandbox, with
your permissions. It saves the result, not the output. If the project does not define it, it asks what you checked.`,
			`Ejecuta project.test_command en la raíz del repositorio, sin shell y fuera del sandbox, con tus
permisos. Guarda el resultado, no la salida. Si el proyecto no lo define, pide qué comprobaste.`),
		Args: cobra.ExactArgs(1),
		RunE: onTask(d, func(ctx context.Context, w work, t storage.Task) (bool, error) { return w.verify(ctx, t) }),
	}, &cobra.Command{
		Use:   i18n.T("drop <number>", "drop <número>"),
		Short: i18n.T("Drop a task without deleting its document", "Descarta una tarea sin borrar su documento"),
		Args:  cobra.ExactArgs(1),
		RunE: onTask(d, func(ctx context.Context, w work, t storage.Task) (bool, error) {
			return false, w.drop(ctx, t)
		}),
	})
	return cmd
}

// onTask runs f with an open task. If it reports that the person wants to
// correct the change, the task is resumed.
func onTask(d Deps, f func(context.Context, work, storage.Task) (bool, error)) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		id, err := strconv.ParseInt(strings.TrimPrefix(args[0], "#"), 10, 64)
		if err != nil || id < 1 {
			return fmt.Errorf(i18n.T("%q is not the number of a task; see it with client-ai workflow list",
				"%q no es el número de una tarea; consúltalo con client-ai workflow list"), args[0])
		}
		correct := false
		err = withPolicy(cmd, d, true, func(ctx context.Context, w work) error {
			d.In = w.in // it read ahead
			t, err := openTaskOf(ctx, w.store, w.project, id)
			if err != nil {
				return err
			}
			correct, err = f(ctx, w, t)
			return err
		})
		if err != nil || !correct {
			return err
		}
		ctx := cmd.Context()
		if ctx == nil {
			ctx = context.Background()
		}
		return runStart(ctx, d, cmd.OutOrStdout(), cmd.ErrOrStderr(), startOptions{resume: id})
	}
}

// withPolicy adds to withProject the policy and the root of the working tree.
func withPolicy(cmd *cobra.Command, d Deps, write bool, f func(context.Context, work) error) error {
	return withProject(cmd, d, write, func(ctx context.Context, in *bufio.Reader, out io.Writer, st *state, s *storage.Store, p project.Project) error {
		eff, diags, err := resolvePolicy(d, st, p, nil)
		if err != nil {
			return err
		}
		if eff == nil {
			fmt.Fprint(cmd.ErrOrStderr(), diags.Format(st.home))
			return errReported
		}
		dir, err := os.Getwd()
		if err != nil {
			return fmt.Errorf(i18n.T("the current folder could not be read: %w", "no se pudo leer la carpeta actual: %w"), err)
		}
		root, err := d.git().TopLevel(ctx, dir)
		if err != nil {
			return err
		}
		return f(ctx, work{d: d, in: in, out: out, st: st, store: s, project: p, eff: eff, root: root})
	})
}

func testsRequired(eff *policy.Effective) bool {
	r, _ := eff.Get("policy.quality.tests_required")
	return r.Value == true
}

func listTasks(ctx context.Context, w work) error {
	out, s, p, eff, root := w.out, w.store, w.project, w.eff, w.root
	l, err := s.OpenTasks(ctx, p.Scope(), p.ID)
	if err != nil {
		return err
	}
	switch len(l) {
	case 0:
		fmt.Fprintf(out, i18n.T("%s (%s): no open tasks\n", "%s (%s): ninguna tarea abierta\n"), p.ID, p.Scope())
		return nil
	case 1:
		fmt.Fprintf(out, i18n.T("%s (%s): 1 open task\n", "%s (%s): 1 tarea abierta\n"), p.ID, p.Scope())
	default:
		fmt.Fprintf(out, i18n.T("%s (%s): %d open tasks\n", "%s (%s): %d tareas abiertas\n"), p.ID, p.Scope(), len(l))
	}
	tree, err := workflow.Fingerprint(ctx, root)
	if err != nil {
		return err
	}
	for _, t := range l {
		status := checkText(t.Check, tree, testsRequired(eff))
		if r := reviewText(t, tree, reviewMinimum(eff)); r != "" {
			status += " · " + r
		}
		fmt.Fprintf(out, i18n.T("\n#%d %s\n    branch %s · %s · %s\n", "\n#%d %s\n    rama %s · %s · %s\n"), t.ID, session.Truncate(workflow.Title(t.Text), 120), orDetached(t.Branch),
			status, t.UsedAt.Local().Format(time.DateOnly))
	}
	return nil
}

// checkText says what the last check of a task proves about the current code.
func checkText(c *storage.Check, tree string, testsRequired bool) string {
	switch {
	case c == nil:
		return i18n.T("not verified", "sin verificar")
	case c.Valid(tree, testsRequired) && c.Manual:
		return i18n.T("verified by hand: ", "verificada a mano: ") + c.Text
	case c.Valid(tree, testsRequired):
		return i18n.T("verified with ", "verificada con ") + c.Text
	case c.ExitCode != 0:
		return fmt.Sprintf(i18n.T("not verified: %s ended with code %d", "sin verificar: %s terminó con código %d"), c.Text, c.ExitCode)
	case c.Tree == tree:
		return i18n.T("not verified: the policy requires tests", "sin verificar: la política exige pruebas")
	}
	return i18n.T("not verified: the code changed since the last verification", "sin verificar: el código cambió desde la última verificación")
}

const maxEvidence = 500 // bytes of what a person checked

// verify gets evidence about the current code, runs the review its risk needs
// and offers to close the task. It is an error if the tests do not pass.
// correct means that the person wants to resume the task with the findings.
func (w work) verify(ctx context.Context, t storage.Task) (correct bool, err error) {
	d, in, out, s, p, eff, root := w.d, w.in, w.out, w.store, w.project, w.eff, w.root
	var c storage.Check
	if p.TestCommand == "" {
		c, err = manualCheck(ctx, in, out, p, eff, root)
	} else {
		c, err = runTests(ctx, out, p, eff, root)
	}
	if err != nil {
		return false, err
	}
	c.At = d.now()
	c.Head = session.Head(ctx, root)
	if err := s.AddCheck(ctx, p.Scope(), p.ID, t.ID, c); err != nil {
		return false, err
	}
	switch {
	case c.ExitCode != 0:
		fmt.Fprintf(out, i18n.T("\nTask #%d   not verified: the tests ended with code %d\n", "\nTarea #%d   sin verificar: las pruebas terminaron con código %d\n"), t.ID, c.ExitCode)
		return false, errReported
	case c.Tree == "":
		fmt.Fprintf(out, i18n.T("\nTask #%d   not verified: the code changed while the tests were running. If they create files, add them to .gitignore\n",
			"\nTarea #%d   sin verificar: el código cambió mientras se ejecutaban las pruebas. Si ellas crean archivos, añádelos al .gitignore\n"), t.ID)
		return false, errReported
	}
	fmt.Fprintf(out, i18n.T("\nTask #%d   %s\n", "\nTarea #%d   %s\n"), t.ID, checkText(&c, c.Tree, testsRequired(eff)))

	need := review.Needed(t.Profile, reviewMinimum(eff))
	if need != review.None {
		if t.Review == nil || t.Review.Tree != c.Tree || t.Review.Level < need {
			t, err = w.review(ctx, t, "", false)
			if errors.Is(err, errNoReview) {
				fmt.Fprintf(out, i18n.T("Task #%d is still open: without the review it cannot be closed.\n", "La tarea #%d sigue abierta: sin la revisión no se puede cerrar.\n"), t.ID)
				return false, nil
			}
			if err != nil {
				return false, err
			}
		}
		if ready, correct, err := w.resolve(ctx, t); !ready || err != nil {
			return correct, err
		}
	}
	question := i18n.T("Close the task?", "¿Cerrar la tarea?")
	if need == review.Both {
		question = i18n.T("The change is of high risk. Do you approve it and close the task?", "El cambio es de riesgo alto. ¿Lo apruebas y cierras la tarea?")
	}
	if !confirm(in, out, question) {
		w.stillOpen(t)
		return false, nil
	}
	// The code may have changed while the question waited.
	tree, err := workflow.Fingerprint(ctx, root)
	if err != nil {
		return false, err
	}
	if err := s.CloseTask(ctx, p.Scope(), p.ID, t.ID, d.now(), storage.Closing{Tree: tree, TestsRequired: testsRequired(eff),
		ReviewMinimum: reviewMinimum(eff), Approved: need == review.Both}); err != nil {
		return false, err
	}
	fmt.Fprintf(out, i18n.T("Task #%d closed.\n", "Tarea #%d cerrada.\n"), t.ID)
	return false, nil
}

// runTests runs project.test_command as the person who asked for it.
func runTests(ctx context.Context, out io.Writer, p project.Project, eff *policy.Effective, root string) (storage.Check, error) {
	c := storage.Check{Text: p.TestCommand}
	if r, _ := eff.Get("policy.permissions.execute"); r.Value != "allow" && r.Value != "ask" {
		return c, errors.New(i18n.T("the policy does not allow running commands in this project (permissions.execute: deny): the task cannot be verified",
			"la política no permite ejecutar comandos en este proyecto (permissions.execute: deny): no se puede verificar la tarea"))
	}
	args, err := workflow.ParseCommand(p.TestCommand)
	if err != nil {
		return c, fmt.Errorf(i18n.T("%w\n  Correct project.test_command in %s", "%w\n  Corrige project.test_command en %s"), err, p.File)
	}
	before, err := workflow.Fingerprint(ctx, root)
	if err != nil {
		return c, err
	}
	program := args[0]
	if filepath.Base(program) != program && !filepath.IsAbs(program) {
		program = filepath.Join(root, program)
	}
	cmd := exec.CommandContext(ctx, program, args[1:]...)
	cmd.Dir = root
	fmt.Fprintf(out, i18n.T("Running %s\n\n", "Ejecutando %s\n\n"), p.TestCommand)
	started := time.Now()
	c.ExitCode, err = platform.RunInteractive(cmd)
	c.Duration = time.Since(started)
	if err != nil {
		return c, fmt.Errorf(i18n.T("%s could not be run: %w\n  Check project.test_command in %s", "no se pudo ejecutar %s: %w\n  Revisa project.test_command en %s"), p.TestCommand, err, p.File)
	}
	after, err := workflow.Fingerprint(ctx, root)
	if err != nil {
		return c, err
	}
	if after == before {
		c.Tree = after
	}
	return c, nil
}

// manualCheck asks what the person checked, in a project without tests.
func manualCheck(ctx context.Context, in *bufio.Reader, out io.Writer, p project.Project, eff *policy.Effective, root string) (storage.Check, error) {
	c := storage.Check{Manual: true}
	if testsRequired(eff) {
		return c, fmt.Errorf(i18n.T("the policy requires tests (quality.tests_required) and the project does not define them: add project.test_command in %s",
			"la política exige pruebas (quality.tests_required) y el proyecto no las define: añade project.test_command en %s"), p.File)
	}
	fmt.Fprint(out, i18n.T("This project does not define project.test_command. What did you check? (Enter to cancel): ",
		"Este proyecto no define project.test_command. ¿Qué comprobaste? (Enter para cancelar): "))
	line, _ := in.ReadString('\n')
	if c.Text = memory.Clean(line); c.Text == "" {
		return c, errors.New(i18n.T("without evidence, the task stays unverified", "sin evidencia, la tarea queda sin verificar"))
	}
	if memory.HasSecret(c.Text) {
		return c, errors.New(i18n.T("the text seems to contain a secret: it is not saved", "el texto parece contener un secreto: no se guarda"))
	}
	c.Text = session.Truncate(c.Text, maxEvidence)
	var err error
	c.Tree, err = workflow.Fingerprint(ctx, root)
	return c, err
}

func (w work) drop(ctx context.Context, t storage.Task) error {
	d, in, out, s, p := w.d, w.in, w.out, w.store, w.project
	fmt.Fprintf(out, "#%d %s\n", t.ID, session.Truncate(workflow.Title(t.Text), 120))
	if !confirm(in, out, i18n.T("Drop it? It cannot be resumed; its document is not deleted", "¿Descartarla? No se podrá retomar; su documento no se borra")) {
		fmt.Fprintln(out, i18n.T("It was not dropped.", "No se descartó."))
		return nil
	}
	if err := s.DropTask(ctx, p.Scope(), p.ID, t.ID, d.now()); err != nil {
		return err
	}
	fmt.Fprintf(out, i18n.T("Task #%d dropped.\n", "Tarea #%d descartada.\n"), t.ID)
	return nil
}

// endTask shows how a task is left when its session ends and, if ask, offers
// to verify or drop it. Nothing here changes the result of start. It reports
// whether the person wants to resume the task to correct it.
func endTask(ctx context.Context, w work, errOut io.Writer, id int64, ask bool) (correct bool) {
	out, s, p, eff, root := w.out, w.store, w.project, w.eff, w.root
	warn := func(err error) {
		if err != nil && !errors.Is(err, errReported) {
			fmt.Fprintf(errOut, i18n.T("WARNING  %v\n", "AVISO  %v\n"), err)
		}
	}
	t, err := s.Task(ctx, p.Scope(), p.ID, id)
	if err != nil || t.State != storage.TaskOpen { // closed meanwhile in another terminal
		warn(err)
		return false
	}
	if !ask {
		fmt.Fprintf(out, i18n.T("Task #%d   still open (client-ai start --resume %d)\n", "Tarea #%d   sigue abierta (client-ai start --resume %d)\n"), id, id)
		return false
	}
	tree, err := workflow.Fingerprint(ctx, root)
	warn(err)
	with := ""
	if p.TestCommand != "" {
		with = i18n.T(" with `", " con `") + p.TestCommand + "`"
	}
	fmt.Fprintf(out, i18n.T("\nTask #%d   %s\n[v]erify now%s, [d]rop the task, Enter to leave it open: ",
		"\nTarea #%d   %s\n[v]erificar ahora%s, [d]escartar la tarea, Enter para dejarla abierta: "), id, checkText(t.Check, tree, testsRequired(eff)), with)
	line, err := w.in.ReadString('\n')
	if err != nil {
		fmt.Fprintln(out)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "v", "verify", "verificar":
		correct, err = w.verify(ctx, t)
		warn(err)
	case "d", "drop", "descartar":
		warn(w.drop(ctx, t))
	default:
		fmt.Fprintf(out, i18n.T("Task #%d is still open: client-ai start --resume %d\n", "La tarea #%d sigue abierta: client-ai start --resume %d\n"), id, id)
	}
	return correct
}

func openMigrated(ctx context.Context, paths core.Paths) (*storage.Store, error) {
	s, err := storage.Open(paths.Database())
	if err != nil {
		return nil, err
	}
	if err := s.Migrate(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// openTaskOf returns a task of the project that can still be worked on.
func openTaskOf(ctx context.Context, s *storage.Store, p project.Project, id int64) (storage.Task, error) {
	t, err := s.Task(ctx, p.Scope(), p.ID, id)
	switch {
	case errors.Is(err, storage.ErrNoTask):
		return t, fmt.Errorf(i18n.T("%s (%s) has no task #%d; see them with client-ai workflow list",
			"%s (%s) no tiene una tarea #%d; consúltalas con client-ai workflow list"), p.ID, p.Scope(), id)
	case err != nil:
		return t, err
	case t.State == storage.TaskClosed:
		return t, fmt.Errorf(i18n.T("task #%d is already closed; create another one with client-ai start --task",
			"la tarea #%d ya está cerrada; crea otra con client-ai start --task"), id)
	case t.State == storage.TaskDropped:
		return t, fmt.Errorf(i18n.T("task #%d was dropped; create another one with client-ai start --task",
			"la tarea #%d se descartó; crea otra con client-ai start --task"), id)
	}
	return t, nil
}

// prepareDocuments leaves the repository ready for the documents of the tasks
// as the person decided, and asks the first time. ok is false if Claude could
// not write them. The lines are for the start of the session.
func prepareDocuments(ctx context.Context, in io.Reader, out io.Writer, p *project.Project, eff *policy.Effective, root string) (ok bool, lines []string, err error) {
	if r, _ := eff.Get("policy.permissions.write"); r.Value == "deny" {
		return false, nil, nil
	}
	if p.Artifacts == "" {
		answer, err := askArtifacts(in, out)
		if err != nil {
			return false, nil, err
		}
		if err := project.SetArtifacts(p.File, answer); err != nil {
			return false, nil, err
		}
		p.Artifacts = answer
	}
	if p.Artifacts == project.ArtifactsRepository {
		lines = []string{workflow.WorkDir + i18n.T("/, versioned with the repository", "/, versionados con el repositorio")}
		ignored, err := workflow.Ignored(ctx, root)
		if ignored {
			lines = append(lines, i18n.T("WARNING: the repository ignores them, so they will not be versioned; check its .gitignore or change project.artifacts",
				"AVISO: el repositorio los ignora, así que no se versionarán; revisa su .gitignore o cambia project.artifacts"))
		}
		return true, lines, err
	}
	added, err := workflow.Ignore(ctx, root)
	if err != nil {
		return false, nil, err
	}
	line := workflow.WorkDir + i18n.T("/, not versioned", "/ sin versionar")
	if added {
		line += i18n.T("; /.client-ai/ was added to .gitignore", "; se añadió /.client-ai/ al .gitignore")
	}
	lines = []string{line}
	versioned, err := workflow.Versioned(ctx, root)
	if versioned {
		lines = append(lines, i18n.T("WARNING: Git already versions files in .client-ai; to stop it, run git rm -r --cached .client-ai and commit the change",
			"AVISO: Git ya versiona archivos de .client-ai; para que deje de hacerlo, ejecuta git rm -r --cached .client-ai y confirma el cambio"))
	}
	return true, lines, err
}

// askArtifacts has no default answer: without one there is no session.
func askArtifacts(in io.Reader, out io.Writer) (string, error) {
	fmt.Fprint(out, i18n.T(`Claude can save the progress of each task in .client-ai/work/, inside this repository.
Do you want to version those documents with Git?
  [y] yes: they are committed with the code and anyone with access to the repository sees them
  [n] no: they stay on this computer and /.client-ai/ is added to .gitignore
`,
		`Claude puede guardar el avance de cada tarea en .client-ai/work/, dentro de este repositorio.
¿Quieres versionar esos documentos con Git?
  [s] sí: se confirman con el código y los ve quien tenga acceso al repositorio
  [n] no: se quedan en esta computadora y se añade /.client-ai/ al .gitignore
`))
	r := bufio.NewReader(in)
	for {
		fmt.Fprint(out, i18n.T("Answer [y/n]: ", "Respuesta [s/n]: "))
		line, err := r.ReadString('\n')
		if isYes(line) {
			return project.ArtifactsRepository, nil
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "n", "no":
			return project.ArtifactsLocal, nil
		}
		if err != nil {
			fmt.Fprintln(out)
			return "", errors.New(i18n.T("it is still undecided whether the documents of the tasks are versioned",
				"falta decidir si los documentos de las tareas se versionan"))
		}
	}
}

func orDetached(branch string) string {
	if branch == "" {
		return i18n.T("none (detached HEAD)", "ninguna (HEAD separado)")
	}
	return branch
}

func printOpenTasks(ctx context.Context, out, errOut io.Writer, s *storage.Store, p project.Project) {
	l, err := s.OpenTasks(ctx, p.Scope(), p.ID)
	if err != nil {
		fmt.Fprintf(errOut, i18n.T("WARNING  %v\n", "AVISO  %v\n"), err)
	} else if len(l) > 0 {
		fmt.Fprintf(out, i18n.T("Tasks      %s (client-ai workflow list)\n", "Tareas     %s (client-ai workflow list)\n"), count(len(l), "open", "abierta"))
	}
}
