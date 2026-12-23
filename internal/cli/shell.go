package cli

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/shell"
)

// newShellCmd opens the shell to try it by hand.
// ponytail: hidden and without options until client-ai alone opens the shell;
// then it goes away.
func newShellCmd(d Deps) *cobra.Command {
	return &cobra.Command{
		Use:    "shell",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			return runShell(ctx, d, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
}

func runShell(ctx context.Context, d Deps, out, errOut io.Writer) error {
	screen := d.In // the terminal itself
	if d.In != nil {
		d.In = bufio.NewReader(d.In) // one for all the answers: it reads ahead
	}
	s, err := prepareSession(ctx, d, out, errOut, startOptions{shell: true})
	if err != nil {
		return err
	}
	defer s.close()
	var notice bytes.Buffer // the screen would cover it
	s.print(ctx, &notice, &notice)

	c := claude.NewConversation(ctx, s.inst, s.root, claude.StreamArgs(s.settingsFile, s.mcpFile, s.model, claude.Agents(s.eff)))
	runErr := shell.Shell{Title: s.project.ID, Notice: notice.String(), First: s.first,
		Events: c.Events(), Requests: s.asker.Requests(), Send: c.Send, Interrupt: c.Interrupt}.Run(ctx, screen, out)
	s.asker.Close() // nobody can answer now
	if err := c.Close(); err != nil {
		fmt.Fprintf(errOut, i18n.T("WARNING  %v\n", "AVISO  %v\n"), err)
	}
	code := 0
	if runErr != nil {
		code = -1
	}
	s.finish(ctx, d, out, errOut, code, runErr)
	if runErr != nil {
		return fmt.Errorf(i18n.T("the shell failed; client-ai start still works: %w", "el shell falló; client-ai start sigue funcionando: %w"), runErr)
	}
	return nil
}
