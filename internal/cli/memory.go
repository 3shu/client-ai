package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/memory"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/storage"
)

func newMemoryCmd(d Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: i18n.T("See and approve the memory of the project", "Consulta y aprueba la memoria del proyecto"),
		Long: i18n.T(`The memory keeps rules, decisions and architecture of the repository of the current folder. Claude
proposes and a person approves: only what is approved reaches the next sessions of the same project.`,
			`La memoria guarda reglas, decisiones y arquitectura del repositorio de la carpeta actual. Claude
propone y una persona aprueba: solo lo aprobado llega a las sesiones siguientes del mismo proyecto.`),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	var kind string
	var replaces int64
	add := &cobra.Command{
		Use:   i18n.T("add --type <type> <text>", "add --type <tipo> <texto>"),
		Short: i18n.T("Save an already confirmed memory", "Guarda una memoria ya confirmada"),
		Example: i18n.T(`  client-ai memory add --type decision "Dates are stored in UTC, because there are two time zones"
  client-ai memory add --type rule --replaces 7 "Tests use tables of cases"`,
			`  client-ai memory add --type decision "Las fechas se guardan en UTC, porque hay dos zonas"
  client-ai memory add --type regla --replaces 7 "Las pruebas usan tablas de casos"`),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := checkMemory(kind, args[0])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("replaces") && replaces < 1 {
				return errors.New(i18n.T("--replaces needs the number of a memory", "--replaces necesita el número de una memoria"))
			}
			p.Replaces = replaces
			return withMemory(cmd, d, true, func(ctx context.Context, _ *bufio.Reader, out io.Writer, s *storage.Store, x project.Project) error {
				id, err := s.AddMemory(ctx, x.Scope(), x.ID, d.now(), p)
				if err != nil {
					return err
				}
				fmt.Fprintf(out, i18n.T("%s (%s): saved #%d %s\n", "%s (%s): guardada #%d %s\n"), x.ID, x.Scope(), id, p.Kind)
				return nil
			})
		},
	}
	add.Flags().StringVar(&kind, "type", "", i18n.T("rule, decision or architecture", "regla, decision o arquitectura"))
	add.Flags().Int64Var(&replaces, "replaces", 0, i18n.T("number of the confirmed memory it replaces", "número de la memoria confirmada que reemplaza"))

	cmd.AddCommand(add, &cobra.Command{
		Use: i18n.T("search [text]", "search [texto]"),
		Short: i18n.T("Search the memory of the project; without text, show all of it",
			"Busca en la memoria del proyecto; sin texto, muestra todas"),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := strings.Join(args, " ")
			query := memory.Query(text)
			if strings.TrimSpace(text) != "" && query == "" {
				return errors.New(i18n.T("there is no word to search for: use one of three letters or more that is not very common",
					"no hay ninguna palabra que buscar: usa una de tres letras o más que no sea muy común"))
			}
			return withMemory(cmd, d, false, func(ctx context.Context, _ *bufio.Reader, out io.Writer, s *storage.Store, x project.Project) error {
				return searchMemory(ctx, out, s, x, query)
			})
		},
	}, &cobra.Command{
		Use:   "consolidate",
		Short: i18n.T("Approve or reject, one by one, the memories Claude proposed", "Aprueba o rechaza, una por una, las memorias que propuso Claude"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withMemory(cmd, d, true, func(ctx context.Context, in *bufio.Reader, out io.Writer, s *storage.Store, x project.Project) error {
				return consolidate(ctx, d, in, out, s, x)
			})
		},
	}, &cobra.Command{
		Use:   i18n.T("remove <number>", "remove <número>"),
		Short: i18n.T("Delete a memory", "Borra una memoria"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(strings.TrimPrefix(args[0], "#"), 10, 64)
			if err != nil {
				return fmt.Errorf(i18n.T("%q is not the number of a memory; see them with client-ai memory search",
					"%q no es el número de una memoria; consúltalos con client-ai memory search"), args[0])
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
		return memory.Proposal{}, errors.New(i18n.T("say with --type whether it is a rule, a decision or architecture",
			"indica con --type si es regla, decisión o arquitectura"))
	}
	text = memory.Clean(text)
	switch {
	case text == "":
		return memory.Proposal{}, errors.New(i18n.T("the text of the memory is empty", "el texto de la memoria está vacío"))
	case memory.HasSecret(text):
		return memory.Proposal{}, errors.New(i18n.T("the text seems to contain a secret: the memory does not store them",
			"el texto parece contener un secreto: la memoria no los guarda"))
	case len(text) > memory.MaxText:
		return memory.Proposal{}, fmt.Errorf(i18n.T("a memory takes up to %d bytes and this one has %d: shorten it",
			"una memoria admite hasta %d bytes y esta tiene %d: resúmela"), memory.MaxText, len(text))
	}
	return memory.Proposal{Kind: k, Text: text}, nil
}

// withMemory runs f with the memory of the project of the current folder.
func withMemory(cmd *cobra.Command, d Deps, write bool, f func(context.Context, *bufio.Reader, io.Writer, *storage.Store, project.Project) error) error {
	return withProject(cmd, d, write, func(ctx context.Context, in *bufio.Reader, out io.Writer, _ *state, s *storage.Store, p project.Project) error {
		return f(ctx, in, out, s, p)
	})
}

func stateName(s memory.State) string {
	switch s {
	case memory.Candidate:
		return i18n.T(" · to approve", " · por aprobar")
	case memory.Rejected:
		return i18n.T(" · rejected", " · rechazada")
	case memory.Replaced:
		return i18n.T(" · replaced", " · reemplazada")
	}
	return ""
}

func printEntry(out io.Writer, e memory.Entry) {
	fmt.Fprintf(out, "\n#%d %s · %s%s\n    %s\n", e.ID, e.Kind, e.Date(), stateName(e.State), e.Text)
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
		fmt.Fprintf(out, i18n.T("%s (%s): no memories\n", "%s (%s): ninguna memoria\n"), x.ID, x.Scope())
	case 1:
		fmt.Fprintf(out, i18n.T("%s (%s): 1 memory\n", "%s (%s): 1 memoria\n"), x.ID, x.Scope())
	default:
		fmt.Fprintf(out, i18n.T("%s (%s): %d memories\n", "%s (%s): %d memorias\n"), x.ID, x.Scope(), len(found))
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
		fmt.Fprintf(out, i18n.T("%s (%s): nothing to approve\n", "%s (%s): nada por aprobar\n"), x.ID, x.Scope())
		return nil
	}
	fmt.Fprintf(out, i18n.T("%s (%s): %d to approve\n", "%s (%s): %d por aprobar\n"), x.ID, x.Scope(), len(pending))
	approved, rejected := 0, 0
	gone := map[int64]bool{}                 // replaced by one approved a moment ago
	for i := len(pending) - 1; i >= 0; i-- { // the oldest first: a later one may correct it
		e := pending[i]
		fmt.Fprintf(out, i18n.T("\n#%d %s · proposed by Claude on %s\n    %s\n", "\n#%d %s · propuesta por Claude el %s\n    %s\n"), e.ID, e.Kind, e.Date(), e.Text)
		if e.Replaces != 0 && !gone[e.Replaces] {
			fmt.Fprintf(out, i18n.T("    Replaces #%d: %s\n", "    Reemplaza a #%d: %s\n"), e.Replaces, e.ReplacedText)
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
	fmt.Fprintf(out, i18n.T("\n%s; %s; %d undecided\n", "\n%s; %s; %d sin decidir\n"), count(approved, "approved", "aprobada"), count(rejected, "rejected", "rechazada"), len(pending)-approved-rejected)
	return nil
}

// ask3 repeats the question until it gets one of its answers. At the end of
// the input nothing is decided.
func ask3(in *bufio.Reader, out io.Writer) (answer byte, ended bool) {
	for {
		fmt.Fprint(out, i18n.T("[a]pprove, [r]eject, [s]kip: ", "[a]probar, [r]echazar, [s]altar: "))
		line, err := in.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "a", "approve", "aprobar":
			return 'a', false
		case "r", "reject", "rechazar":
			return 'r', false
		case "s", "skip", "saltar":
			return 's', false
		}
		if err != nil {
			return 0, true
		}
	}
}

// count joins a number and an adjective, which only Spanish makes plural.
func count(n int, en, es string) string {
	if n != 1 {
		es += "s"
	}
	return fmt.Sprintf("%d %s", n, i18n.T(en, es))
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
		if !confirm(in, out, i18n.T("Delete it? This cannot be undone", "¿Borrarla? No se puede deshacer")) {
			fmt.Fprintln(out, i18n.T("It was not deleted.", "No se borró."))
			return nil
		}
		if err := s.RemoveMemory(ctx, x.Scope(), x.ID, id); err != nil {
			return err
		}
		fmt.Fprintf(out, i18n.T("Deleted #%d\n", "Borrada #%d\n"), id)
		return nil
	}
	return fmt.Errorf(i18n.T("%s (%s) has no memory #%d; see them with client-ai memory search",
		"%s (%s) no tiene una memoria #%d; consúltalas con client-ai memory search"), x.ID, x.Scope(), id)
}

// printMemory is the line start shows when a session begins and ends.
func printMemory(ctx context.Context, out, errOut io.Writer, s *storage.Store, x project.Project) {
	confirmed, candidates, err := s.CountMemories(ctx, x.Scope(), x.ID)
	if err != nil {
		fmt.Fprintf(errOut, i18n.T("WARNING  %v\n", "AVISO  %v\n"), err)
		return
	}
	if confirmed+candidates == 0 {
		fmt.Fprintln(out, i18n.T("Memory     none", "Memoria    ninguna"))
		return
	}
	text := count(confirmed, "confirmed", "confirmada")
	if candidates > 0 {
		text += fmt.Sprintf(i18n.T("; %d to approve (client-ai memory consolidate)", "; %d por aprobar (client-ai memory consolidate)"), candidates)
	}
	fmt.Fprintf(out, i18n.T("Memory     %s\n", "Memoria    %s\n"), text)
}
