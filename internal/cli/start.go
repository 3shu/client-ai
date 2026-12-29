package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/orchestrator"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/policy"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/security"
	"github.com/3shu/client-ai/internal/session"
	"github.com/3shu/client-ai/internal/skills"
	"github.com/3shu/client-ai/internal/storage"
	"github.com/3shu/client-ai/internal/workflow"
)

func newStartCmd(d Deps) *cobra.Command {
	var o startOptions
	cmd := &cobra.Command{
		Use:   "start",
		Short: i18n.T("Open Claude Code in this repository with its policy", "Abre Claude Code en este repositorio con su política"),
		Long: i18n.T(`Identifies the repository of the current folder, calculates its policy and opens the Claude Code
instance of its scope with that configuration. At the end it saves a summary for the next
session. If something prevents applying the policy, it opens nothing, and it never uses another instance.

With --task the task is the first message of the session and its risk chooses the model. It is recorded
so that it can be resumed with --resume and closed with client-ai workflow verify. While the session
lasts, other processes on this computer can see it: do not include secrets.`,
			`Identifica el repositorio de la carpeta actual, calcula su política y abre la instancia de
Claude Code de su ámbito con esa configuración. Al terminar guarda un resumen para la sesión
siguiente. Si algo impide aplicar la política, no abre nada, y nunca usa otra instancia.

Con --task la tarea es el primer mensaje de la sesión y su riesgo elige el modelo. Queda registrada
para retomarla con --resume y cerrarla con client-ai workflow verify. Mientras dura la sesión, otros
procesos de esta computadora pueden verla: no incluyas secretos.`),
		Example: i18n.T(`  client-ai start
  client-ai start --model haiku
  client-ai start --task "Migrate the sessions table"
  client-ai start --resume 3`,
			`  client-ai start
  client-ai start --model haiku
  client-ai start --task "Migrar la tabla de sesiones"
  client-ai start --resume 3`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			if cmd.Flags().Changed("task") {
				if err := checkTask(o.task); err != nil {
					return err
				}
			}
			if cmd.Flags().Changed("resume") {
				if cmd.Flags().Changed("task") {
					return errors.New(i18n.T("--resume and --task cannot be combined: one resumes a task and the other creates a new one",
						"--resume y --task no se combinan: una retoma una tarea y la otra crea una nueva"))
				}
				if o.resume < 1 {
					return errors.New(i18n.T("--resume needs the number of a task; see it with client-ai workflow list",
						"--resume necesita el número de una tarea; consúltalo con client-ai workflow list"))
				}
			}
			return runStart(ctx, d, cmd.OutOrStdout(), cmd.ErrOrStderr(), o)
		},
	}
	cmd.Flags().StringVar(&o.model, "model", "", i18n.T("preferred model for this session: haiku, sonnet or opus", "modelo preferido para esta sesión: haiku, sonnet u opus"))
	cmd.Flags().StringVar(&o.task, "task", "", i18n.T("task the session begins with; its risk chooses the model, unless you use --model",
		"tarea con la que empieza la sesión; su riesgo elige el modelo, salvo que uses --model"))
	cmd.Flags().Int64Var(&o.resume, "resume", 0, i18n.T("number of the task to resume", "número de la tarea que se retoma"))
	return cmd
}

type startOptions struct {
	model  string
	task   string // a new task
	resume int64  // or the number of one
	shell  bool   // client-ai shows the conversation, not Claude Code
	// accepted are the repository settings the person accepted since client-ai
	// opened; nil does not ask. Claude Code asks by itself, but not with -p.
	accepted *string
}

const maxTask = 8000 // bytes; Windows limits the whole command line to 32 KiB

func checkTask(task string) error {
	switch {
	case strings.TrimSpace(task) == "":
		return errors.New(i18n.T("the task is empty: describe it", "la tarea está vacía: descríbela"))
	case len(task) > maxTask:
		return fmt.Errorf(i18n.T("the task takes up to %d bytes: put the detail in a file of the repository and give its path",
			"la tarea admite hasta %d bytes: guarda el detalle en un archivo del repositorio e indica su ruta"), maxTask)
	case strings.ContainsRune(task, 0):
		return errors.New(i18n.T("the task contains a null character", "la tarea contiene un carácter nulo"))
	case security.LooksLikeSecret("", task):
		return errors.New(i18n.T("the task seems to contain a secret, and other processes could see it: remove it",
			"la tarea parece contener un secreto, y otros procesos podrían verlo: quítalo"))
	}
	return nil
}

