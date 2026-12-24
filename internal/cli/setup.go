package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/organization"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/policy"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/shell"
)

// errCancelled means the person left the questions or said no.
var errCancelled error = cancelled{}

type cancelled struct{}

func (cancelled) Error() string {
	return i18n.T("cancelled; client-ai did not open", "cancelado; client-ai no se abrió")
}

// prompter asks on the terminal, before the screen opens.
type prompter struct {
	in  *bufio.Reader
	out io.Writer
}

// ask returns the answer without spaces around. The end of the input cancels.
func (p prompter) ask(question string) (string, error) {
	fmt.Fprint(p.out, question+": ")
	line, err := p.in.ReadString('\n')
	if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
		fmt.Fprintln(p.out)
		return "", errCancelled
	}
	return strings.TrimSpace(line), nil
}

// until repeats a question until check accepts the answer.
func (p prompter) until(question string, check func(string) error) error {
	for {
		answer, err := p.ask(question)
		if err != nil {
			return err
		}
		if err = check(answer); err == nil {
			return nil
		}
		fmt.Fprintf(p.out, "  %v\n", err)
	}
}

func (p prompter) yes(question string) (bool, error) {
	answer, err := p.ask(question + " " + i18n.T("[y/N]", "[s/N]"))
	return isYes(answer), err
}

// scopeLabel is how a scope is shown: personal, or work and its name. A
// repository of the personal scope can be for a work too.
func scopeLabel(scope, label string) string {
	if scope != core.PersonalScope {
		label = scope
	}
	if label == "" {
		return core.PersonalScope
	}
	return i18n.T("work", "trabajo") + " · " + label
}

// choose returns one of the options, by its number, its name or its label. There is no
// default: these answers open something.
func (p prompter) choose(question string, options, labels []string) (choice string, err error) {
	fmt.Fprintln(p.out, question)
	for i, l := range labels {
		fmt.Fprintf(p.out, "  %d. %s\n", i+1, l)
	}
	err = p.until(i18n.T("Number", "Número"), func(answer string) error {
		if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(options) {
			choice = options[n-1]
			return nil
		}
		for i, o := range options {
			if answer == o || answer == labels[i] {
				choice = o
				return nil
			}
		}
		return fmt.Errorf(i18n.T("Write a number from 1 to %d.", "Escribe un número del 1 al %d."), len(options))
	})
	return choice, err
}

func (p prompter) language(label string) (string, error) {
	question := "Use client-ai in Spanish? / ¿Usar client-ai en español?"
	if label != "" {
		question = label + " · " + question
	}
	answer, err := p.ask(question + " [y/N · s/N]")
	if err == nil && isYes(answer) {
		return i18n.Spanish, nil
	}
	return i18n.English, err
}

