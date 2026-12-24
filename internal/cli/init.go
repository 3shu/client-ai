package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/organization"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/storage"
)

const (
	personalInstance = "personal"
	workInstance     = "work"
)

type initOptions struct {
	claude      string
	personalDir string
	workDir     string
	org         string
	orgName     string
	orgRemotes  []string

	// Only from the questions of the shell.
	language string
	profile  core.NewProfile // of the personal scope
}

func newInitCmd(d Deps) *cobra.Command {
	var o initOptions
	cmd := &cobra.Command{
		Use:   "init",
		Short: i18n.T("Create ~/.client-ai and register the Claude Code instances", "Crea ~/.client-ai y registra las instancias de Claude Code"),
		Long: i18n.T(`Creates ~/.client-ai with its folders, config.yaml, the personal profile and the database.
With --org it also registers an organization: its folder, its profile and the work instance.

init never overwrites: what already exists is left as it is. Running it again changes nothing.
It does not modify the Claude Code directories; it only checks that they exist.`,
			`Crea ~/.client-ai con sus carpetas, config.yaml, el perfil personal y la base de datos.
Con --org registra además una organización: su carpeta, su perfil y la instancia de trabajo.

init nunca sobrescribe: lo que ya existe se deja como está. Ejecutarlo otra vez no cambia nada.
No modifica los directorios de Claude Code; solo comprueba que existen.`),
		Example: `  client-ai init
  client-ai init --org acme --org-remote 'github.com/acme/*' --work-config-dir /Users/me/.claude-work`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runInit(cmd.Context(), d, cmd.OutOrStdout(), o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.claude, "claude", "", i18n.T("absolute path of the Claude Code executable (by default, the claude in the PATH)",
		"ruta absoluta del ejecutable de Claude Code (por defecto, el claude del PATH)"))
	f.StringVar(&o.personalDir, "personal-config-dir", "", i18n.T("configuration directory of the personal instance (by default, ~/.claude)",
		"directorio de configuración de la instancia personal (por defecto, ~/.claude)"))
	f.StringVar(&o.workDir, "work-config-dir", "", i18n.T("configuration directory (CLAUDE_CONFIG_DIR) of the work instance; requires --org",
		"directorio de configuración (CLAUDE_CONFIG_DIR) de la instancia de trabajo; requiere --org"))
	f.StringVar(&o.org, "org", "", i18n.T("identifier of the organization to register, for example acme", "identificador de la organización que se registra, por ejemplo acme"))
	f.StringVar(&o.orgName, "org-name", "", i18n.T("name of the organization; requires --org", "nombre de la organización; requiere --org"))
	f.StringArrayVar(&o.orgRemotes, "org-remote", nil, i18n.T("remote pattern of the organization, for example github.com/acme/*; can be repeated",
		"patrón de remote de la organización, por ejemplo github.com/acme/*; se puede repetir"))
	return cmd
}

func runInit(ctx context.Context, d Deps, out io.Writer, o initOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	paths, err := d.paths()
	if err != nil {
		return err
	}
	home, err := platform.HomeDir()
	if err != nil {
		return err
	}

	// Check every input before writing anything.
	if o.org == "" && (o.workDir != "" || o.orgName != "" || len(o.orgRemotes) > 0) {
		return errors.New(i18n.T("--work-config-dir, --org-name and --org-remote are only used with --org <id>",
			"--work-config-dir, --org-name y --org-remote solo se usan con --org <id>"))
	}
	var orgPolicy string
	orgExists := false
	if o.org != "" {
		if err := core.ValidateID(o.org); err != nil {
			return fmt.Errorf("--org: %w", err)
		}
		if o.org == core.PersonalScope {
			return errors.New(i18n.T("--org: personal is reserved for the personal scope; use the identifier of the company",
				"--org: personal está reservado para el ámbito personal; usa el identificador de la empresa"))
		}
		if orgPolicy, err = organization.PolicyFile(paths, o.org); err != nil {
			return err
		}
		orgExists = fileExists(orgPolicy)
		if !orgExists {
			if len(o.orgRemotes) == 0 {
				return fmt.Errorf(i18n.T("--org-remote is missing: give at least one pattern for the repositories of %s, for example --org-remote 'github.com/%s/*'",
					"falta --org-remote: indica al menos un patrón de los repositorios de %s, por ejemplo --org-remote 'github.com/%s/*'"), o.org, o.org)
			}
			for _, r := range o.orgRemotes {
				if perr := organization.ValidateRemotePattern(r); perr != nil {
					return fmt.Errorf("--org-remote %q: %s %s", r, perr.Msg, perr.Hint(o.org))
				}
			}
		}
	}

	configExists := fileExists(paths.ConfigFile())
	var cfg []byte
	if !configExists {
		nc, err := newConfig(d, out, home, o)
		if err != nil {
			return err
		}
		if cfg, err = core.RenderConfig(nc); err != nil {
			return fmt.Errorf(i18n.T("config.yaml could not be generated: %w", "no se pudo generar config.yaml: %w"), err)
		}
	}

	r := reporter{out: out, home: home}

	dirs, err := paths.CreateLayout()
	for _, dir := range dirs {
		r.created(dir)
	}
	if err != nil {
		return err
	}

	if o.org != "" {
		created, err := organization.Create(paths, o.org, o.orgName, o.orgRemotes)
		if err != nil {
			return err
		}
		r.file(orgPolicy, created)
		if !created && (o.orgName != "" || len(o.orgRemotes) > 0) {
			r.note(i18n.T("--org-name and --org-remote were not applied because "+r.display(orgPolicy)+" already exists; edit it by hand if needed.",
				"--org-name y --org-remote no se aplicaron porque "+r.display(orgPolicy)+" ya existe; edítalo a mano si hace falta."))
		}
	}

	if configExists {
		r.file(paths.ConfigFile(), false)
		if o.claude != "" || o.personalDir != "" || o.workDir != "" {
			r.note(i18n.T("--claude, --personal-config-dir and --work-config-dir were not applied because config.yaml already exists; edit it by hand if needed.",
				"--claude, --personal-config-dir y --work-config-dir no se aplicaron porque config.yaml ya existe; edítalo a mano si hace falta."))
		}
		if o.org != "" {
			if c, _ := core.LoadConfig(paths.ConfigFile()); c != nil {
				if _, ok := c.Scopes[o.org]; !ok {
					r.note(fmt.Sprintf(i18n.T("config.yaml assigns no instance to %s. Add the line \"%s: %s\" in claude.scopes and, if it is missing, the instance %s in claude.instances.",
						"config.yaml no asigna instancia a %s. Añade en claude.scopes la línea «%s: %s» y, si falta, la instancia %s en claude.instances."),
						o.org, o.org, workInstance, workInstance))
				}
			}
		}
	} else {
		if err := writeConfig(paths.ConfigFile(), cfg, home); err != nil {
			return err
		}
		r.file(paths.ConfigFile(), true)
	}

	profiles := []string{core.PersonalScope}
	if o.org != "" {
		profiles = append(profiles, o.org)
	}
	for _, scope := range profiles {
		file, err := paths.ProfileFile(scope)
		if err != nil {
			return err
		}
		var chosen core.NewProfile
		if scope == core.PersonalScope {
			chosen = o.profile
		}
		text, err := core.RenderProfile(scope, chosen)
		if err != nil {
			return err
		}
		created, err := core.CreateFile(file, text)
		if err != nil {
			return err
		}
		r.file(file, created)
	}

	dbCreated := !fileExists(paths.Database())
	if err := initDatabase(ctx, paths, o.org, o.orgName); err != nil {
		return err
	}
	r.file(paths.Database(), dbCreated)

	fmt.Fprintln(out)
	fmt.Fprintln(out, i18n.T("Next step: client-ai doctor to check the instances, and client-ai project add <path> to register a repository.",
		"Siguiente paso: client-ai doctor para comprobar las instancias, y client-ai project add <ruta> para registrar un repositorio."))
	return nil
}

// newConfig resolves the Claude instances for a new config.yaml. It only
// stats the Claude directories; it never creates or writes them.
func newConfig(d Deps, out io.Writer, home string, o initOptions) (core.NewConfig, error) {
	exe, err := claudeExecutable(o.claude)
	if err != nil {
		return core.NewConfig{}, err
	}
	personalDir := o.personalDir
	if personalDir == "" {
		personalDir = core.DefaultClaudeConfigDir(home)
	}
	if err := checkClaudeDir("--personal-config-dir", personalDir); err != nil {
		return core.NewConfig{}, err
	}
	nc := core.NewConfig{
		Language:  o.language,
		Instances: []core.ClaudeInstance{{Name: personalInstance, Executable: exe, ConfigDir: filepath.Clean(personalDir)}},
		Scopes:    map[string]string{core.PersonalScope: personalInstance},
	}
	if o.org == "" {
		return nc, nil
	}

	workDir := o.workDir
	if workDir == "" {
		if !d.Interactive || d.In == nil {
			return core.NewConfig{}, fmt.Errorf(i18n.T("--work-config-dir is missing: give the CLAUDE_CONFIG_DIR of the Claude Code instance you use for %s (the \"auth status\" of that instance shows it as configDirectory)",
				"falta --work-config-dir: indica el CLAUDE_CONFIG_DIR de la instancia de Claude Code que usas para %s (lo muestra «auth status» de esa instancia como configDirectory)"), o.org)
		}
		fmt.Fprintf(out, i18n.T("Configuration directory of the work instance for %s (absolute path; the \"auth status\" of that instance shows it): ",
			"Directorio de configuración de la instancia de trabajo para %s (ruta absoluta; lo muestra «auth status» de esa instancia): "), o.org)
		line, err := bufio.NewReader(d.In).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return core.NewConfig{}, fmt.Errorf(i18n.T("the answer could not be read: %w", "no se pudo leer la respuesta: %w"), err)
		}
		workDir = strings.TrimSpace(line)
		if workDir == "" {
			return core.NewConfig{}, errors.New(i18n.T("the directory of the work instance was not given; run init again with --work-config-dir",
				"no se indicó el directorio de la instancia de trabajo; vuelve a ejecutar init con --work-config-dir"))
		}
	}
	if err := checkClaudeDir("--work-config-dir", workDir); err != nil {
		return core.NewConfig{}, err
	}
	if platform.SamePath(workDir, personalDir) {
		return core.NewConfig{}, fmt.Errorf(i18n.T("%s: the work instance and the personal one use the same directory, %s; each scope needs its own Claude Code instance",
			"%s: la instancia de trabajo y la personal usan el mismo directorio, %s; cada ámbito necesita su propia instancia de Claude Code"), core.CodeDuplicate, workDir)
	}
	nc.Instances = append(nc.Instances, core.ClaudeInstance{Name: workInstance, Executable: exe, ConfigDir: filepath.Clean(workDir)})
	nc.Scopes[o.org] = workInstance
	return nc, nil
}

