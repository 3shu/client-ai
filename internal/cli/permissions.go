package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/shell"
	"github.com/3shu/client-ai/internal/storage"
)

// asks delivers the requests that need the person. The commands already
// approved in this repository are answered here.
func (s *preparedSession) asks(ctx context.Context) <-chan *claude.Request {
	out := make(chan *claude.Request)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case r := <-s.asker.Requests():
				if c := r.Approval(); c != "" {
					// If they cannot be read, the person is asked.
					if known, err := s.store.Approvals(ctx, s.project.Scope(), s.project.ID); err == nil && slices.Contains(known, c) && r.Allow() == nil {
						continue
					}
				}
				select {
				case out <- r:
				case <-r.Done():
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}

func newPermissionsCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "permissions",
		Short: i18n.T("See the commands approved for good in the project", "Consulta los comandos aprobados para siempre en el proyecto"),
		Long: i18n.T(`Shows the commands of the repository of the current folder that the shell no longer asks about,
because you approved them. Only the exact command is approved, and only in this repository.`,
			`Muestra los comandos del repositorio de la carpeta actual que el shell ya no pregunta, porque los
aprobaste. Solo queda aprobado el comando exacto, y solo en este repositorio.`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withMemory(cmd, d, false, func(ctx context.Context, _ *bufio.Reader, out io.Writer, s *storage.Store, p project.Project) error {
				known, err := s.Approvals(ctx, p.Scope(), p.ID)
				if err != nil {
					return err
				}
				if len(known) == 0 {
					fmt.Fprintf(out, i18n.T("%s has no approved commands.\n", "%s no tiene comandos aprobados.\n"), p.ID)
				}
				for _, c := range known {
					fmt.Fprintln(out, shell.Reveal(claude.ApprovedCommand(c)))
				}
				return nil
			})
		},
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "clear",
		Short: i18n.T("Ask again about every command of the project", "Vuelve a preguntar por todos los comandos del proyecto"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withMemory(cmd, d, true, func(ctx context.Context, _ *bufio.Reader, out io.Writer, s *storage.Store, p project.Project) error {
				if err := s.ForgetApprovals(ctx, p.Scope(), p.ID); err != nil {
					return err
				}
				fmt.Fprintf(out, i18n.T("%s will ask again about its commands.\n", "%s volverá a preguntar por sus comandos.\n"), p.ID)
				return nil
			})
		},
	})
	return cmd
}