// hookState is what the hooks of a session need. It lives next to the
// settings file and is deleted with it.
type hookState struct {
	PID      int           `json:"pid"` // of the client-ai that opened the session
	Project  string        `json:"project"`
	Scope    string        `json:"scope"`
	Root     string        `json:"root"`
	Head     string        `json:"head"` // commit when the session began
	Limits   claude.Limits `json:"limits"`
	Context  string        `json:"context"`
	Language string        `json:"language"` // of the scope
	// InstanceDir is where the transcripts of this session are.
	InstanceDir string              `json:"instance_dir"`
	Subagents   orchestrator.Limits `json:"subagents"`
	Guide       string              `json:"guide"`   // of the flows, and what the session knows of its task
	Task        int64               `json:"task"`    // 0 if it has none
	Opening     string              `json:"opening"` // what precedes the text of a resumed task in the first message
	// Shell says that only client-ai can resume a conversation, always one
	// of this session, which has the context already. With start, /resume can
	// open an old one, which must receive the current policy.
	Shell bool `json:"shell"`
}

func sessionsDir(paths core.Paths) string { return filepath.Join(paths.CacheDir(), "sessions") }

// pluginDir holds the skills of a session. It is deleted with its files.
func pluginDir(paths core.Paths, id string) string {
	return filepath.Join(sessionsDir(paths), id+"-plugin")
}

func hookStateFile(paths core.Paths, id string) (string, error) {
	if err := core.ValidateID(id); err != nil {
		return "", err
	}
	return filepath.Join(sessionsDir(paths), id+"-state.json"), nil
}

// preparedSession is a session ready to open: start and the shell launch Claude
// Code each in its own way, and share the rest.
type preparedSession struct {
	st      *state
	store   *storage.Store
	cleanup func() // closes asker and deletes the private files

	id           string
	project      project.Project
	label        string // of its scope, on the panel
	eff          *policy.Effective
	inst         core.ClaudeInstance
	class        orchestrator.Classification
	task         storage.Task // ID 0 if it has none
	resumed      bool         // the task existed before
	root         string
	branch       string
	model        string
	first        string // message that opens the conversation, or ""
	settingsFile string
	plugin       string // folder with the skills
	state        hookState

	// Only of the shell.
	asker   *claude.Asker
	mcpFile string

	// Only to be shown.
	sandbox        platform.SandboxInfo
	documents      []string
	ownSkills      int // the ones the person added for this scope
	skillProblems  []skills.Problem
	extra, missing []string
	warnings       core.Diagnostics
}

// close stops the permission requests, deletes the private files and releases
// the database.
func (s *preparedSession) close() {
	s.cleanup()
	s.store.Close()
}

func runStart(ctx context.Context, d Deps, out, errOut io.Writer, o startOptions) error {
	if d.In != nil {
		d.In = bufio.NewReader(d.In) // one for all the answers: it reads ahead
	}
	for {
		correct, err := startOnce(ctx, d, out, errOut, o)
		if err != nil || correct == 0 {
			return err
		}
		o = startOptions{model: o.model, resume: correct}
	}
}

// startOnce opens one session. correct is the task to resume because the
// person wants to correct it, or 0.
func startOnce(ctx context.Context, d Deps, out, errOut io.Writer, o startOptions) (correct int64, err error) {
	s, err := prepareSession(ctx, d, out, errOut, o)
	if err != nil {
		return 0, err
	}
	defer s.close()
	s.print(ctx, out, errOut)

	cmd := exec.CommandContext(ctx, s.inst.Executable, claude.Args(s.settingsFile, s.model, s.plugin, claude.Agents(s.eff), s.first)...)
	cmd.Dir, cmd.Env = s.root, claude.InstanceEnv(os.Environ(), s.inst)
	code, runErr := platform.RunInteractive(cmd)
	if runErr != nil {
		code = -1
	}
	if s.finish(ctx, d, out, errOut, code, runErr) {
		correct = s.task.ID
	}
	if runErr != nil {
		return 0, fmt.Errorf(i18n.T("Claude Code could not be run (%s): %w", "no se pudo ejecutar Claude Code (%s): %w"), s.inst.Executable, runErr)
	}
	if code != 0 {
		return 0, exitError{code: code}
	}
	return correct, nil
}