// claudeExecutable returns the absolute path of Claude Code: flag, else
// the claude found on PATH. Shell aliases are invisible to a program.
func claudeExecutable(flag string) (string, error) {
	p := flag
	if p == "" {
		found, err := exec.LookPath("claude")
		if err != nil {
			return "", errors.New(i18n.T("claude was not found in the PATH; give its path with --claude (\"type claude\" or \"which claude\" shows it)",
				"no se encontró claude en el PATH; indica su ruta con --claude (la muestra «type claude» o «which claude»)"))
		}
		if p, err = filepath.Abs(found); err != nil {
			return "", fmt.Errorf(i18n.T("the absolute path of %s could not be obtained: %w", "no se pudo obtener la ruta absoluta de %s: %w"), found, err)
		}
	} else if strings.HasPrefix(p, "~") || !filepath.IsAbs(p) {
		return "", fmt.Errorf(i18n.T("--claude %q must be an absolute path, without ~", "--claude %q debe ser una ruta absoluta, sin ~"), p)
	}
	info, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf(i18n.T("the Claude Code executable %s cannot be used: %w", "no se puede usar el ejecutable de Claude Code %s: %w"), p, err)
	}
	if !platform.IsExecutable(p, info) {
		return "", fmt.Errorf(i18n.T("%s is not an executable file; give the Claude Code executable with --claude",
			"%s no es un archivo ejecutable; indica el ejecutable de Claude Code con --claude"), p)
	}
	return filepath.Clean(p), nil
}

