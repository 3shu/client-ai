package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/skills"
	"github.com/3shu/client-ai/internal/storage"
)

// probeTimeout bounds each `claude auth status`.
const probeTimeout = 30 * time.Second

type checkStatus int

const (
	statusOK checkStatus = iota
	statusWarn
	statusError
)

func (s checkStatus) label() string {
	switch s {
	case statusWarn:
		return i18n.T("WARNING", "AVISO")
	case statusError:
		return "ERROR"
	}
	return "OK"
}

type check struct {
	name   string
	status checkStatus
	detail string
	hint   string
}

func newDoctorCmd(d Deps) *cobra.Command {
	return &cobra.Command{
		Use: "doctor",
		Short: i18n.T("Check the system, the configuration and each Claude Code instance",
			"Comprueba el sistema, la configuración y cada instancia de Claude Code"),
		Long: i18n.T(`Checks the operating system, Git, the Claude Code sandbox, ~/.client-ai and its permissions, the database, the
configuration, the differences between the YAML files and the database, and each Claude Code instance
with "auth status". It only reads: it changes nothing. Exits with a non-zero code if
something fails.`,
			`Comprueba el sistema operativo, Git, el sandbox de Claude Code, ~/.client-ai y sus permisos, la base de datos, la
configuración, las diferencias entre los YAML y la base, y cada instancia de Claude Code
con «auth status». Solo lee: no modifica nada. Termina con un código distinto de cero si
algo falla.`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			return runDoctor(ctx, d, cmd.OutOrStdout())
		},
	}
}

func runDoctor(ctx context.Context, d Deps, out io.Writer) error {
	var checks []check
	add := func(c check) { checks = append(checks, c) }

	add(check{name: i18n.T("System", "Sistema"), detail: runtime.GOOS + "/" + runtime.GOARCH})
	if v, err := d.git().Version(ctx); err != nil {
		add(check{name: "Git", status: statusError, detail: i18n.T("git cannot be run: ", "no se puede ejecutar git: ") + err.Error(),
			hint: i18n.T("Install Git and check that it is in the PATH.", "Instala Git y comprueba que está en el PATH.")})
	} else {
		add(check{name: "Git", detail: v})
	}
	add(checkSandbox(d.sandbox()))

	var diags core.Diagnostics
	st, err := loadState(d)
	if err != nil {
		add(check{name: i18n.T("Folders", "Directorios"), status: statusError, detail: err.Error()})
	} else {
		add(checkLayout(st))
		add(checkPermissions(st))
		store, c := checkDatabase(st)
		add(c)
		diags = validateAll(st)
		add(checkConfig(diags))
		add(checkSkills(st))
		if store != nil {
			checks = append(checks, checkCopy(ctx, st, store)...)
			store.Close()
		}
		checks = append(checks, checkInstances(ctx, d, st)...)
	}

	printChecks(out, checks)
	if len(diags) > 0 {
		fmt.Fprintln(out)
		printDiagnostics(out, diags, homeOf(st))
	}
	failed := 0
	for _, c := range checks {
		if c.status == statusError {
			failed++
		}
	}
	fmt.Fprintln(out)
	if failed > 0 {
		fmt.Fprintf(out, i18n.T("%d checks failed.\n", "%d comprobaciones fallaron.\n"), failed)
		return errReported
	}
	fmt.Fprintln(out, i18n.T("Everything is in order.", "Todo en orden."))
	return nil
}

func homeOf(st *state) string {
	if st == nil {
		return ""
	}
	return st.home
}

func printChecks(w io.Writer, checks []check) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, c := range checks {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", c.status.label(), c.name, c.detail)
		if c.hint != "" {
			fmt.Fprintf(tw, "\t\t%s\n", c.hint)
		}
	}
	tw.Flush()
}

func checkLayout(st *state) check {
	var missing []string
	for _, dir := range st.paths.Dirs() {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			missing = append(missing, st.display(dir))
		}
	}
	if len(missing) > 0 {
		return check{name: i18n.T("Folders", "Directorios"), status: statusError, detail: i18n.T("missing ", "faltan ") + strings.Join(missing, ", "),
			hint: i18n.T("Run client-ai init: it creates what is missing and leaves the rest alone.",
				"Ejecuta client-ai init: crea lo que falta y no toca lo demás.")}
	}
	return check{name: i18n.T("Folders", "Directorios"), detail: st.display(st.paths.Root)}
}

