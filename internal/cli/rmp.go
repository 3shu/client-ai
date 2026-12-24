package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/storage"
)

func newRmpCmd(d Deps) *cobra.Command {
	return &cobra.Command{
		Use:   "rmp <id>",
		Short: i18n.T("Remove a project from client-ai, not its repository", "Quita un proyecto de client-ai, no su repositorio"),
		Long: i18n.T(`Removes projects/<id>.yaml and its copy in the database, also when the folder of the project no longer exists.

The repository is not touched. The sessions, the tasks and the memory of the project stay in the
database: they come back if you register a project with the same identifier in the same scope.
The commands you approved are forgotten.`,
			`Quita projects/<id>.yaml y su copia en la base de datos, también si la carpeta del proyecto ya no existe.

El repositorio no se toca. Las sesiones, las tareas y la memoria del proyecto se quedan en la base
de datos: vuelven si registras un proyecto con el mismo identificador en el mismo ámbito.
Los comandos que aprobaste se olvidan.`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return removeProject(cmd.Context(), d, cmd.OutOrStdout(), args[0])
		},
	}
}

func removeProject(ctx context.Context, d Deps, out io.Writer, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := core.ValidateID(id); err != nil {
		return err
	}
	st, err := loadState(d)
	if err != nil {
		return err
	}
	file, err := st.paths.ProjectFile(id)
	if err != nil {
		return err
	}
	p, usable := st.registry.Get(id)
	if !usable && !slices.Contains(leftovers(ctx, st), id) {
		return fmt.Errorf(i18n.T("project %s is not registered; see client-ai project list", "el proyecto %s no está registrado; consulta client-ai project list"), id)
	}
	var needed []string
	for _, other := range st.registry.List() {
		if other.ID != id && slices.Contains(other.DependsOn, id) {
			needed = append(needed, other.ID)
		}
	}
	if len(needed) > 0 {
		return fmt.Errorf(i18n.T("%s depends on %s; remove it first from depends_on in projects/", "%s depende de %s; quítalo antes de depends_on en projects/"), strings.Join(needed, ", "), id)
	}
	if !d.Interactive || d.In == nil {
		return errors.New(i18n.T("removing a project needs your confirmation in a terminal", "quitar un proyecto necesita tu confirmación en una terminal"))
	}
	if usable {
		fmt.Fprintf(out, "%s (%s)  %s\n", id, scopeLabel(p.Scope(), p.Label), st.display(p.Path))
	} else {
		fmt.Fprintf(out, i18n.T("%s (not usable)\n", "%s (no se puede usar)\n"), id)
	}
	if !confirm(bufio.NewReader(d.In), out, i18n.T("Remove it from client-ai? The repository is not touched", "¿Quitarlo de client-ai? El repositorio no se toca")) {
		fmt.Fprintln(out, i18n.T("It was not removed.", "No se quitó."))
		return nil
	}
	// The file is the source of truth and goes last: if something fails, the
	// project is still listed and the command can be repeated.
	if fileExists(st.paths.Database()) {
		s, err := openMigrated(ctx, st.paths)
		if err != nil {
			return err
		}
		defer s.Close()
		if err := s.DeleteProject(ctx, id); err != nil {
			return err
		}
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf(i18n.T("%s could not be removed: %w", "no se pudo quitar %s: %w"), st.display(file), err)
	}
	fmt.Fprintf(out, i18n.T("Removed %s.\n", "Quitado %s.\n"), id)
	return nil
}

// leftovers are the projects that are not usable: a file with errors, or a copy
// in the database without its file.
func leftovers(ctx context.Context, st *state) []string {
	if ctx == nil {
		ctx = context.Background()
	}
	var ids []string
	entries, _ := os.ReadDir(st.paths.ProjectsDir())
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".yaml"); ok && !e.IsDir() && core.ValidateID(id) == nil {
			ids = append(ids, id)
		}
	}
	// Without the database there are still the files; doctor reports its problems.
	if s, err := storage.OpenReadOnly(st.paths.Database()); err == nil {
		defer s.Close()
		stored, _ := s.ListProjects(ctx)
		for _, p := range stored {
			ids = append(ids, p.ID)
		}
	}
	slices.Sort(ids)
	return slices.DeleteFunc(slices.Compact(ids), func(id string) bool {
		_, usable := st.registry.Get(id)
		return usable
	})
}