// prepareSession does everything that comes before Claude Code: the policy, the
// instance, the task, the private files and the audit record. It asks what it
// needs through d.In. The caller must close the session; after an error there is
// nothing to close.
func prepareSession(ctx context.Context, d Deps, out, errOut io.Writer, o startOptions) (_ *preparedSession, err error) {
	var class orchestrator.Classification
	if o.task != "" {
		class = orchestrator.Classify(o.task)
	}
	layer, err := modelLayer(o.model, class.Profile)
	if err != nil {
		return nil, err
	}
	st, err := loadState(d)
	if err != nil {
		return nil, err
	}
	stop := func(diags core.Diagnostics) error {
		fmt.Fprint(errOut, diags.Format(st.home))
		fmt.Fprintln(errOut, i18n.T("  The session did not start.", "  La sesión no se inició."))
		return errReported
	}

	cfg, diags := core.LoadConfig(st.paths.ConfigFile())
	if cfg == nil || diags.HasErrors() {
		return nil, stop(diags)
	}
	dir, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf(i18n.T("the current folder could not be read: %w", "no se pudo leer la carpeta actual: %w"), err)
	}
	mismatch := "" // the ID-201 the user accepted
	p, diags, err := identify(ctx, d, st, "", dir, func(x core.Diagnostic) bool {
		if !d.Interactive || !confirmRemote(d.In, out, x) {
			return false
		}
		mismatch = x.Msg
		return true
	})
	if err != nil {
		return nil, err
	}
	if diags.HasErrors() {
		return nil, stop(diags)
	}
	var store *storage.Store
	cleanup := func() {}
	defer func() {
		if err != nil {
			cleanup()
			if store != nil {
				store.Close()
			}
		}
	}()
	var current storage.Task // the one of the session, if it has one
	noTerminal := errors.New(i18n.T("start needs an interactive terminal", "start necesita una terminal interactiva"))
	if o.resume != 0 {
		if !d.Interactive {
			return nil, noTerminal
		}
		if store, err = openMigrated(ctx, st.paths); err != nil {
			return nil, err
		}
		if current, err = openTaskOf(ctx, store, p, o.resume); err != nil {
			return nil, err
		}
		class.Profile = current.Profile
		if layer, err = modelLayer(o.model, class.Profile); err != nil {
			return nil, err
		}
	}
	eff, warnings, err := resolvePolicy(d, st, p, layer)
	if err != nil {
		return nil, err
	}
	if eff == nil {
		return nil, stop(warnings)
	}
	if !d.Interactive {
		return nil, noTerminal
	}
	root, err := d.git().TopLevel(ctx, dir)
	if err != nil {
		return nil, err
	}
	// A linked worktree also reads the settings of its main repository.
	repo, diags := claude.ReadRepo([]string{root, p.Path}, eff)
	if diags.HasErrors() {
		return nil, stop(diags)
	}
	warnings = append(warnings, diags...)
	repoDiags := diags

	extra, missing, diags := extraDirs(st, cfg, eff, root)
	if diags.HasErrors() {
		return nil, stop(diags)
	}

	inst, others, err := pickInstance(ctx, d, st, cfg, p.Scope())
	if err != nil {
		return nil, err
	}
	program, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf(i18n.T("client-ai could not be located for the hooks: %w", "no se pudo localizar client-ai para los hooks: %w"), err)
	}

	// Last, so that nobody answers for a session that will not open.
	if o.accepted != nil {
		if err := acceptRepo(d.In, out, st, repoDiags, o.accepted); err != nil {
			return nil, err
		}
	}
	documents, documentLines := false, []string(nil)
	if o.task != "" || current.Document != "" {
		if documents, documentLines, err = prepareDocuments(ctx, d.In, out, &p, eff, root); err != nil {
			return nil, fmt.Errorf(i18n.T("%w\n  The session did not start", "%w\n  La sesión no se inició"), err)
		}
	}
	if store == nil {
		if store, err = openMigrated(ctx, st.paths); err != nil {
			return nil, err
		}
	}

	sandbox := d.sandbox()
	started := d.now()
	cleanLeftovers(ctx, st.paths, store, started)
	branch := session.Branch(ctx, root)
	if o.task != "" {
		if current, err = store.CreateTask(ctx, p.Scope(), p.ID, o.task, class.Profile, branch, session.Head(ctx, root), started, func(taken func(string) bool) string {
			if !documents {
				return ""
			}
			return workflow.Document(started.Local(), o.task, func(path string) bool {
				_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(path)))
				return err == nil || taken(path)
			})
		}); err != nil {
			return nil, err
		}
	}
	steps, _ := eff.Get("policy.workflow.required_steps")
	guide, opening, first := workflow.Guide(steps.Value.([]string), documents), "", o.task
	if current.ID != 0 {
		guide += workflow.Context(current.ID, current.Text, current.Document)
	}
	if o.resume != 0 {
		opening = pendingFindings(current.Review) + workflow.Resume(current.ID, current.Document)
		first = opening + current.Text
	}
	id := session.NewID(started)
	pref, _ := eff.Get("preferences.model")
	language, _ := eff.Get("preferences.language")
	chosen := pref.Value.(string)
	settings := claude.Translate(claude.Session{ID: id, Policy: eff, Sandbox: sandbox.Available, Root: root,
		ClientDir: st.paths.Root, OtherScopes: append(others, otherProjects(st, p, root)...), ExtraDirs: extra, HooksDir: workflow.HooksDir(ctx, root), HookProgram: program, Repo: repo})
	state := hookState{Project: p.ID, Scope: p.Scope(), Root: root, Head: session.Head(ctx, root),
		Limits: claude.LimitsOf(eff, repo), Context: policyContext(p, eff), Language: language.Value.(string),
		InstanceDir: instanceDir(st, inst), Subagents: claude.OrchestratorLimits(eff),
		Guide: guide, Task: current.ID, Opening: opening, Shell: o.shell}

	own, problems := skills.OfScope(filepath.Join(st.paths.SkillsDir(), p.Scope()))

	var asker *claude.Asker
	var mcp any
	if o.shell {
		if asker, err = claude.NewAsker(); err != nil {
			return nil, err
		}
		cleanup = asker.Close
		mcp = asker.Config()
		settings.AvoidProxy(os.Getenv)
	}
	settingsFile, mcpFile, remove, err := writeSession(st.paths, id, settings, state, mcp, append(skills.Catalog(), own...))
	if err != nil {
		return nil, err
	}
	cleanup = func() {
		if asker != nil {
			asker.Close()
		}
		remove()
	}

	// Without its audit record a session does not start.
	if err := store.BeginSession(ctx, storage.Session{ID: id, Project: p.ID, Scope: p.Scope(), Instance: inst.Name, Model: chosen,
		PolicyHash: eff.Hash, Profile: class.Profile, StartedAt: started, Task: current.ID}, auditStart(eff, inst, chosen, sandbox, extra, warnings, mismatch)...); err != nil {
		return nil, err
	}
	return &preparedSession{st: st, store: store, cleanup: cleanup, id: id, project: p, label: scopeLabel(p.Scope(), p.Label), eff: eff, inst: inst, class: class,
		task: current, resumed: o.resume != 0, root: root, branch: branch, model: chosen, first: first, settingsFile: settingsFile, plugin: pluginDir(st.paths, id), ownSkills: len(own), skillProblems: problems,
		state: state, asker: asker, mcpFile: mcpFile, sandbox: sandbox, documents: documentLines, extra: extra, missing: missing, warnings: warnings}, nil
}

