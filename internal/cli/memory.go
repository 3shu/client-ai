package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/memory"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/storage"
)

func newMemoryCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Consulta y aprueba la memoria del proyecto",
		Long: `La memoria guarda reglas, decisiones y arquitectura del repositorio de la carpeta actual. Claude
propone y una persona aprueba: solo lo aprobado llega a las sesiones siguientes del mismo proyecto.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	var kind string
	var replaces int64
	add := &cobra.Command{
		Use:   "add --type <tipo> <texto>",
		Short: "Guarda una memoria ya confirmada",
		Example: `  client-ai memory add --type decision "Las fechas se guardan en UTC, porque hay dos zonas"
  client-ai memory add --type regla --replaces 7 "Las pruebas usan tablas de casos"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := checkMemory(kind, args[0])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("replaces") && replaces < 1 {
				return errors.New("--replaces necesita el número de una memoria")
			}
			p.Replaces = replaces
			return withMemory(cmd, d, true, func(ctx context.Context, _ *bufio.Reader, out io.Writer, s *storage.Store, x project.Project) error {
				id, err := s.AddMemory(ctx, x.Scope(), x.ID, d.now(), p)
				if err != nil {
					return err
				}
				fmt.Fprintf(out, "%s (%s): guardada #%d %s\n", x.ID, x.Scope(), id, p.Kind)
				return nil
			})
		},
	}
	add.Flags().StringVar(&kind, "type", "", "regla, decision o arquitectura")
	add.Flags().Int64Var(&replaces, "replaces", 0, "número de la memoria confirmada que reemplaza")

	cmd.AddCommand(add, &cobra.Command{
		Use:   "search [texto]",
		Short: "Busca en la memoria del proyecto; sin texto, muestra todas",
		RunE: func(cmd *cobra.Command, args []string) error {
			text := strings.Join(args, " ")
			query := memory.Query(text)
			if strings.TrimSpace(text) != "" && query == "" {
				return errors.New("no hay ninguna palabra que buscar: usa una de tres letras o más que no sea muy común")
			}
			return withMemory(cmd, d, false, func(ctx context.Context, _ *bufio.Reader, out io.Writer, s *storage.Store, x project.Project) error {
				return searchMemory(ctx, out, s, x, query)
			})
		},
	}, &cobra.Command{
		Use:   "consolidate",
		Short: "Aprueba o rechaza, una por una, las memorias que propuso Claude",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withMemory(cmd, d, true, func(ctx context.Context, in *bufio.Reader, out io.Writer, s *storage.Store, x project.Project) error {
				return consolidate(ctx, d, in, out, s, x)
			})
		},
	}, &cobra.Command{
		Use:   "remove <número>",
		Short: "Borra una memoria",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(strings.TrimPrefix(args[0], "#"), 10, 64)
			if err != nil {
				return fmt.Errorf("%q no es el número de una memoria; consúltalos con client-ai memory search", args[0])
			}
			return withMemory(cmd, d, true, func(ctx context.Context, in *bufio.Reader, out io.Writer, s *storage.Store, x project.Project) error {
				return removeMemory(ctx, in, out, s, x, id)
			})
		},
	})
	return cmd
}

func checkMemory(kind, text string) (memory.Proposal, error) {
	k, ok := memory.ParseKind(kind)
	if !ok {
		return memory.Proposal{}, errors.New("indica con --type si es regla, decisión o arquitectura")
	}
	text = memory.Clean(text)
	switch {
	case text == "":
		return memory.Proposal{}, errors.New("el texto de la memoria está vacío")
	case memory.HasSecret(text):
		return memory.Proposal{}, errors.New("el texto parece contener un secreto: la memoria no los guarda")
	case len(text) > memory.MaxText:
		return memory.Proposal{}, fmt.Errorf("una memoria admite hasta %d bytes y esta tiene %d: resúmela", memory.MaxText, len(text))
	}
	return memory.Proposal{Kind: k, Text: text}, nil
}

// withMemory runs f with the project of the current folder. Only a person
// may write: that is why it requires a terminal.
func withMemory(cmd *cobra.Command, d Deps, write bool, f func(context.Context, *bufio.Reader, io.Writer, *storage.Store, project.Project) error) error {
	if write && (!d.Interactive || d.In == nil) {
		return fmt.Errorf("memory %s necesita una terminal interactiva", cmd.Name())
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	st, err := loadState(d)
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("no se pudo leer la carpeta actual: %w", err)
	}
	out := cmd.OutOrStdout()
	var in *bufio.Reader
	if d.In != nil {
		in = bufio.NewReader(d.In) // one for all the answers: it reads ahead
	}
	p, diags, err := identify(ctx, d, st, "", dir, func(x core.Diagnostic) bool {
		return d.Interactive && in != nil && confirmRemote(in, out, x)
	})
	if err != nil {
		return err
	}
	if diags.HasErrors() {
		fmt.Fprint(cmd.ErrOrStderr(), diags.Format(st.home))
		return errReported
	}
	open := storage.OpenReadOnly
	if write {
		open = storage.Open
	}
	s, err := open(st.paths.Database())
	if err != nil {
		return err
	}
	defer s.Close()
	if write {
		err = s.Migrate(ctx)
	} else if v, verr := s.Version(ctx); verr != nil {
		err = verr
	} else if v < storage.LatestVersion() {
		err = errors.New("la base de datos es de una versión anterior: ejecuta client-ai init para actualizarla")
	}
	if err != nil {
		return err
	}
	return f(ctx, in, out, s, p)
}