// setup asks for what is missing to open the shell in the current folder: the
// configuration, and the registration of the repository with its own language and
// what its commands can do. It writes only after the last answer, and it leaves to the session the
// problems of a configuration that exists.
func setup(ctx context.Context, d Deps, out io.Writer) error {
	paths, err := d.paths()
	if err != nil {
		return err
	}
	home, err := platform.HomeDir()
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf(i18n.T("the current folder could not be read: %w", "no se pudo leer la carpeta actual: %w"), err)
	}
	root, err := mainRepository(ctx, d.git(), dir)
	if errors.Is(err, project.ErrNotRepository) {
		return fmt.Errorf(i18n.T("%s is not inside a Git repository; open client-ai in one", "%s no está dentro de un repositorio Git; abre client-ai en uno"), dir)
	}
	if err != nil {
		return err
	}

	configure := !fileExists(paths.ConfigFile())
	st := &state{paths: paths, home: home, registry: &project.Registry{}}
	if fileExists(paths.Root) {
		if st, err = loadState(d); err != nil {
			return err
		}
	}
	if st.diags.HasErrors() {
		if configure {
			fmt.Fprint(out, st.diags.Format(home))
			return errReported
		}
		return nil
	}
	var o initOptions
	instanceDir := func(scope string) string {
		if scope == core.PersonalScope {
			return o.personalDir
		}
		return o.workDir
	}
	if !configure {
		cfg, diags := core.LoadConfig(paths.ConfigFile())
		if diags.HasErrors() {
			return nil
		}
		instanceDir = func(scope string) string {
			inst, ok := cfg.InstanceFor(scope)
			if ok && inst.ConfigDir == "" {
				return core.DefaultClaudeConfigDir(home)
			}
			return inst.ConfigDir
		}
	}
	// A remote that changed (ID-201) comes with its project.
	registered, diags, err := st.registry.Identify(ctx, d.git(), st.remotePatterns(), "", dir)
	if err != nil {
		return err
	}
	register := len(diags) > 0 && diags[0].Code == core.CodeNotRegistered
	if diags.HasErrors() && !register && registered.ID == "" {
		fmt.Fprint(out, diags.Format(home))
		return errReported
	}

	p := prompter{in: bufio.NewReader(d.In), out: out} // the same reader if it already is one
	patterns := st.remotePatterns()
	lang := ""
	if configure {
		if lang, err = p.language(""); err != nil {
			return err
		}
		i18n.Set(lang)
		if o, err = p.configuration(paths, home); err != nil {
			return err
		}
		o.language = lang
		if o.org != "" && len(o.orgRemotes) > 0 {
			patterns[o.org] = o.orgRemotes
		} else if _, ok := patterns[o.org]; o.org != "" && !ok {
			patterns[o.org] = nil
		}
	}

	scope := registered.Scope()
	var add addOptions
	if register {
		if scope, add.label, err = p.scope(ctx, d.git(), root, patterns); err != nil {
			return err
		}
		add.personal = scope == core.PersonalScope
		if !add.personal {
			add.org = scope
		}
		if add.id, err = p.projectID(st, root); err != nil {
			return err
		}
	}
	if register && scopeLabel(scope, add.label) != core.PersonalScope {
		// Before the last question: a mistake in the name would send the code
		// to another account.
		if dir := instanceDir(scope); dir != "" {
			fmt.Fprintf(out, i18n.T("%s uses the Claude Code in %s\n", "%s usa el Claude Code de %s\n"), scopeLabel(scope, add.label), shell.Reveal(st.display(dir)))
		}
	}
	profile, err := paths.ProfileFile(scope)
	if err != nil {
		return err
	}
	// A new repository always chooses. One that was already registered follows
	// its scope, which is asked once.
	speak := false
	if !register && languageOf(registered) == "" {
		values, diags := policy.LoadProfile(profile)
		_, chosen := values.Items["preferences.language"]
		speak = !chosen && !diags.HasErrors()
	}
	if (register || speak) && lang == "" { // the first answer is also that of its repository
		name := scopeLabel(scope, "")
		if register {
			name = add.id
		}
		if lang, err = p.language(name); err != nil {
			return err
		}
		i18n.Set(lang)
	}
	if register {
		add.language = lang
		if add.personal { // in an organization, its policy decides
			if add.commands, err = p.commands(ctx, d, home); err != nil {
				return err
			}
		}
	}
	if register {
		fmt.Fprintf(out, "%s\n", shell.Reveal(st.display(root)))
		ok, err := p.yes(i18n.T("Do you trust this repository? Its hooks, plugins and commands may run with your permissions",
			"¿Confías en este repositorio? Sus hooks, plugins y comandos pueden ejecutarse con tus permisos"))
		if err != nil {
			return err
		}
		if !ok {
			return errCancelled
		}
	}

	if configure {
		if err := runInit(ctx, d, io.Discard, o); err != nil {
			return err
		}
		fmt.Fprintf(out, i18n.T("Configuration saved in %s\n", "Configuración guardada en %s\n"), st.display(paths.Root))
	}
	if speak {
		if !fileExists(profile) {
			if _, err := core.CreateFile(profile, core.RenderProfile(scope)); err != nil {
				return err
			}
		}
		if err := policy.SetLanguage(profile, lang); err != nil {
			return err
		}
	}
	if register {
		return runProjectAdd(ctx, d, out, root, add)
	}
	return nil
}

// mainRepository is the folder to register: that of the repository, even from
// one of its linked worktrees, which may go away.
func mainRepository(ctx context.Context, git project.Git, dir string) (string, error) {
	top, err := git.TopLevel(ctx, dir)
	if err != nil {
		return "", err
	}
	main, err := git.MainWorktree(ctx, top)
	if err != nil {
		return "", err
	}
	// In a submodule Git answers with its internal folder, and a bare
	// repository has no working tree.
	if main, err = git.TopLevel(ctx, main); err != nil {
		return top, nil
	}
	return main, nil
}

// configuration asks what init needs.
func (p prompter) configuration(paths core.Paths, home string) (o initOptions, err error) {
	if o.claude, err = claudeExecutable(""); err != nil {
		fmt.Fprintf(p.out, "  %v\n", err)
		if err = p.until(i18n.T("Path of the Claude Code executable", "Ruta del ejecutable de Claude Code"), func(answer string) (err error) {
			if answer, err = project.ExpandPath(answer); err == nil {
				o.claude, err = claudeExecutable(answer)
			}
			return err
		}); err != nil {
			return o, err
		}
	}
	o.personalDir = core.DefaultClaudeConfigDir(home)
	question := fmt.Sprintf(i18n.T("Folder of your personal Claude Code [%s]", "Carpeta de tu Claude Code personal [%s]"), core.Diagnostic{File: o.personalDir}.Location(home))
	if err = p.until(question, func(answer string) (err error) {
		dir := o.personalDir
		if answer != "" {
			if dir, err = project.ExpandPath(answer); err != nil {
				return err
			}
		}
		if err = checkClaudeDir("--personal-config-dir", dir); err == nil {
			o.personalDir = dir
		}
		return err
	}); err != nil {
		return o, err
	}

	company, err := p.yes(i18n.T("Do you also work with repositories of a company, with another Claude Code instance?",
		"¿Trabajas también con repositorios de una empresa, con otra instancia de Claude Code?"))
	if err != nil {
		return o, err
	}
	if company {
		err = p.company(paths, &o)
	}
	return o, err
}

