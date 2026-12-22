package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/platform"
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
		return "AVISO"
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
		Use:   "doctor",
		Short: "Comprueba el sistema, la configuración y cada instancia de Claude Code",
		Long: `Comprueba el sistema operativo, Git, el sandbox de Claude Code, ~/.client-ai y sus permisos, la base de datos, la
configuración, las diferencias entre los YAML y la base, y cada instancia de Claude Code
con «auth status». Solo lee: no modifica nada. Termina con un código distinto de cero si
algo falla.`,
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

	add(check{name: "Sistema", detail: runtime.GOOS + "/" + runtime.GOARCH})
	if v, err := d.git().Version(ctx); err != nil {
		add(check{name: "Git", status: statusError, detail: "no se puede ejecutar git: " + err.Error(),
			hint: "Instala Git y comprueba que está en el PATH."})
	} else {
		add(check{name: "Git", detail: v})
	}
	add(checkSandbox(d.sandbox()))

	var diags core.Diagnostics
	st, err := loadState(d)
	if err != nil {
		add(check{name: "Directorios", status: statusError, detail: err.Error()})
	} else {
		add(checkLayout(st))
		add(checkPermissions(st))
		store, c := checkDatabase(st)
		add(c)
		diags = validateAll(st)
		add(checkConfig(diags))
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
		fmt.Fprintf(out, "%d comprobaciones fallaron.\n", failed)
		return errReported
	}
	fmt.Fprintln(out, "Todo en orden.")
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
		return check{name: "Directorios", status: statusError, detail: "faltan " + strings.Join(missing, ", "),
			hint: "Ejecuta client-ai init: crea lo que falta y no toca lo demás."}
	}
	return check{name: "Directorios", detail: st.display(st.paths.Root)}
}

// checkSandbox reports whether Claude Code can isolate commands. Without a
// sandbox client-ai still works, so it is a warning.
func checkSandbox(info platform.SandboxInfo) check {
	c := check{name: "Sandbox", detail: info.Mechanism}
	if info.Available {
		return c
	}
	c.status, c.hint = statusWarn, info.Hint
	switch {
	case len(info.Missing) > 0:
		c.detail = "no disponible: falta " + strings.Join(info.Missing, ", ")
	default:
		c.detail = "no disponible en este sistema"
	}
	return c
}

// checkPermissions reports anything in ~/.client-ai that another account
// can access: group or other bits on Unix, an ACL entry on Windows.
func checkPermissions(st *state) check {
	found, err := platform.CheckPrivate(st.paths.Root)
	if err != nil {
		return check{name: "Permisos", status: statusError, detail: err.Error()}
	}
	if len(found) > 0 {
		shown := make([]string, 0, 6)
		for i, f := range found {
			if i == 5 {
				shown = append(shown, fmt.Sprintf("y %d más", len(found)-5))
				break
			}
			shown = append(shown, fmt.Sprintf("%s (%s)", st.display(f.Path), f.Detail))
		}
		return check{name: "Permisos", status: statusError,
			detail: "accesibles para otros usuarios: " + strings.Join(shown, ", "),
			hint:   platform.PrivateHint(st.paths.Root)}
	}
	return check{name: "Permisos", detail: "solo tu usuario tiene acceso"}
}

// checkDatabase opens the database read-only. The store is nil when it
// cannot be used for the next checks.
func checkDatabase(st *state) (*storage.Store, check) {
	c := check{name: "Base de datos"}
	s, err := storage.OpenReadOnly(st.paths.Database())
	if err != nil {
		c.status, c.detail, c.hint = statusError, err.Error(), "Ejecuta client-ai init para crearla."
		return nil, c
	}
	v, err := s.Version(context.Background())
	switch {
	case err != nil:
		c.status, c.detail = statusError, err.Error()
	case v < storage.LatestVersion():
		c.status, c.detail = statusError, fmt.Sprintf("versión %d; este client-ai usa la %d", v, storage.LatestVersion())
		c.hint = "Ejecuta client-ai init para actualizarla."
	case v > storage.LatestVersion():
		c.status, c.detail = statusError, fmt.Sprintf("versión %d, más nueva que la de este client-ai (%d)", v, storage.LatestVersion())
		c.hint = "Actualiza client-ai."
	default:
		c.detail = fmt.Sprintf("%s, versión %d", st.display(s.Path()), v)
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
		return check{name: "Configuración", status: statusError,
			detail: fmt.Sprintf("%d errores; se muestran abajo", errs), hint: "También con client-ai config validate."}
	case len(diags) > 0:
		return check{name: "Configuración", status: statusWarn, detail: fmt.Sprintf("%d avisos; se muestran abajo", len(diags))}
	}
	return check{name: "Configuración", detail: "válida"}
}