var stateNames = map[memory.State]string{memory.Candidate: " · por aprobar", memory.Rejected: " · rechazada", memory.Replaced: " · reemplazada"}

func printEntry(out io.Writer, e memory.Entry) {
	fmt.Fprintf(out, "\n#%d %s · %s%s\n    %s\n", e.ID, e.Kind, e.Date(), stateNames[e.State], e.Text)
}

const maxFound = 50 // memories listed by a search

func searchMemory(ctx context.Context, out io.Writer, s *storage.Store, x project.Project, query string) error {
	var found []memory.Entry
	var err error
	if query == "" {
		found, err = s.Memories(ctx, x.Scope(), x.ID, "")
	} else {
		found, err = s.SearchMemories(ctx, x.Scope(), x.ID, "", query, maxFound)
	}
	if err != nil {
		return err
	}
	switch len(found) {
	case 0:
		fmt.Fprintf(out, "%s (%s): ninguna memoria\n", x.ID, x.Scope())
	case 1:
		fmt.Fprintf(out, "%s (%s): 1 memoria\n", x.ID, x.Scope())
	default:
		fmt.Fprintf(out, "%s (%s): %d memorias\n", x.ID, x.Scope(), len(found))
	}
	for _, e := range found {
		printEntry(out, e)
	}
	return nil
}

func consolidate(ctx context.Context, d Deps, in *bufio.Reader, out io.Writer, s *storage.Store, x project.Project) error {
	pending, err := s.Memories(ctx, x.Scope(), x.ID, memory.Candidate)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		fmt.Fprintf(out, "%s (%s): nada por aprobar\n", x.ID, x.Scope())
		return nil
	}
	fmt.Fprintf(out, "%s (%s): %d por aprobar\n", x.ID, x.Scope(), len(pending))
	approved, rejected := 0, 0
	gone := map[int64]bool{}                 // replaced by one approved a moment ago
	for i := len(pending) - 1; i >= 0; i-- { // the oldest first: a later one may correct it
		e := pending[i]
		fmt.Fprintf(out, "\n#%d %s · propuesta por Claude el %s\n    %s\n", e.ID, e.Kind, e.Date(), e.Text)
		if e.Replaces != 0 && !gone[e.Replaces] {
			fmt.Fprintf(out, "    Reemplaza a #%d: %s\n", e.Replaces, e.ReplacedText)
		}
		answer, ended := ask3(in, out)
		if ended {
			fmt.Fprintln(out)
			break
		}
		if answer == 's' {
			continue
		}
		if err := s.DecideMemory(ctx, x.Scope(), x.ID, e.ID, d.now(), answer == 'a'); err != nil {
			return err
		}
		if answer == 'a' {
			approved++
			gone[e.Replaces] = true
		} else {
			rejected++
		}
	}
	fmt.Fprintf(out, "\n%s; %s; %d sin decidir\n", plural(approved, "aprobada"), plural(rejected, "rechazada"), len(pending)-approved-rejected)
	return nil
}

// ask3 repeats the question until it gets one of its answers. At the end of
// the input nothing is decided.
func ask3(in *bufio.Reader, out io.Writer) (answer byte, ended bool) {
	for {
		fmt.Fprint(out, "[a]probar, [r]echazar, [s]altar: ")
		line, err := in.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "a", "aprobar":
			return 'a', false
		case "r", "rechazar":
			return 'r', false
		case "s", "saltar":
			return 's', false
		}
		if err != nil {
			return 0, true
		}
	}
}

func plural(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", n, word)
}

func removeMemory(ctx context.Context, in *bufio.Reader, out io.Writer, s *storage.Store, x project.Project, id int64) error {
	all, err := s.Memories(ctx, x.Scope(), x.ID, "")
	if err != nil {
		return err
	}
	for _, e := range all {
		if e.ID != id {
			continue
		}
		printEntry(out, e)
		fmt.Fprint(out, "¿Borrarla? No se puede deshacer [s/N]: ")
		line, _ := in.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "s", "si", "sí":
		default:
			fmt.Fprintln(out, "No se borró.")
			return nil
		}
		if err := s.RemoveMemory(ctx, x.Scope(), x.ID, id); err != nil {
			return err
		}
		fmt.Fprintf(out, "Borrada #%d\n", id)
		return nil
	}
	return fmt.Errorf("%s (%s) no tiene una memoria #%d; consúltalas con client-ai memory search", x.ID, x.Scope(), id)
}

// printMemory is the line start shows when a session begins and ends.
func printMemory(ctx context.Context, out, errOut io.Writer, s *storage.Store, x project.Project) {
	confirmed, candidates, err := s.CountMemories(ctx, x.Scope(), x.ID)
	if err != nil {
		fmt.Fprintf(errOut, "AVISO  %v\n", err)
		return
	}
	if confirmed+candidates == 0 {
		fmt.Fprintln(out, "Memoria    ninguna")
		return
	}
	text := plural(confirmed, "confirmada")
	if candidates > 0 {
		text += fmt.Sprintf("; %d por aprobar (client-ai memory consolidate)", candidates)
	}
	fmt.Fprintf(out, "Memoria    %s\n", text)
}