// print shows what the session opens with.
func (s *preparedSession) print(ctx context.Context, out, errOut io.Writer) {
	taskLine := ""
	if s.task.ID != 0 {
		taskLine = fmt.Sprintf(i18n.T("#%d; risk %s; %s", "#%d; riesgo %s; %s"), s.task.ID, s.class.Label(), s.state.Subagents.BudgetText(s.class.Profile))
	}
	printStart(out, s.st, s.project, s.eff, s.inst, s.model, s.sandbox, taskLine, s.state)
	if names := claude.HeldCredentials(os.Environ()); len(names) > 0 {
		fmt.Fprintf(out, i18n.T("Env        not passed to Claude Code: %s\n", "Entorno    no se pasa a Claude Code: %s\n"), strings.Join(names, ", "))
	}
	for _, l := range s.documents {
		fmt.Fprintf(out, i18n.T("Documents  %s\n", "Documentos %s\n"), l)
	}
	if s.resumed && s.branch != s.task.Branch {
		fmt.Fprintf(out, i18n.T("Branch     it is now %s and the last session of the task used %s; client-ai does not change branches\n",
			"Rama       ahora es %s y la última sesión de la tarea usó %s; client-ai no cambia de rama\n"), orDetached(s.branch), orDetached(s.task.Branch))
	}
	if s.task.ID == 0 {
		printOpenTasks(ctx, out, errOut, s.store, s.project)
	}
	printMemory(ctx, out, errOut, s.store, s.project)
	if s.ownSkills > 0 {
		fmt.Fprintf(out, i18n.T("Skills     %d of this scope, besides the ones of client-ai\n", "Skills     %d de este ámbito, además de las de client-ai\n"), s.ownSkills)
	}
	for _, x := range s.skillProblems {
		fmt.Fprintf(out, i18n.T("Skills     WARNING: %s: %v\n", "Skills     AVISO: %s: %v\n"), s.st.display(x.Path), x.Err)
	}
	for _, dir := range s.extra {
		fmt.Fprintf(out, i18n.T("Folder     %s (open to commands)\n", "Carpeta    %s (abierta a los comandos)\n"), s.st.display(dir))
	}
	for _, dir := range s.missing {
		fmt.Fprintf(out, i18n.T("Folder     %s does not exist and is not opened\n", "Carpeta    %s no existe y no se abre\n"), dir)
	}
	if len(s.warnings) > 0 {
		fmt.Fprintf(out, "\n%s\n", s.warnings.Format(s.st.home))
	}
}