func checkClaudeDir(flag, dir string) error {
	if strings.HasPrefix(dir, "~") || !filepath.IsAbs(dir) {
		return fmt.Errorf(i18n.T("%s %q must be an absolute path, without ~", "%s %q debe ser una ruta absoluta, sin ~"), flag, dir)
	}
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf(i18n.T("%s: the directory %s does not exist; open that Claude Code instance once to create it, or correct the path",
			"%s: el directorio %s no existe; abre esa instancia de Claude Code una vez para crearlo, o corrige la ruta"), flag, dir)
	case err != nil:
		return fmt.Errorf(i18n.T("%s: %s cannot be checked: %w", "%s: no se puede comprobar %s: %w"), flag, dir, err)
	case !info.IsDir():
		return fmt.Errorf(i18n.T("%s: %s is not a directory", "%s: %s no es un directorio"), flag, dir)
	}
	return nil
}

// writeConfig creates config.yaml and reads it back with the same rules
// as config validate; an invalid result is removed.
func writeConfig(file string, data []byte, home string) error {
	created, err := core.CreateFile(file, data)
	if err != nil {
		return err
	}
	if !created {
		return fmt.Errorf(i18n.T("%s appeared while init was running; it is not overwritten", "%s apareció mientras se ejecutaba init; no se sobrescribe"), file)
	}
	if _, diags := core.LoadConfig(file); diags.HasErrors() {
		os.Remove(file)
		return fmt.Errorf(i18n.T("the generated config.yaml is not valid:\n%s", "el config.yaml generado no es válido:\n%s"), diags.Format(home))
	}
	return nil
}

