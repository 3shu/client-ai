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
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/storage"
)

func newProjectCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "Registra y consulta proyectos",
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
}

func newProjectAddCmd(d Deps) *cobra.Command {
	var o addOptions
	cmd := &cobra.Command{
		Use:   "add <ruta> (--org <id> | --personal)",
		Short: "Registra un repositorio Git en un ámbito",
		Long: `Registra el repositorio Git que contiene <ruta> en projects/<id>.yaml y en la base de datos.

El ámbito se indica siempre: --org <id> para un repositorio de una organización o --personal
para uno propio. client-ai nunca supone que un repositorio es personal. Un repositorio personal
cuyo remote pertenece a una organización se rechaza (ID-203).`,
		Example: `  client-ai project add ~/src/my-app --personal
  client-ai project add . --org acme --id api`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProjectAdd(cmd.Context(), d, cmd.OutOrStdout(), args[0], o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.org, "org", "", "organización a la que pertenece el repositorio")
	f.BoolVar(&o.personal, "personal", false, "el repositorio es personal")
	f.StringVar(&o.id, "id", "", "identificador del proyecto (por defecto, el nombre de la carpeta)")
	return cmd
}

func runProjectAdd(ctx context.Context, d Deps, out io.Writer, arg string, o addOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if o.personal == (o.org != "") {
		return errors.New("indica el ámbito con --org <id> o con --personal (solo uno); client-ai nunca supone que un repositorio es personal")
	}
	st, err := loadState(d)
	if err != nil {
		return err
	}
	if o.org != "" {
		if _, ok := st.org(o.org); !ok {
			registered := "ninguna"
			if len(st.orgs) > 0 {
				ids := make([]string, len(st.orgs))
				for i, x := range st.orgs {
					ids[i] = x.ID
				}
				registered = strings.Join(ids, ", ")
			}
			return fmt.Errorf("%s: la organización %s no existe; organizaciones registradas: %s. Créala con client-ai init --org %s",
				core.CodeUnknownOrganization, o.org, registered, o.org)
		}
	}

	dir, err := filepath.Abs(arg)
	if err != nil {
		return fmt.Errorf("no se pudo resolver la ruta %s: %w", arg, err)
	}
	if expanded, err := project.ExpandPath(arg); err == nil {
		dir = expanded
	}
	git := d.git()
	top, err := git.TopLevel(ctx, dir)
	if errors.Is(err, project.ErrNotRepository) {
		return fmt.Errorf("%s no está dentro de un repositorio Git; client-ai registra repositorios", dir)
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
			r.note("el remote origin (" + raw + ") no es un remote de red; el proyecto se identificará por su ruta.")
			raw = ""
		}
	}
	if remote != "" {
		owners := project.OrganizationsFor(remote, st.remotePatterns())
		switch {
		case o.personal && len(owners) > 0:
			return fmt.Errorf("%s: el remote %s pertenece a la organización %s; un repositorio de una organización no puede registrarse como personal. Usa --org %s",
				core.CodePersonalOrgRepo, remote, strings.Join(owners, ", "), owners[0])
		case o.org != "" && len(owners) > 0 && !contains(owners, o.org):
			return fmt.Errorf("el remote %s pertenece a la organización %s, no a %s; revisa --org",
				remote, strings.Join(owners, ", "), o.org)
		case o.org != "" && len(owners) == 0:
			r.note(fmt.Sprintf("el remote %s no coincide con ningún patrón de %s; revisa organization.remotes si debería.", remote, o.org))
		}
	}

	id := o.id
	if id == "" {
		if id = project.SuggestID(top); id == "" {
			return fmt.Errorf("no se pudo deducir un identificador de %s; indícalo con --id, por ejemplo --id my-app", filepath.Base(top))
		}
	}
	p, err := st.registry.Add(project.NewProject{ID: id, Path: top, Organization: o.org, RepositoryURL: raw})
	if err != nil {
		return err
	}
	if err := storeProject(ctx, st, p); err != nil {
		os.Remove(p.File)
		return fmt.Errorf("%w\nNo se registró el proyecto; %s no se creó", err, st.display(p.File))
	}
	fmt.Fprintf(out, "Registrado %s (%s): %s\n", p.ID, p.Scope(), st.display(p.Path))
	fmt.Fprintf(out, "Archivo    %s\n", st.display(p.File))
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
		Short: "Lista los proyectos registrados",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := loadState(d)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			projects := st.registry.List()
			if len(projects) == 0 {
				fmt.Fprintln(out, "No hay proyectos registrados. Regístralos con client-ai project add <ruta> --org <id> | --personal.")
			} else {
				w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
				fmt.Fprintln(w, "ID\tÁMBITO\tRUTA")
				for _, p := range projects {
					fmt.Fprintf(w, "%s\t%s\t%s\n", p.ID, p.Scope(), st.display(p.Path))
				}
				w.Flush()
			}
			warnDiagnostics(cmd.ErrOrStderr(), st.diags)
			return nil
		},
	}
}

func newProjectInfoCmd(d Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "info <id>",
		Short: "Muestra los datos de un proyecto registrado",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := loadState(d)
			if err != nil {
				return err
			}
			p, ok := st.registry.Get(args[0])
			if !ok {
				warnDiagnostics(cmd.ErrOrStderr(), st.diags)
				return fmt.Errorf("el proyecto %s no está registrado; consulta client-ai project list", args[0])
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			row := func(k, v string) {
				if v != "" {
					fmt.Fprintf(w, "%s\t%s\n", k, v)
				}
			}
			row("ID", p.ID)
			row("Ámbito", p.Scope())
			row("Ruta", st.display(p.Path))
			row("Remote", p.Remote)
			if cfg, _ := core.LoadConfig(st.paths.ConfigFile()); cfg != nil {
				if name, ok := cfg.Scopes[p.Scope()]; ok {
					row("Instancia", name)
				} else {
					row("Instancia", "sin asignar en config.yaml")
				}
			}
			if p.Organization != "" {
				if f, err := st.paths.ProfileFile(p.Organization); err == nil {
					row("Perfil", st.display(f))
				}
			} else if f, err := st.paths.ProfileFile(core.PersonalScope); err == nil {
				row("Perfil", st.display(f))
			}
			if p.Artifacts == "" {
				row("Artefactos", "sin decidir: se pregunta con la primera tarea")
			} else {
				row("Artefactos", p.Artifacts)
			}
			row("Tipo", p.Type)
			row("Lenguaje", p.Language)
			row("Base de datos", p.Database)
			row("Rama principal", p.DefaultBranch)
			row("Riesgo", p.Risk)
			row("Depende de", strings.Join(p.DependsOn, ", "))
			row("Pruebas", p.TestCommand)
			row("Archivo", st.display(p.File))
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
	fmt.Fprintf(w, "Aviso: hay %d problemas en la configuración; algunos proyectos pueden faltar. Revísalos con client-ai config validate.\n", len(diags))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