// finish records how Claude Code ended and offers to verify the task. runErr is
// set if it could not run. Nothing here changes the result of the session. It
// reports whether the person wants to resume the task to correct it.
func (s *preparedSession) finish(ctx context.Context, d Deps, out, errOut io.Writer, code int, runErr error) (correct bool) {
	if err := s.store.EndSession(ctx, s.id, d.now(), code); err != nil {
		fmt.Fprintf(errOut, i18n.T("WARNING  %v\n", "AVISO  %v\n"), err)
	}
	if summary, err := s.store.Agents(ctx, s.id); err != nil {
		fmt.Fprintf(errOut, i18n.T("WARNING  %v\n", "AVISO  %v\n"), err)
	} else if runErr == nil {
		fmt.Fprintln(out, agentsLine(summary))
		printMemory(ctx, out, errOut, s.store, s.project)
	}
	if s.task.ID != 0 {
		if err := s.store.LeaveTask(ctx, s.project.Scope(), s.project.ID, s.task.ID, session.Branch(ctx, s.root), d.now()); err != nil {
			fmt.Fprintf(errOut, i18n.T("WARNING  %v\n", "AVISO  %v\n"), err)
		}
		w := s.work(d, out)
		w.in = bufio.NewReader(d.In) // the same one if it already is a bufio.Reader
		correct = endTask(ctx, w, errOut, s.task.ID, runErr == nil && code == 0)
	}
	return correct
}

func (s *preparedSession) work(d Deps, out io.Writer) work {
	return work{d: d, out: out, st: s.st, store: s.store, project: s.project, eff: s.eff, root: s.root}
}

// modelLayer is the task layer: --model, or else the model for the profile of
// --task, is a preference, so the policy adjusts it like any other.
func modelLayer(model string, p orchestrator.Profile) (*policy.Values, error) {
	source := "--model"
	if model == "" {
		model, source = p.MainModel(), "--task"
	}
	if model == "" {
		return nil, nil
	}
	k, _ := policy.Lookup(policy.BlockPreferences, "model")
	if !slices.Contains(k.Values, model) {
		return nil, fmt.Errorf(i18n.T("--model %s is not valid: use %s", "--model %s no es válido: usa %s"), model, strings.Join(k.Values, ", "))
	}
	v := policy.NewValues(policy.LayerTask)
	v.Items["preferences.model"] = policy.Value{Layer: policy.LayerTask, Data: model, File: source}
	return v, nil
}

