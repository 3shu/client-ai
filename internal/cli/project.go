package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/storage"
)

func newProjectCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: i18n.T("Register and see projects", "Registra y consulta proyectos"),
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(newProjectAddCmd(d), newProjectListCmd(d), newProjectInfoCmd(d))
	return cmd
}

type addOptions struct {
	org      string
	personal bool
	id       string
	label    string

	// Only from the questions of the shell.
	language string
	commands *project.Commands
}

func newProjectAddCmd(d Deps) *cobra.Command {
	var o addOptions
	cmd := &cobra.Command{
		Use:   i18n.T("add <path> (--org <id> | --personal)", "add <ruta> (--org <id> | --personal)"),
		Short: i18n.T("Register a Git repository in a scope", "Registra un repositorio Git en un ámbito"),
		Long: i18n.T(`Registers the Git repository that contains <path> in projects/<id>.yaml and in the database.

The scope is always given: --org <id> for a repository of an organization or --personal
for your own. client-ai never assumes that a repository is personal. A personal repository
whose remote belongs to an organization is rejected (ID-203).`,
			`Registra el repositorio Git que contiene <ruta> en projects/<id>.yaml y en la base de datos.

El ámbito se indica siempre: --org <id> para un repositorio de una organización o --personal
para uno propio. client-ai nunca supone que un repositorio es personal. Un repositorio personal
cuyo remote pertenece a una organización se rechaza (ID-203).`),
		Example: `  client-ai project add ~/src/my-app --personal
  client-ai project add . --org acme --id api`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProjectAdd(cmd.Context(), d, cmd.OutOrStdout(), args[0], o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.org, "org", "", i18n.T("organization the repository belongs to", "organización a la que pertenece el repositorio"))
	f.BoolVar(&o.personal, "personal", false, i18n.T("the repository is personal", "el repositorio es personal"))
	f.StringVar(&o.id, "id", "", i18n.T("identifier of the project (by default, the name of the folder)",
		"identificador del proyecto (por defecto, el nombre de la carpeta)"))
	return cmd
}

func runProjectAdd(ctx context.Context, d Deps, out io.Writer, arg string, o addOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if o.personal == (o.org != "") {
		return errors.New(i18n.T("give the scope with --org <id> or with --personal (only one); client-ai never assumes that a repository is personal",
			"indica el ámbito con --org <id> o con --personal (solo uno); client-ai nunca supone que un repositorio es personal"))
	}
	st, err := loadState(d)
	if err != nil {
		return err
	}
	if o.org != "" {
		if _, ok := st.org(o.org); !ok {
			registered := i18n.T("none", "ninguna")
			if len(st.orgs) > 0 {
				ids := make([]string, len(st.orgs))
				for i, x := range st.orgs {
					ids[i] = x.ID
				}
				registered = strings.Join(ids, ", ")
			}
			return fmt.Errorf(i18n.T("%s: organization %s does not exist; registered organizations: %s. Create it with client-ai init --org %s",
				"%s: la organización %s no existe; organizaciones registradas: %s. Créala con client-ai init --org %s"),
				core.CodeUnknownOrganization, o.org, registered, o.org)
		}
	}

	dir, err := filepath.Abs(arg)
	if err != nil {
		return fmt.Errorf(i18n.T("the path %s could not be resolved: %w", "no se pudo resolver la ruta %s: %w"), arg, err)
	}
	if expanded, err := project.ExpandPath(arg); err == nil {
		dir = expanded
	}
	git := d.git()
	top, err := git.TopLevel(ctx, dir)
	if errors.Is(err, project.ErrNotRepository) {
		return fmt.Errorf(i18n.T("%s is not inside a Git repository; client-ai registers repositories",
			"%s no está dentro de un repositorio Git; client-ai registra repositorios"), dir)
	}
	if err != nil {
		return err
	}
	raw, err := git.RemoteURL(ctx, top)
	if err != nil {
		return err
	}

	r := reporter{out: out, home: st.home}
	remote := ""
	if raw != "" {
		raw = project.StripCredentials(raw)
		if remote, err = project.NormalizeRemote(raw); err != nil {
			r.note(i18n.T("the origin remote ("+raw+") is not a network remote; the project will be identified by its path.",
				"el remote origin ("+raw+") no es un remote de red; el proyecto se identificará por su ruta."))
			raw = ""
		}
	}
	if remote != "" {
		owners := project.OrganizationsFor(remote, st.remotePatterns())
		switch {
		case o.personal && len(owners) > 0:
			return fmt.Errorf(i18n.T("%s: the remote %s belongs to organization %s; a repository of an organization cannot be registered as personal. Use --org %s",
				"%s: el remote %s pertenece a la organización %s; un repositorio de una organización no puede registrarse como personal. Usa --org %s"),
				core.CodePersonalOrgRepo, remote, strings.Join(owners, ", "), owners[0])
		case o.org != "" && len(owners) > 0 && !contains(owners, o.org):
			return fmt.Errorf(i18n.T("the remote %s belongs to organization %s, not to %s; check --org",
				"el remote %s pertenece a la organización %s, no a %s; revisa --org"),
				remote, strings.Join(owners, ", "), o.org)
		case o.org != "" && len(owners) == 0:
			r.note(fmt.Sprintf(i18n.T("the remote %s matches no pattern of %s; check organization.remotes if it should.",
				"el remote %s no coincide con ningún patrón de %s; revisa organization.remotes si debería."), remote, o.org))
		}
	}

	id := o.id
	if id == "" {
		if id = project.SuggestID(top); id == "" {
			return fmt.Errorf(i18n.T("no identifier could be derived from %s; give it with --id, for example --id my-app",
				"no se pudo deducir un identificador de %s; indícalo con --id, por ejemplo --id my-app"), filepath.Base(top))
		}
	}
	p, err := st.registry.Add(project.NewProject{ID: id, Path: top, Organization: o.org, Label: o.label, RepositoryURL: raw, Language: o.language, Commands: o.commands})
	if err != nil {
		return err
	}
	if err := storeProject(ctx, st, p); err != nil {
		os.Remove(p.File)
		return fmt.Errorf(i18n.T("%w\nThe project was not registered; %s was not created", "%w\nNo se registró el proyecto; %s no se creó"), err, st.display(p.File))
	}
	fmt.Fprintf(out, i18n.T("Registered %s (%s): %s\n", "Registrado %s (%s): %s\n"), p.ID, scopeLabel(p.Scope(), p.Label), st.display(p.Path))
	fmt.Fprintf(out, i18n.T("File       %s\n", "Archivo    %s\n"), st.display(p.File))
	if p.Remote != "" {
		fmt.Fprintf(out, "Remote     %s\n", p.Remote)
	}
	return nil
}

// storeProject writes the SQLite copy, adding the organization first when
// it is not stored yet.
func storeProject(ctx context.Context, st *state, p project.Project) error {
	s, err := storage.Open(st.paths.Database())
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		return err
	}
	if p.Organization != "" {
		orgs, err := s.ListOrganizations(ctx)
		if err != nil {
			return err
		}
		stored := false
		for _, o := range orgs {
			stored = stored || o.ID == p.Organization
		}
		if !stored {
			o, _ := st.org(p.Organization)
			if err := s.UpsertOrganization(ctx, storage.Organization{ID: o.ID, Name: o.Name}); err != nil {
				return err
			}
		}
	}
	return s.UpsertProject(ctx, storage.Project{
		ID: p.ID, Organization: p.Organization, Path: p.Path, Remote: p.Remote, DependsOn: p.DependsOn,
	})
}

