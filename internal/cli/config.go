package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/organization"
	"github.com/3shu/client-ai/internal/policy"
)

func newConfigCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: i18n.T("Check and explain the configuration in ~/.client-ai", "Comprueba y explica la configuración de ~/.client-ai"),
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "validate",
		Short: i18n.T("Check every file and show all the problems at once", "Revisa todos los archivos y muestra todos los problemas a la vez"),
		Long: i18n.T(`Checks config.yaml, the profiles, the organizations and the projects, and shows all the
problems at once. Exits with a non-zero code if there is any error.`,
			`Revisa config.yaml, los perfiles, las organizaciones y los proyectos, y muestra todos los
problemas a la vez. Termina con un código distinto de cero si hay algún error.`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := loadState(d)
			if err != nil {
				return err
			}
			diags := validateAll(st)
			printDiagnostics(cmd.OutOrStdout(), diags, st.home)
			if diags.HasErrors() {
				return errReported
			}
			return nil
		},
	}, newConfigShowCmd(d))
	return cmd
}

func newConfigShowCmd(d Deps) *cobra.Command {
	var key string
	cmd := &cobra.Command{
		Use: i18n.T("show [project]", "show [proyecto]"),
		Short: i18n.T("Show the effective policy of a project and where each value comes from",
			"Muestra la política efectiva de un proyecto y el origen de cada valor"),
		Long: i18n.T(`Combines the product, the profile, the organization and the project, and shows each effective
value with its origin, the conventions, the warnings and the hash. Without <project> it uses the
repository of the current folder. It only reads. Exits with a non-zero code if an error prevents
resolving the policy.`,
			`Combina el producto, el perfil, la organización y el proyecto, y muestra cada valor efectivo
con su origen, las convenciones, los avisos y el hash. Sin <proyecto> usa el repositorio de la
carpeta actual. Solo lee. Termina con un código distinto de cero si un error impide resolver
la política.`),
		Example: `  client-ai config show
  client-ai config show my-app --key model`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := loadState(d)
			if err != nil {
				return err
			}
			id, dir := "", ""
			if len(args) == 1 {
				id = args[0]
			} else if dir, err = os.Getwd(); err != nil {
				return fmt.Errorf(i18n.T("the current folder could not be read; give the project by its id: %w",
					"no se pudo leer la carpeta actual; indica el proyecto por su id: %w"), err)
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			p, eff, diags, err := loadEffective(ctx, d, st, id, dir, nil, nil)
			if err != nil {
				return err
			}
			if eff == nil {
				fmt.Fprint(cmd.ErrOrStderr(), diags.Format(st.home))
				return errReported
			}
			if key != "" {
				return explainKey(cmd.OutOrStdout(), eff, key)
			}
			printEffective(cmd.OutOrStdout(), st, p, eff, diags)
			return nil
		},
	}
	cmd.Flags().StringVar(&key, "key", "", i18n.T("explain a single key, for example model or limits.max_parallel_agents",
		"explica solo una clave, por ejemplo model o limits.max_parallel_agents"))
	return cmd
}

// validateAll checks every configuration file: config.yaml and its
// instances, profiles, organizations and projects. st already holds the
// problems of organizations and projects.
func validateAll(st *state) core.Diagnostics {
	var diags core.Diagnostics
	cfg, d := core.LoadConfig(st.paths.ConfigFile())
	diags = append(diags, d...)
	if cfg != nil {
		diags = append(diags, cfg.CheckOrganizations(organization.IDs(st.orgs))...)
	}
	diags = append(diags, policy.ValidateProfiles(st.paths)...)
	diags = append(diags, st.diags...)
	sortDiagnostics(diags)
	return diags
}

func sortDiagnostics(ds core.Diagnostics) {
	sort.SliceStable(ds, func(i, j int) bool {
		a, b := ds[i], ds[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
}

func printDiagnostics(w io.Writer, diags core.Diagnostics, home string) {
	if len(diags) == 0 {
		fmt.Fprintln(w, i18n.T("The configuration is valid.", "La configuración es válida."))
		return
	}
	fmt.Fprintln(w, diags.Format(home))
	errs, warns := 0, 0
	files := map[string]bool{}
	for _, d := range diags {
		files[d.File] = true
		if d.Severity == core.SeverityError {
			errs++
		} else {
			warns++
		}
	}
	fmt.Fprintf(w, i18n.T("%d errors and %d warnings in %d files.\n", "%d errores y %d avisos en %d archivos.\n"), errs, warns, len(files))
}