// commands asks what the commands of a new repository can do.
func (p prompter) commands(ctx context.Context, d Deps, home string) (*project.Commands, error) {
	c := &project.Commands{Execute: "ask"}
	if !d.sandbox().Available {
		fmt.Fprintln(p.out, i18n.T("There is no sandbox on this computer: each command will ask for your approval.",
			"En esta computadora no hay sandbox: cada comando pedirá tu aprobación."))
		return c, nil
	}
	var err error
	c.Execute, err = p.choose(i18n.T("Commands in this repository:", "Los comandos en este repositorio:"),
		[]string{"allow", "ask"}, []string{
			i18n.T("run without asking, inside the sandbox (recommended)", "se ejecutan sin preguntar, dentro del sandbox (recomendado)"),
			i18n.T("ask for each one", "preguntan cada vez")})
	if err != nil {
		return c, err
	}
	fmt.Fprintln(p.out, i18n.T("Go and Node need their caches and their package servers. Commands will be able to write in those caches, and what they leave there may be used later outside the sandbox.",
		"Go y Node necesitan sus cachés y sus servidores de paquetes. Los comandos podrán escribir en esas cachés, y lo que dejen allí puede usarse después fuera del sandbox."))
	err = p.until(i18n.T("Tools to open: go, node, both or none [none]", "Herramientas que se abren: go, node, ambas o ninguna [ninguna]"), func(answer string) error {
		chosen := &project.Commands{Execute: c.Execute}
		for _, tool := range strings.FieldsFunc(strings.ToLower(answer), func(r rune) bool { return r == ' ' || r == ',' }) {
			switch tool {
			case "none", i18n.T("none", "ninguna"):
			case "both", "ambas", "go", "node":
				if tool != "node" && len(chosen.Dirs) == 0 {
					dirs, err := goCaches(ctx, home)
					if err != nil {
						return err
					}
					chosen.Dirs = append(chosen.Dirs, dirs...)
					chosen.Hosts = append(chosen.Hosts, "proxy.golang.org", "sum.golang.org")
				}
				if tool != "go" && !slices.Contains(chosen.Dirs, "~/.npm") {
					chosen.Dirs = append(chosen.Dirs, "~/.npm")
					chosen.Hosts = append(chosen.Hosts, "registry.npmjs.org")
				}
			default:
				return fmt.Errorf(i18n.T("Unknown tool: %s.", "Herramienta desconocida: %s."), shell.Reveal(tool))
			}
		}
		c = chosen
		return nil
	})
	return c, err
}

// company asks for the organization and its instance.
func (p prompter) company(paths core.Paths, o *initOptions) error {
	exists := false
	if err := p.until(i18n.T("Identifier of the company, for example acme", "Identificador de la empresa, por ejemplo acme"), func(answer string) error {
		if err := core.ValidateID(answer); err != nil {
			return err
		}
		if answer == core.PersonalScope {
			return errors.New(i18n.T("personal is reserved for your own repositories.", "personal está reservado para tus propios repositorios."))
		}
		file, err := organization.PolicyFile(paths, answer)
		o.org, exists = answer, err == nil && fileExists(file)
		return err
	}); err != nil {
		return err
	}
	if !exists {
		if err := p.until(fmt.Sprintf(i18n.T("Remotes of its repositories, separated by spaces, for example github.com/%s/*",
			"Remotes de sus repositorios, separados por espacios, por ejemplo github.com/%s/*"), o.org), func(answer string) error {
			remotes := strings.Fields(answer)
			if len(remotes) == 0 {
				return errors.New(i18n.T("At least one is needed: it is how a repository of the company never passes as personal.",
					"Hace falta al menos uno: así un repositorio de la empresa nunca pasa por personal."))
			}
			for _, r := range remotes {
				if err := organization.ValidateRemotePattern(r); err != nil {
					return fmt.Errorf("%s: %s %s", shell.Reveal(r), err.Msg, err.Hint(o.org))
				}
			}
			o.orgRemotes = remotes
			return nil
		}); err != nil {
			return err
		}
	}
	return p.until(fmt.Sprintf(i18n.T("Folder of the Claude Code of %s (its CLAUDE_CONFIG_DIR)", "Carpeta del Claude Code de %s (su CLAUDE_CONFIG_DIR)"), o.org), func(answer string) error {
		dir, err := project.ExpandPath(answer)
		if err != nil {
			return err
		}
		if err := checkClaudeDir("--work-config-dir", dir); err != nil {
			return err
		}
		if platform.SamePath(dir, o.personalDir) {
			return errors.New(i18n.T("It is the folder of your personal instance; each scope needs its own.", "Es la carpeta de tu instancia personal; cada ámbito necesita la suya."))
		}
		o.workDir = dir
		return nil
	})
}

