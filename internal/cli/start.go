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

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/orchestrator"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/policy"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/security"
	"github.com/3shu/client-ai/internal/session"
	"github.com/3shu/client-ai/internal/storage"
)

func newStartCmd(d Deps) *cobra.Command {
	var model, task string
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Abre Claude Code en este repositorio con su política",
		Long: `Identifica el repositorio de la carpeta actual, calcula su política y abre la instancia de
Claude Code de su ámbito con esa configuración. Al terminar guarda un resumen para la sesión
siguiente. Si algo impide aplicar la política, no abre nada, y nunca usa otra instancia.

Con --task la tarea es el primer mensaje de la sesión y su riesgo elige el modelo. Mientras dura
la sesión, otros procesos de esta computadora pueden verla: no incluyas secretos.`,
		Example: `  client-ai start
  client-ai start --model haiku
  client-ai start --task "Migrar la tabla de sesiones"`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			if cmd.Flags().Changed("task") {
				if err := checkTask(task); err != nil {
					return err
				}
			}
			return runStart(ctx, d, cmd.OutOrStdout(), cmd.ErrOrStderr(), model, task)
		},
	}
	cmd.Flags().StringVar(&model, "model", "", "modelo preferido para esta sesión: haiku, sonnet u opus")
	cmd.Flags().StringVar(&task, "task", "", "tarea con la que empieza la sesión; su riesgo elige el modelo, salvo que uses --model")
	return cmd
}

const maxTask = 8000 // bytes; Windows limits the whole command line to 32 KiB

func checkTask(task string) error {
	switch {
	case strings.TrimSpace(task) == "":
		return errors.New("--task está vacía: describe la tarea o quita la opción")
	case len(task) > maxTask:
		return fmt.Errorf("--task admite hasta %d bytes: guarda el detalle en un archivo del repositorio e indica su ruta", maxTask)
	case strings.ContainsRune(task, 0):
		return errors.New("--task contiene un carácter nulo")
	case security.LooksLikeSecret("", task):
		return errors.New("--task parece contener un secreto, y otros procesos podrían verlo: quítalo de la tarea")
	}
	return nil
}

// hookState is what the hooks of a session need. It lives next to the
// settings file and is deleted with it.
type hookState struct {
	Project string        `json:"project"`
	Scope   string        `json:"scope"`
	Root    string        `json:"root"`
	Head    string        `json:"head"` // commit when the session began
	Limits  claude.Limits `json:"limits"`
	Context string        `json:"context"`
	// InstanceDir is where the transcripts of this session are.
	InstanceDir string              `json:"instance_dir"`
	Subagents   orchestrator.Limits `json:"subagents"`
}

func sessionsDir(paths core.Paths) string { return filepath.Join(paths.CacheDir(), "sessions") }

func hookStateFile(paths core.Paths, id string) (string, error) {
	if err := core.ValidateID(id); err != nil {
		return "", err
	}
	return filepath.Join(sessionsDir(paths), id+"-state.json"), nil
}