// confirmRemote asks about an ID-201. The answer is good for one session.
func confirmRemote(in io.Reader, out io.Writer, x core.Diagnostic) bool {
	if in == nil {
		return false
	}
	return confirm(bufio.NewReader(in), out, x.Msg+i18n.T("\nIs it the same project? \"Yes\" is only good for this session and does not change the registry",
		"\n¿Es el mismo proyecto? El «sí» vale solo para esta sesión y no cambia el registro"))
}

// pickInstance returns the instance of the scope once it is known to work,
// and the configuration directories of the others. There is no fallback.
func pickInstance(ctx context.Context, d Deps, st *state, cfg *core.Config, scope string) (core.ClaudeInstance, []string, error) {
	fail := func(detail, hint string) (core.ClaudeInstance, []string, error) {
		return core.ClaudeInstance{}, nil, fmt.Errorf(i18n.T("scope %s: %s\n  %s\n  The session did not start", "ámbito %s: %s\n  %s\n  La sesión no se inició"), scope, detail, hint)
	}
	inst, ok := cfg.InstanceFor(scope)
	if !ok {
		return fail(i18n.T("it has no Claude Code instance in config.yaml", "no tiene una instancia de Claude Code en config.yaml"), i18n.T("Register it in claude.instances and claude.scopes. It is not replaced by another one.",
			"Regístrala en claude.instances y claude.scopes. No se sustituye por otra."))
	}
	var c check
	if checkInstance(ctx, d, st, inst, &c); c.status != statusOK {
		return fail(i18n.T("instance ", "instancia ")+inst.Name+": "+c.detail, c.hint)
	}
	vctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	v, err := d.prober().Version(vctx, inst)
	if err != nil {
		return fail(i18n.T("instance ", "instancia ")+inst.Name+": "+err.Error(), i18n.T("Check that this Claude Code instance works.", "Comprueba que esa instancia de Claude Code funciona."))
	}
	if v.Less(claude.MinVersion) {
		return fail(fmt.Sprintf(i18n.T("instance %s: Claude Code %s is older than the minimum, %s", "instancia %s: Claude Code %s es anterior a la mínima, %s"), inst.Name, v, claude.MinVersion), i18n.T("Update it with claude update.", "Actualízala con claude update."))
	}
	var others []string
	for name, o := range cfg.Instances {
		if name != inst.Name {
			others = append(others, instanceDir(st, o))
		}
	}
	slices.Sort(others)
	return inst, others, nil
}

// otherProjects returns the repositories of the other scopes. The sandbox lets
// commands read whatever is not denied. One that contains this repository stays
// open: closing it would close this one too.
//
// ponytail: only what is registered; a linked worktree elsewhere or a
// repository without registering can still be read by a command.
func otherProjects(st *state, p project.Project, root string) (dirs []string) {
	for _, o := range st.registry.List() {
		if o.Scope() != p.Scope() && !within(root, o.Path) && !within(p.Path, o.Path) {
			dirs = append(dirs, o.Path)
		}
	}
	return dirs
}