// checkCopy compares the YAML files, which are the source of truth, with
// their copy in SQLite. It only reports; nothing is corrected.
func checkCopy(ctx context.Context, st *state, s *storage.Store) []check {
	const name = "YAML y base"
	const hint = "Los YAML mandan; la base es una copia y doctor no la corrige."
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
			diffs = append(diffs, fmt.Sprintf("el proyecto %s está en %s pero no en la base", p.ID, st.display(p.File)))
			continue
		}
		var fields []string
		if c.Organization != p.Organization {
			fields = append(fields, fmt.Sprintf("ámbito %s ≠ %s", scopeName(p.Organization), scopeName(c.Organization)))
		}
		if c.Path != p.Path {
			fields = append(fields, fmt.Sprintf("ruta %s ≠ %s", p.Path, c.Path))
		}
		if c.Remote != p.Remote {
			fields = append(fields, fmt.Sprintf("remote %q ≠ %q", p.Remote, c.Remote))
		}
		if !sameSet(c.DependsOn, p.DependsOn) {
			fields = append(fields, fmt.Sprintf("depends_on [%s] ≠ [%s]", strings.Join(p.DependsOn, ", "), strings.Join(c.DependsOn, ", ")))
		}
		if len(fields) > 0 {
			diffs = append(diffs, fmt.Sprintf("el proyecto %s difiere (YAML ≠ base): %s", p.ID, strings.Join(fields, "; ")))
		}
	}
	for _, p := range stored {
		if !seen[p.ID] {
			diffs = append(diffs, fmt.Sprintf("el proyecto %s está en la base pero no en projects/ (o su YAML tiene errores)", p.ID))
		}
	}
	orgSeen := map[string]bool{}
	for _, o := range st.orgs {
		orgSeen[o.ID] = true
	}
	for _, o := range storedOrgs {
		if !orgSeen[o.ID] {
			diffs = append(diffs, fmt.Sprintf("la organización %s está en la base pero no en organizations/", o.ID))
		}
	}
	if len(diffs) == 0 {
		return []check{{name: name, detail: fmt.Sprintf("coinciden; proyectos registrados: %d", len(stored))}}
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
		return []check{{name: "Instancias", status: statusError, detail: "config.yaml no registra instancias de Claude Code",
			hint: "Revisa config.yaml con client-ai config validate."}}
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
		c := check{name: "Instancia " + n}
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
		c.status, c.detail = statusError, "sin ejecutable en config.yaml"
		c.hint = "Escribe claude.instances." + inst.Name + ".executable con la ruta absoluta de Claude Code."
		return
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	status, err := d.prober().AuthStatus(ctx, inst)
	switch {
	case errors.Is(err, claude.ErrExecutableMissing):
		c.status, c.detail = statusError, "el ejecutable no existe: "+inst.Executable
		c.hint = "Corrige claude.instances." + inst.Name + ".executable en config.yaml. Esta instancia no se sustituye por otra."
	case err != nil:
		c.status, c.detail = statusError, err.Error()
		c.hint = "Comprueba que esa instancia de Claude Code funciona. Esta instancia no se sustituye por otra."
	case !platform.SamePath(status.ConfigDirectory, want):
		c.status = statusError
		c.detail = fmt.Sprintf("informa el directorio %s, pero config.yaml registra %s", status.ConfigDirectory, want)
		c.hint = "Corrige claude.instances." + inst.Name + ".config_dir en config.yaml."
	case !status.LoggedIn:
		c.status, c.detail = statusError, "sin sesión iniciada en "+st.display(want)
		c.hint = "Abre esa instancia de Claude Code e inicia sesión. Esta instancia no se sustituye por otra."
	default:
		c.detail = "sesión iniciada en " + st.display(want)
	}
}

func instanceDir(st *state, inst core.ClaudeInstance) string {
	if inst.ConfigDir != "" {
		return inst.ConfigDir
	}
	return core.DefaultClaudeConfigDir(st.home)
}