// checkSandbox reports whether Claude Code can isolate commands. Without a
// sandbox client-ai still works, so it is a warning.
func checkSandbox(info platform.SandboxInfo) check {
	c := check{name: "Sandbox", detail: info.Mechanism}
	if info.Available && info.Hint == "" {
		return c
	}
	c.status, c.hint = statusWarn, info.Hint
	switch {
	case info.Available: // it may not work
	case len(info.Missing) > 0:
		c.detail = i18n.T("not available: missing ", "no disponible: falta ") + strings.Join(info.Missing, ", ")
	default:
		c.detail = i18n.T("not available on this system", "no disponible en este sistema")
	}
	return c
}

// checkPermissions reports anything in ~/.client-ai that another account
// can access: group or other bits on Unix, an ACL entry on Windows.
func checkPermissions(st *state) check {
	found, err := platform.CheckPrivate(st.paths.Root)
	if err != nil {
		return check{name: i18n.T("Permissions", "Permisos"), status: statusError, detail: err.Error()}
	}
	if len(found) > 0 {
		shown := make([]string, 0, 6)
		for i, f := range found {
			if i == 5 {
				shown = append(shown, fmt.Sprintf(i18n.T("and %d more", "y %d más"), len(found)-5))
				break
			}
			shown = append(shown, fmt.Sprintf("%s (%s)", st.display(f.Path), f.Detail))
		}
		return check{name: i18n.T("Permissions", "Permisos"), status: statusError,
			detail: i18n.T("accessible to other users: ", "accesibles para otros usuarios: ") + strings.Join(shown, ", "),
			hint:   platform.PrivateHint(st.paths.Root)}
	}
	return check{name: i18n.T("Permissions", "Permisos"), detail: i18n.T("only your user has access", "solo tu usuario tiene acceso")}
}

// checkSkills reports the skills that no session would load. They stop
// nothing, so it is a warning.
func checkSkills(st *state) check {
	c := check{name: "Skills"}
	entries, err := os.ReadDir(st.paths.SkillsDir())
	if err != nil {
		c.status, c.detail = statusWarn, err.Error()
		return c
	}
	own, bad := 0, []string{}
	for _, e := range entries {
		dir := filepath.Join(st.paths.SkillsDir(), e.Name())
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if _, org := st.org(e.Name()); !org && e.Name() != core.PersonalScope {
			bad = append(bad, st.display(dir)+": "+i18n.T("it is not a scope", "no es un ámbito"))
			continue
		}
		l, problems := skills.OfScope(dir)
		own += len(l)
		for _, x := range problems {
			bad = append(bad, st.display(x.Path)+": "+x.Err.Error())
		}
	}
	c.detail = fmt.Sprintf(i18n.T("%d of client-ai and %d added", "%d de client-ai y %d añadidas"), len(skills.Catalog()), own)
	if len(bad) > 0 {
		c.status, c.detail = statusWarn, c.detail+"; "+strings.Join(bad, "; ")
		c.hint = i18n.T("They go in ~/.client-ai/skills/<personal or the organization>/<name>/SKILL.md.", "Van en ~/.client-ai/skills/<personal o la organización>/<nombre>/SKILL.md.")
	}
	return c
}

// checkDatabase opens the database read-only. The store is nil when it
// cannot be used for the next checks.
func checkDatabase(st *state) (*storage.Store, check) {
	c := check{name: i18n.T("Database", "Base de datos")}
	s, err := storage.OpenReadOnly(st.paths.Database())
	if err != nil {
		c.status, c.detail, c.hint = statusError, err.Error(), i18n.T("Run client-ai init to create it.", "Ejecuta client-ai init para crearla.")
		return nil, c
	}
	v, err := s.Version(context.Background())
	switch {
	case err != nil:
		c.status, c.detail = statusError, err.Error()
	case v < storage.LatestVersion():
		c.status, c.detail = statusError, fmt.Sprintf(i18n.T("version %d; this client-ai uses %d", "versión %d; este client-ai usa la %d"), v, storage.LatestVersion())
		c.hint = i18n.T("Run client-ai init to update it.", "Ejecuta client-ai init para actualizarla.")
	case v > storage.LatestVersion():
		c.status, c.detail = statusError, fmt.Sprintf(i18n.T("version %d, newer than the one of this client-ai (%d)", "versión %d, más nueva que la de este client-ai (%d)"), v, storage.LatestVersion())
		c.hint = i18n.T("Update client-ai.", "Actualiza client-ai.")
	default:
		c.detail = fmt.Sprintf(i18n.T("%s, version %d", "%s, versión %d"), st.display(s.Path()), v)
		return s, c
	}
	s.Close()
	return nil, c
}