func runStart(ctx context.Context, d Deps, out, errOut io.Writer, model, task string) error {
	var class orchestrator.Classification
	if task != "" {
		class = orchestrator.Classify(task)
	}
	layer, err := modelLayer(model, class.Profile)
	if err != nil {
		return err
	}
	st, err := loadState(d)
	if err != nil {
		return err
	}
	stop := func(diags core.Diagnostics) error {
		fmt.Fprint(errOut, diags.Format(st.home))
		fmt.Fprintln(errOut, "  La sesión no se inició.")
		return errReported
	}

	cfg, diags := core.LoadConfig(st.paths.ConfigFile())
	if cfg == nil || diags.HasErrors() {
		return stop(diags)
	}
	dir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("no se pudo leer la carpeta actual: %w", err)
	}
	mismatch := "" // the ID-201 the user accepted
	p, eff, warnings, err := loadEffective(ctx, d, st, "", dir, layer, func(x core.Diagnostic) bool {
		if !d.Interactive || !confirmRemote(d.In, out, x) {
			return false
		}
		mismatch = x.Msg
		return true
	})
	if err != nil {
		return err
	}
	if eff == nil {
		return stop(warnings)
	}
	if !d.Interactive {
		return errors.New("start necesita una terminal interactiva")
	}
	root, err := d.git().TopLevel(ctx, dir)
	if err != nil {
		return err
	}
	// A linked worktree also reads the settings of its main repository.
	repo, diags := claude.ReadRepo([]string{root, p.Path}, eff)
	if diags.HasErrors() {
		return stop(diags)
	}
	warnings = append(warnings, diags...)

	extra, missing, diags := extraDirs(st, cfg, eff, root)
	if diags.HasErrors() {
		return stop(diags)
	}

	inst, others, err := pickInstance(ctx, d, st, cfg, p.Scope())
	if err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return fmt.Errorf("no se pudo localizar client-ai para los hooks: %w", err)
	}

	sandbox := d.sandbox()
	started := d.now()
	id := session.NewID(started)
	pref, _ := eff.Get("preferences.model")
	chosen := pref.Value.(string)
	settings := claude.Translate(claude.Session{ID: id, Policy: eff, Sandbox: sandbox.Available, Root: root,
		ClientDir: st.paths.Root, OtherInstances: others, ExtraDirs: extra, HookProgram: program, Repo: repo})
	state := hookState{Project: p.ID, Scope: p.Scope(), Root: root, Head: session.Head(ctx, root),
		Limits: claude.LimitsOf(eff, repo), Context: policyContext(p, eff),
		InstanceDir: instanceDir(st, inst), Subagents: claude.OrchestratorLimits(eff)}

	settingsFile, cleanup, err := writeSession(st.paths, id, settings, state)
	if err != nil {
		return err
	}
	defer cleanup()

	store, err := storage.Open(st.paths.Database())
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		return err
	}
	// Without its audit record a session does not start.
	if err := store.BeginSession(ctx, storage.Session{ID: id, Project: p.ID, Scope: p.Scope(), Instance: inst.Name, Model: chosen,
		PolicyHash: eff.Hash, Profile: class.Profile, StartedAt: started}, auditStart(eff, inst, chosen, sandbox, extra, warnings, mismatch)...); err != nil {
		return err
	}

	taskLine := ""
	if task != "" {
		taskLine = "riesgo " + class.String() + "; " + state.Subagents.BudgetText(class.Profile)
	}
	printStart(out, st, p, eff, inst, chosen, sandbox, taskLine)
	printMemory(ctx, out, errOut, store, p)
	for _, dir := range extra {
		fmt.Fprintf(out, "Carpeta    %s (abierta a los comandos)\n", st.display(dir))
	}
	for _, dir := range missing {
		fmt.Fprintf(out, "Carpeta    %s no existe y no se abre\n", dir)
	}
	if len(warnings) > 0 {
		fmt.Fprintf(out, "\n%s\n", warnings.Format(st.home))
	}

	cmd := exec.CommandContext(ctx, inst.Executable, claude.Args(settingsFile, chosen, claude.Agents(eff), task)...)
	cmd.Dir, cmd.Env = root, claude.InstanceEnv(os.Environ(), inst)
	code, runErr := platform.RunInteractive(cmd)
	if runErr != nil {
		code = -1
	}
	if err := store.EndSession(ctx, id, d.now(), code); err != nil {
		fmt.Fprintf(errOut, "AVISO  %v\n", err)
	}
	if summary, err := store.Agents(ctx, id); err != nil {
		fmt.Fprintf(errOut, "AVISO  %v\n", err)
	} else if runErr == nil {
		fmt.Fprintln(out, agentsLine(summary))
		printMemory(ctx, out, errOut, store, p)
	}
	if runErr != nil {
		return fmt.Errorf("no se pudo ejecutar Claude Code (%s): %w", inst.Executable, runErr)
	}
	if code != 0 {
		return exitError{code: code}
	}
	return nil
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
		return nil, fmt.Errorf("--model %s no es válido: usa %s", model, strings.Join(k.Values, ", "))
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
	fmt.Fprintf(out, "%s\n¿Es el mismo proyecto? El «sí» vale solo para esta sesión y no cambia el registro [s/N]: ", x.Msg)
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "s", "si", "sí":
		return true
	}
	return false
}