// initDatabase opens the database, migrates it and stores the organization
// if it is not there yet. An organization already stored is left as is.
func initDatabase(ctx context.Context, paths core.Paths, org, name string) error {
	s, err := storage.Open(paths.Database())
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		return err
	}
	if org == "" {
		return nil
	}
	orgs, err := s.ListOrganizations(ctx)
	if err != nil {
		return err
	}
	for _, x := range orgs {
		if x.ID == org {
			return nil
		}
	}
	if loaded, _ := organization.Load(paths, org); loaded != nil && loaded.Name != "" {
		name = loaded.Name
	}
	return s.UpsertOrganization(ctx, storage.Organization{ID: org, Name: name})
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

type reporter struct {
	out  io.Writer
	home string
}

func (r reporter) display(p string) string {
	return core.Diagnostic{File: p}.Location(r.home)
}

func (r reporter) created(p string) {
	fmt.Fprintf(r.out, i18n.T("Created     %s\n", "Creado      %s\n"), r.display(p))
}

func (r reporter) file(p string, created bool) {
	if created {
		r.created(p)
		return
	}
	fmt.Fprintf(r.out, i18n.T("Unchanged   %s (already exists)\n", "Sin cambios %s (ya existe)\n"), r.display(p))
}

func (r reporter) note(msg string) { fmt.Fprintf(r.out, i18n.T("Warning: %s\n", "Aviso: %s\n"), msg) }