// goCaches asks Go for its folders, away from the repository: its go.mod could
// make Go download another version.
func goCaches(ctx context.Context, home string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "go", "env", "GOMODCACHE", "GOCACHE")
	cmd.Dir, cmd.Env = home, append(os.Environ(), "GOTOOLCHAIN=local", "GOWORK=off")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf(i18n.T("Go did not say where its caches are: %w", "Go no indicó dónde están sus cachés: %w"), err)
	}
	dirs := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n")), "\n")
	for _, dir := range dirs {
		if len(dirs) != 2 || !filepath.IsAbs(dir) {
			return nil, fmt.Errorf(i18n.T("Go did not say where its caches are: %q", "Go no indicó dónde están sus cachés: %q"), out)
		}
	}
	return dirs, nil
}

// scope asks whose the repository is, unless its remote says it. The name of a
// work is asked every time: that of an organization is its scope, and any other
// is a label of a repository that uses the personal scope.
func (p prompter) scope(ctx context.Context, git project.Git, root string, patterns map[string][]string) (scope, label string, err error) {
	raw, err := git.RemoteURL(ctx, root)
	if err != nil {
		return "", "", err
	}
	question := i18n.T("This repository is not registered. Whose is it?", "Este repositorio no está registrado. ¿De qué ámbito es?")
	if remote, err := project.NormalizeRemote(raw); err == nil {
		owners := project.OrganizationsFor(remote, patterns)
		if len(owners) == 1 {
			fmt.Fprintf(p.out, i18n.T("Its remote, %s, belongs to %s.\n", "Su remote, %s, pertenece a %s.\n"), shell.Reveal(remote), owners[0])
			return owners[0], "", nil
		}
		if len(owners) > 1 {
			scope, err = p.choose(question, owners, owners)
			return scope, "", err
		}
	}
	const work = "work"
	scope, err = p.choose(question, []string{core.PersonalScope, work}, []string{core.PersonalScope, i18n.T("work", "trabajo")})
	if err != nil || scope != work {
		return scope, "", err
	}
	err = p.until(i18n.T("Name of the work, for example acme", "Nombre del trabajo, por ejemplo acme"), func(answer string) error {
		for id := range patterns {
			if strings.EqualFold(answer, id) {
				scope, label = id, ""
				return nil
			}
		}
		scope, label = core.PersonalScope, answer
		return core.ValidateLabel(answer)
	})
	return scope, label, err
}

// projectID is the name of the folder, or another if it is taken.
func (p prompter) projectID(st *state, root string) (string, error) {
	id := project.SuggestID(root)
	free := func(id string) error {
		if err := core.ValidateID(id); err != nil {
			return err
		}
		if _, taken := st.registry.Get(id); taken {
			return fmt.Errorf(i18n.T("There is already a project %s.", "Ya hay un proyecto %s."), id)
		}
		return nil
	}
	if id != "" {
		err := free(id)
		if err == nil {
			return id, nil
		}
		fmt.Fprintln(p.out, err)
	}
	err := p.until(i18n.T("Identifier for this repository, for example my-app", "Identificador para este repositorio, por ejemplo my-app"), func(answer string) error {
		id = answer
		return free(answer)
	})
	return id, err
}

// acceptRepo asks about the settings of the repository that are wider than the
// policy. It asks again if a file changes: the warning does not show what a
// hook runs.
func acceptRepo(in io.Reader, out io.Writer, st *state, diags core.Diagnostics, accepted *string) error {
	if len(diags) == 0 {
		return nil
	}
	var key strings.Builder
	for _, x := range diags {
		data, err := os.ReadFile(x.File)
		if err != nil {
			return fmt.Errorf(i18n.T("%s could not be read: %w", "no se pudo leer %s: %w"), x.File, err)
		}
		fmt.Fprintf(&key, "%q %q\n", x.File, data)
	}
	if key.String() == *accepted {
		return nil
	}
	p := prompter{in: bufio.NewReader(in), out: out}
	ok, err := p.yes(shell.Reveal(diags.Format(st.home)) + i18n.T("Open the session with these settings?", "¿Abrir la sesión con esta configuración?"))
	if err != nil {
		return err
	}
	if !ok {
		return errCancelled
	}
	*accepted = key.String()
	return nil
}