// pickInstance returns the instance of the scope once it is known to work,
// and the configuration directories of the others. There is no fallback.
func pickInstance(ctx context.Context, d Deps, st *state, cfg *core.Config, scope string) (core.ClaudeInstance, []string, error) {
	fail := func(detail, hint string) (core.ClaudeInstance, []string, error) {
		return core.ClaudeInstance{}, nil, fmt.Errorf("ámbito %s: %s\n  %s\n  La sesión no se inició", scope, detail, hint)
	}
	inst, ok := cfg.InstanceFor(scope)
	if !ok {
		return fail("no tiene una instancia de Claude Code en config.yaml", "Regístrala en claude.instances y claude.scopes. No se sustituye por otra.")
	}
	var c check
	if checkInstance(ctx, d, st, inst, &c); c.status != statusOK {
		return fail("instancia "+inst.Name+": "+c.detail, c.hint)
	}
	vctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	v, err := d.prober().Version(vctx, inst)
	if err != nil {
		return fail("instancia "+inst.Name+": "+err.Error(), "Comprueba que esa instancia de Claude Code funciona.")
	}
	if v.Less(claude.MinVersion) {
		return fail(fmt.Sprintf("instancia %s: Claude Code %s es anterior a la mínima, %s", inst.Name, v, claude.MinVersion), "Actualízala con claude update.")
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

// extraDirs resolves policy.workspace.additional_directories on this
// computer. A folder that would open a repository, client-ai, an instance or
// a credential is an error. One that does not exist is left out: a cache may
// not have been created yet, and its links could not be checked.
func extraDirs(st *state, cfg *core.Config, eff *policy.Effective, root string) (dirs, missing []string, diags core.Diagnostics) {
	closed := map[string]string{st.paths.Root: "la carpeta de client-ai", root: "este repositorio", st.home: "toda la carpeta personal"}
	for name, inst := range cfg.Instances {
		closed[instanceDir(st, inst)] = "la instancia " + name
	}
	for _, p := range st.registry.List() {
		closed[p.Path] = "el proyecto " + p.ID
	}
	r, _ := eff.Get("policy.workspace.additional_directories")
	for _, value := range r.Value.([]string) {
		dir, err := project.ExpandPath(value)
		if err != nil {
			dir = value
		}
		why := ""
		if err != nil {
			why = "no se puede leer la ruta: " + err.Error()
		} else if info, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, value)
			continue
		} else if err != nil || !info.IsDir() {
			why = "no es una carpeta accesible"
		}
		for c, what := range closed {
			// The home folder contains the caches; the rest must not touch.
			if within(c, dir) || (c != st.home && within(dir, c)) {
				why = "coincide con " + what
			}
		}
		for _, c := range claude.SecretPaths(st.home) {
			if within(dir, c) {
				why = "guarda credenciales"
			}
		}
		if why != "" {
			file := ""
			if len(r.Origins) > 0 {
				file = r.Origins[0].File
			}
			diags = append(diags, core.Diagnostic{Code: core.CodeInvalidValue, File: file,
				Msg:  "No se puede abrir " + value + " a los comandos: " + why + ".",
				Hint: "Corrige policy.workspace.additional_directories; indica solo la caché que haga falta, por ejemplo ~/go/pkg/mod."})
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

// writeSession writes the two private files of a session. cleanup deletes
// them.
func writeSession(paths core.Paths, id string, settings claude.Settings, state hookState) (string, func(), error) {
	dir := sessionsDir(paths)
	if err := platform.MkdirPrivate(dir); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", nil, fmt.Errorf("no se pudo crear %s: %w", dir, err)
	}
	stateFile, err := hookStateFile(paths, id)
	if err != nil {
		return "", nil, err
	}
	settingsFile := filepath.Join(dir, id+".json")
	cleanup := func() {
		os.Remove(settingsFile)
		os.Remove(stateFile)
	}
	for file, v := range map[string]any{settingsFile: settings, stateFile: state} {
		data, err := json.MarshalIndent(v, "", "  ")
		created := false
		if err == nil {
			created, err = core.CreateFile(file, data)
		}
		if err == nil && !created {
			err = fmt.Errorf("%s ya existe", file)
		}
		if err != nil {
			cleanup()
			return "", nil, err
		}
	}
	return settingsFile, cleanup, nil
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

func printStart(out io.Writer, st *state, p project.Project, eff *policy.Effective, inst core.ClaudeInstance, model string, sandbox platform.SandboxInfo, task string) {
	summary := "no hay sesión anterior"
	// A problem with the memory never stops a session.
	if s, err := session.Load(st.paths, p.Scope(), p.ID); err != nil {
		summary = "no se carga: " + err.Error()
	} else if s != "" {
		summary = "se carga el de la sesión anterior"
	}
	fmt.Fprintf(out, "Proyecto   %s (%s)\nInstancia  %s\n", p.ID, p.Scope(), inst.Name)
	if task != "" {
		fmt.Fprintf(out, "Tarea      %s\n", task)
	}
	fmt.Fprintf(out, "Modelo     %s\nPolítica   %s… (detalle: client-ai config show)\nResumen    %s\n", model, eff.Hash[:6], summary)
	if !sandbox.Available {
		fmt.Fprintln(out, "Sandbox    no disponible: cada comando pedirá aprobación")
	}
	if r, _ := eff.Get("policy.mcp.allowed_servers"); len(r.Value.([]string)) > 0 {
		fmt.Fprintf(out, "MCP        ninguno: la política permite %s, pero client-ai todavía no carga servidores\n", policy.Show(r.Value))
	}
}

// policyContext tells Claude the rules of the session. It informs; what
// enforces them are the settings and the hooks.
func policyContext(p project.Project, eff *policy.Effective) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Sesión preparada por client-ai. Proyecto %s, ámbito %s.\n\nPolítica efectiva (la aplica Claude Code; no intentes rodearla):\n", p.ID, p.Scope())
	block := policy.BlockPolicy
	for _, r := range eff.Items {
		if r.Key.Block != block && r.Key.Block == policy.BlockConventions {
			b.WriteString("\nConvenciones:\n")
		}
		block = r.Key.Block
		switch {
		case block == policy.BlockPolicy, block == policy.BlockConventions:
			fmt.Fprintf(&b, "- %s: %s\n", r.Key.Path, policy.Show(r.Value))
		case r.Key.Path == "language", r.Key.Path == "output_format":
			fmt.Fprintf(&b, "- %s: %s\n", r.Key.Path, policy.Show(r.Value))
		}
	}
	b.WriteString("\nReglas fijas:\n")
	for _, r := range eff.Rules {
		fmt.Fprintf(&b, "- %s\n", r.Text)
	}
	return b.String()
}