// extraDirs resolves policy.workspace.additional_directories on this
// computer. A folder that would open a repository, client-ai, an instance or
// a credential is an error. One that does not exist is left out: a cache may
// not have been created yet, and its links could not be checked.
func extraDirs(st *state, cfg *core.Config, eff *policy.Effective, root string) (dirs, missing []string, diags core.Diagnostics) {
	closed := map[string]string{st.paths.Root: i18n.T("the client-ai folder", "la carpeta de client-ai"), root: i18n.T("this repository", "este repositorio"), st.home: i18n.T("the whole home folder", "toda la carpeta personal")}
	for name, inst := range cfg.Instances {
		closed[instanceDir(st, inst)] = i18n.T("instance ", "la instancia ") + name
	}
	for _, p := range st.registry.List() {
		closed[p.Path] = i18n.T("project ", "el proyecto ") + p.ID
	}
	r, _ := eff.Get("policy.workspace.additional_directories")
	for _, value := range r.Value.([]string) {
		dir, err := project.ExpandPath(value)
		if err != nil {
			dir = value
		}
		why := ""
		if err != nil {
			why = i18n.T("the path cannot be read: ", "no se puede leer la ruta: ") + err.Error()
		} else if info, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, value)
			continue
		} else if err != nil || !info.IsDir() {
			why = i18n.T("it is not an accessible folder", "no es una carpeta accesible")
		}
		for c, what := range closed {
			// The home folder contains the caches; the rest must not touch.
			if within(c, dir) || (c != st.home && within(dir, c)) {
				why = i18n.T("it overlaps ", "coincide con ") + what
			}
		}
		for _, c := range claude.SecretPaths(st.home) {
			if within(dir, c) {
				why = i18n.T("it stores credentials", "guarda credenciales")
			}
		}
		if why != "" {
			file := ""
			if len(r.Origins) > 0 {
				file = r.Origins[0].File
			}
			diags = append(diags, core.Diagnostic{Code: core.CodeInvalidValue, File: file,
				Msg: i18n.T(value+" cannot be opened to commands: "+why+".", "No se puede abrir "+value+" a los comandos: "+why+"."),
				Hint: i18n.T("Correct policy.workspace.additional_directories; give only the cache that is needed, for example ~/go/pkg/mod.",
					"Corrige policy.workspace.additional_directories; indica solo la caché que haga falta, por ejemplo ~/go/pkg/mod.")})
			continue
		}
		dirs = append(dirs, platform.CanonicalPath(dir))
	}
	return dirs, missing, diags
}

// within reports whether p is dir or is inside it, links resolved.
func within(p, dir string) bool {
	p, dir = platform.PathKey(p), platform.PathKey(dir)
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// cleanLeftovers deletes the private files of the sessions whose client-ai
// died without closing them, and closes their records. If another program has
// taken the process number they stay until a later start.
func cleanLeftovers(ctx context.Context, paths core.Paths, store *storage.Store, now time.Time) {
	files, _ := filepath.Glob(filepath.Join(sessionsDir(paths), "*-state.json"))
	for _, file := range files {
		data, err := os.ReadFile(file)
		var state hookState
		if err != nil || json.Unmarshal(data, &state) != nil || state.PID == 0 || platform.ProcessAlive(state.PID) {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(file), "-state.json")
		// It fails if the session was already closed or never recorded. The
		// files hold a token, so they go in any case.
		_ = store.EndSession(ctx, id, now, -1)
		os.RemoveAll(pluginDir(paths, id))
		for _, suffix := range []string{".json", "-mcp.json", "-state.json"} { // the state last: it is what finds the rest
			os.Remove(filepath.Join(sessionsDir(paths), id+suffix))
		}
	}
}

// writeSession writes the private files of a session: the settings, the state
// of its hooks and, if mcp is not nil, the MCP configuration. cleanup deletes
// them.
func writeSession(paths core.Paths, id string, settings claude.Settings, state hookState, mcp any, list []skills.Skill) (settingsFile, mcpFile string, cleanup func(), err error) {
	dir := sessionsDir(paths)
	if err := platform.MkdirPrivate(dir); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", "", nil, fmt.Errorf(i18n.T("%s could not be created: %w", "no se pudo crear %s: %w"), dir, err)
	}
	stateFile, err := hookStateFile(paths, id)
	if err != nil {
		return "", "", nil, err
	}
	state.PID = os.Getpid()
	settingsFile = filepath.Join(dir, id+".json")
	files := map[string]any{settingsFile: settings, stateFile: state}
	if mcp != nil {
		mcpFile = filepath.Join(dir, id+"-mcp.json")
		files[mcpFile] = mcp
	}
	cleanup = func() {
		for file := range files {
			os.Remove(file)
		}
		if len(list) > 0 {
			os.RemoveAll(pluginDir(paths, id))
		}
	}
	for file, v := range files {
		data, err := json.MarshalIndent(v, "", "  ")
		created := false
		if err == nil {
			created, err = core.CreateFile(file, data)
		}
		if err == nil && !created {
			err = fmt.Errorf(i18n.T("%s already exists", "%s ya existe"), file)
		}
		if err != nil {
			cleanup()
			return "", "", nil, err
		}
	}
	if len(list) > 0 {
		if err := skills.WritePlugin(pluginDir(paths, id), list); err != nil {
			cleanup()
			return "", "", nil, err
		}
	}
	return settingsFile, mcpFile, cleanup, nil
}