func checkConfig(diags core.Diagnostics) check {
	errs := 0
	for _, d := range diags {
		if d.Severity == core.SeverityError {
			errs++
		}
	}
	switch {
	case errs > 0:
		return check{name: i18n.T("Configuration", "Configuración"), status: statusError,
			detail: fmt.Sprintf(i18n.T("%d errors; they are shown below", "%d errores; se muestran abajo"), errs), hint: i18n.T("Also with client-ai config validate.", "También con client-ai config validate.")}
	case len(diags) > 0:
		return check{name: i18n.T("Configuration", "Configuración"), status: statusWarn, detail: fmt.Sprintf(i18n.T("%d warnings; they are shown below", "%d avisos; se muestran abajo"), len(diags))}
	}
	return check{name: i18n.T("Configuration", "Configuración"), detail: i18n.T("valid", "válida")}
}

// checkCopy compares the YAML files, which are the source of truth, with
// their copy in SQLite. It only reports; nothing is corrected.
func checkCopy(ctx context.Context, st *state, s *storage.Store) []check {
	name := i18n.T("YAML and database", "YAML y base")
	hint := i18n.T("The YAML files rule; the database is a copy and doctor does not correct it.",
		"Los YAML mandan; la base es una copia y doctor no la corrige.")
	stored, err := s.ListProjects(ctx)
	if err != nil {
		return []check{{name: name, status: statusError, detail: err.Error()}}
	}
	storedOrgs, err := s.ListOrganizations(ctx)
	if err != nil {
		return []check{{name: name, status: statusError, detail: err.Error()}}
	}

	var diffs []string
	byID := map[string]storage.Project{}
	for _, p := range stored {
		byID[p.ID] = p
	}
	seen := map[string]bool{}
	for _, p := range st.registry.List() {
		seen[p.ID] = true
		c, ok := byID[p.ID]
		if !ok {
			diffs = append(diffs, fmt.Sprintf(i18n.T("project %s is in %s but not in the database", "el proyecto %s está en %s pero no en la base"), p.ID, st.display(p.File)))
			continue
		}
		var fields []string
		if c.Organization != p.Organization {
			fields = append(fields, fmt.Sprintf(i18n.T("scope %s ≠ %s", "ámbito %s ≠ %s"), scopeName(p.Organization), scopeName(c.Organization)))
		}
		if c.Path != p.Path {
			fields = append(fields, fmt.Sprintf(i18n.T("path %s ≠ %s", "ruta %s ≠ %s"), p.Path, c.Path))
		}
		if c.Remote != p.Remote {
			fields = append(fields, fmt.Sprintf("remote %q ≠ %q", p.Remote, c.Remote))
		}
		if !sameSet(c.DependsOn, p.DependsOn) {
			fields = append(fields, fmt.Sprintf("depends_on [%s] ≠ [%s]", strings.Join(p.DependsOn, ", "), strings.Join(c.DependsOn, ", ")))
		}
		if len(fields) > 0 {
			diffs = append(diffs, fmt.Sprintf(i18n.T("project %s differs (YAML ≠ database): %s", "el proyecto %s difiere (YAML ≠ base): %s"), p.ID, strings.Join(fields, "; ")))
		}
	}
	for _, p := range stored {
		if !seen[p.ID] {
			diffs = append(diffs, fmt.Sprintf(i18n.T("project %[1]s is in the database but not in projects/ (or its YAML has errors); to remove it: client-ai rmp %[1]s",
				"el proyecto %[1]s está en la base pero no en projects/ (o su YAML tiene errores); para quitarlo: client-ai rmp %[1]s"), p.ID))
		}
	}
	orgSeen := map[string]bool{}
	for _, o := range st.orgs {
		orgSeen[o.ID] = true
	}
	for _, o := range storedOrgs {
		if !orgSeen[o.ID] {
			diffs = append(diffs, fmt.Sprintf(i18n.T("organization %s is in the database but not in organizations/", "la organización %s está en la base pero no en organizations/"), o.ID))
		}
	}
	if len(diffs) == 0 {
		return []check{{name: name, detail: fmt.Sprintf(i18n.T("they match; registered projects: %d", "coinciden; proyectos registrados: %d"), len(stored))}}
	}
	out := make([]check, len(diffs))
	for i, d := range diffs {
		out[i] = check{name: name, status: statusError, detail: d}
	}
	out[len(out)-1].hint = hint
	return out
}