func newProjectListCmd(d Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: i18n.T("List the registered projects", "Lista los proyectos registrados"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := loadState(d)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			projects := st.registry.List()
			if len(projects) == 0 {
				fmt.Fprintln(out, i18n.T("There are no registered projects. Register them with client-ai project add <path> --org <id> | --personal.",
					"No hay proyectos registrados. Regístralos con client-ai project add <ruta> --org <id> | --personal."))
			} else {
				w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
				fmt.Fprintln(w, i18n.T("ID\tSCOPE\tPATH", "ID\tÁMBITO\tRUTA"))
				for _, p := range projects {
					fmt.Fprintf(w, "%s\t%s\t%s\n", p.ID, scopeLabel(p.Scope(), p.Label), st.display(p.Path))
				}
				w.Flush()
			}
			warnDiagnostics(cmd.ErrOrStderr(), st.diags)
			if left := leftovers(cmd.Context(), st); len(left) > 0 {
				fmt.Fprintf(cmd.ErrOrStderr(), i18n.T("Not usable: %s. To remove one: client-ai rmp <id>\n", "No se pueden usar: %s. Para quitar uno: client-ai rmp <id>\n"), strings.Join(left, ", "))
			}
			return nil
		},
	}
}

func newProjectInfoCmd(d Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "info <id>",
		Short: i18n.T("Show the data of a registered project", "Muestra los datos de un proyecto registrado"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := loadState(d)
			if err != nil {
				return err
			}
			p, ok := st.registry.Get(args[0])
			if !ok {
				warnDiagnostics(cmd.ErrOrStderr(), st.diags)
				return fmt.Errorf(i18n.T("project %s is not registered; see client-ai project list", "el proyecto %s no está registrado; consulta client-ai project list"), args[0])
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			row := func(k, v string) {
				if v != "" {
					fmt.Fprintf(w, "%s\t%s\n", k, v)
				}
			}
			row("ID", p.ID)
			row(i18n.T("Scope", "Ámbito"), p.Scope())
			row(i18n.T("Name", "Nombre"), p.Label)
			row(i18n.T("Path", "Ruta"), st.display(p.Path))
			row("Remote", p.Remote)
			if cfg, _ := core.LoadConfig(st.paths.ConfigFile()); cfg != nil {
				if name, ok := cfg.Scopes[p.Scope()]; ok {
					row(i18n.T("Instance", "Instancia"), name)
				} else {
					row(i18n.T("Instance", "Instancia"), i18n.T("not assigned in config.yaml", "sin asignar en config.yaml"))
				}
			}
			if p.Organization != "" {
				if f, err := st.paths.ProfileFile(p.Organization); err == nil {
					row(i18n.T("Profile", "Perfil"), st.display(f))
				}
			} else if f, err := st.paths.ProfileFile(core.PersonalScope); err == nil {
				row(i18n.T("Profile", "Perfil"), st.display(f))
			}
			if p.Artifacts == "" {
				row(i18n.T("Artifacts", "Artefactos"), i18n.T("undecided: it is asked with the first task", "sin decidir: se pregunta con la primera tarea"))
			} else {
				row(i18n.T("Artifacts", "Artefactos"), p.Artifacts)
			}
			row(i18n.T("Type", "Tipo"), p.Type)
			row(i18n.T("Language", "Lenguaje"), p.Language)
			row(i18n.T("Database", "Base de datos"), p.Database)
			row(i18n.T("Main branch", "Rama principal"), p.DefaultBranch)
			row(i18n.T("Risk", "Riesgo"), p.Risk)
			row(i18n.T("Depends on", "Depende de"), strings.Join(p.DependsOn, ", "))
			row(i18n.T("Tests", "Pruebas"), p.TestCommand)
			row(i18n.T("File", "Archivo"), st.display(p.File))
			w.Flush()
			warnDiagnostics(cmd.ErrOrStderr(), st.diags)
			return nil
		},
	}
}

// warnDiagnostics tells the user that some files have problems, without
// listing them: config validate does that.
func warnDiagnostics(w io.Writer, diags core.Diagnostics) {
	if len(diags) == 0 {
		return
	}
	fmt.Fprintf(w, i18n.T("Warning: there are %d problems in the configuration; some projects may be missing. Check them with client-ai config validate.\n",
		"Aviso: hay %d problemas en la configuración; algunos proyectos pueden faltar. Revísalos con client-ai config validate.\n"), len(diags))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