func auditStart(eff *policy.Effective, inst core.ClaudeInstance, model string, sandbox platform.SandboxInfo, extra []string, warnings core.Diagnostics, mismatch string) []storage.Event {
	type warning struct {
		Code string `json:"code"`
		File string `json:"file"`
		Msg  string `json:"msg"`
	}
	list := []warning{}
	for _, w := range warnings {
		list = append(list, warning{w.Code, w.File, security.Redact(w.Msg)})
	}
	events := []storage.Event{{Kind: storage.AuditSessionStart, Detail: map[string]any{
		"policy_hash": eff.Hash, "instance": inst.Name, "model": model, "sandbox": sandbox.Available, "additional_directories": append([]string{}, extra...), "warnings": list}}}
	if mismatch != "" {
		events = append(events, storage.Event{Kind: storage.AuditRemoteConfirmed,
			Detail: map[string]string{"code": core.CodeRemoteMismatch, "msg": security.Redact(mismatch)}})
	}
	return events
}

func printStart(out io.Writer, st *state, p project.Project, eff *policy.Effective, inst core.ClaudeInstance, model string, sandbox platform.SandboxInfo, task string, state hookState) {
	summary := i18n.T("there is no previous session", "no hay sesión anterior")
	// A problem with the memory never stops a session.
	if s, err := lastSummary(st.paths, p.Scope(), p.ID, state.Task, state.Opening != ""); err != nil {
		summary = i18n.T("not loaded: ", "no se carga: ") + err.Error()
	} else if s != "" {
		summary = i18n.T("the one of the previous session is loaded", "se carga el de la sesión anterior")
		if state.Opening != "" {
			summary = i18n.T("the one of the last session of the task is loaded", "se carga el de la última sesión de la tarea")
		}
	}
	fmt.Fprintf(out, i18n.T("Project    %s (%s)\nInstance   %s\n", "Proyecto   %s (%s)\nInstancia  %s\n"), p.ID, p.Scope(), inst.Name)
	if task != "" {
		fmt.Fprintf(out, i18n.T("Task       %s\n", "Tarea      %s\n"), task)
	}
	fmt.Fprintf(out, i18n.T("Model      %s\nPolicy     %s… (detail: client-ai config show)\nSummary    %s\n",
		"Modelo     %s\nPolítica   %s… (detalle: client-ai config show)\nResumen    %s\n"), model, eff.Hash[:6], summary)
	if !sandbox.Available {
		fmt.Fprintln(out, i18n.T("Sandbox    not available: each command will ask for approval", "Sandbox    no disponible: cada comando pedirá aprobación"))
	}
	if r, _ := eff.Get("policy.mcp.allowed_servers"); len(r.Value.([]string)) > 0 {
		fmt.Fprintf(out, i18n.T("MCP        none: the policy allows %s, but client-ai does not load servers yet\n",
			"MCP        ninguno: la política permite %s, pero client-ai todavía no carga servidores\n"), policy.Show(r.Value))
	}
}

// policyContext tells Claude the rules of the session. It informs; what
// enforces them are the settings and the hooks. The language goes first because
// a long policy is cut.
func policyContext(p project.Project, eff *policy.Effective) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Session prepared by client-ai. Project %s, scope %s.\n\n%s\n\nEffective policy (Claude Code enforces it; do not try to get around it):\n", p.ID, p.Scope(), claude.LanguageRule(eff))
	block := policy.BlockPolicy
	for _, r := range eff.Items {
		if r.Key.Block != block && r.Key.Block == policy.BlockConventions {
			b.WriteString("\nConventions:\n")
		}
		block = r.Key.Block
		switch {
		case block == policy.BlockPolicy, block == policy.BlockConventions:
			fmt.Fprintf(&b, "- %s: %s\n", r.Key.Path, policy.Plain(r.Value))
		case r.Key.Path == "output_format":
			fmt.Fprintf(&b, "- %s: %s\n", r.Key.Path, policy.Plain(r.Value))
		}
	}
	b.WriteString("\nFixed rules:\n")
	for _, r := range eff.Rules {
		fmt.Fprintf(&b, "- %s\n", r.En)
	}
	return b.String()
}