func scopeName(org string) string {
	if org == "" {
		return core.PersonalScope
	}
	return org
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string(nil), a...)
	y := append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// checkInstances runs `auth status` on each registered instance and
// compares it with config.yaml. When one fails, doctor says so and never
// suggests using another: each scope uses only its own instance.
func checkInstances(ctx context.Context, d Deps, st *state) []check {
	cfg, _ := core.LoadConfig(st.paths.ConfigFile())
	if cfg == nil || len(cfg.Instances) == 0 {
		return []check{{name: i18n.T("Instances", "Instancias"), status: statusError, detail: i18n.T("config.yaml registers no Claude Code instances", "config.yaml no registra instancias de Claude Code"),
			hint: i18n.T("Check config.yaml with client-ai config validate.", "Revisa config.yaml con client-ai config validate.")}}
	}
	scopesOf := map[string][]string{}
	for scope, name := range cfg.Scopes {
		scopesOf[name] = append(scopesOf[name], scope)
	}
	names := make([]string, 0, len(cfg.Instances))
	for n := range cfg.Instances {
		names = append(names, n)
	}
	sort.Strings(names)

	var out []check
	for _, n := range names {
		inst := cfg.Instances[n]
		sort.Strings(scopesOf[n])
		c := check{name: i18n.T("Instance ", "Instancia ") + n}
		if len(scopesOf[n]) > 0 {
			c.name += " (" + strings.Join(scopesOf[n], ", ") + ")"
		}
		checkInstance(ctx, d, st, inst, &c)
		out = append(out, c)
	}
	return out
}

// checkInstance completes c with the state of one instance. start uses it
// too, so both accept the same instances.
func checkInstance(ctx context.Context, d Deps, st *state, inst core.ClaudeInstance, c *check) {
	want := instanceDir(st, inst)
	if inst.Executable == "" {
		c.status, c.detail = statusError, i18n.T("no executable in config.yaml", "sin ejecutable en config.yaml")
		c.hint = i18n.T("Write claude.instances."+inst.Name+".executable with the absolute path of Claude Code.",
			"Escribe claude.instances."+inst.Name+".executable con la ruta absoluta de Claude Code.")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	status, err := d.prober().AuthStatus(ctx, inst)
	switch {
	case errors.Is(err, claude.ErrExecutableMissing):
		c.status, c.detail = statusError, i18n.T("the executable does not exist: ", "el ejecutable no existe: ")+inst.Executable
		c.hint = i18n.T("Correct claude.instances."+inst.Name+".executable in config.yaml. This instance is not replaced by another one.",
			"Corrige claude.instances."+inst.Name+".executable en config.yaml. Esta instancia no se sustituye por otra.")
	case err != nil:
		c.status, c.detail = statusError, err.Error()
		c.hint = i18n.T("Check that this Claude Code instance works. This instance is not replaced by another one.",
			"Comprueba que esa instancia de Claude Code funciona. Esta instancia no se sustituye por otra.")
	case !platform.SamePath(status.ConfigDirectory, want):
		c.status = statusError
		c.detail = fmt.Sprintf(i18n.T("it reports the directory %s, but config.yaml registers %s", "informa el directorio %s, pero config.yaml registra %s"), status.ConfigDirectory, want)
		c.hint = i18n.T("Correct claude.instances."+inst.Name+".config_dir in config.yaml.", "Corrige claude.instances."+inst.Name+".config_dir en config.yaml.")
	case !status.LoggedIn:
		c.status, c.detail = statusError, i18n.T("not logged in at ", "sin sesión iniciada en ")+st.display(want)
		c.hint = i18n.T("Open this Claude Code instance and log in. This instance is not replaced by another one.",
			"Abre esa instancia de Claude Code e inicia sesión. Esta instancia no se sustituye por otra.")
	default:
		c.detail = i18n.T("logged in at ", "sesión iniciada en ") + st.display(want)
	}
}

func instanceDir(st *state, inst core.ClaudeInstance) string {
	if inst.ConfigDir != "" {
		return inst.ConfigDir
	}
	return core.DefaultClaudeConfigDir(st.home)
}
