package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/organization"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/project"
	"github.com/3shu/client-ai/internal/storage"
)

// errReported means the command already printed what went wrong; run only
// sets a non-zero exit code.
var errReported = errors.New("reported")

// state is the configuration the project commands read.
type state struct {
	paths    core.Paths
	home     string
	orgs     []organization.Organization
	registry *project.Registry
	// diags are the problems found while loading organizations and
	// projects; config validate shows them in full.
	diags core.Diagnostics
	// orgDiags is the part of diags that concerns organizations/.
	orgDiags core.Diagnostics
}

func loadState(d Deps) (*state, error) {
	paths, err := d.paths()
	if err != nil {
		return nil, err
	}
	home, err := platform.HomeDir()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(paths.Root); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf(i18n.T("%s does not exist; run client-ai init first", "no existe %s; ejecuta primero client-ai init"), paths.Root)
	}
	st := &state{paths: paths, home: home}
	var diags core.Diagnostics
	st.orgs, st.orgDiags = organization.LoadAll(paths)
	st.registry, diags = project.LoadRegistry(paths, organization.IDs(st.orgs))
	st.orgDiags = append(st.orgDiags, st.foreignExceptions()...)
	st.diags = append(append(st.diags, st.orgDiags...), diags...)
	return st, nil
}

// foreignExceptions reports the exceptions an organization writes for a
// project registered in another scope. A project that is not registered
// here is ignored: the same policy is copied to several computers.
func (st *state) foreignExceptions() core.Diagnostics {
	var diags core.Diagnostics
	for _, o := range st.orgs {
		for _, e := range o.Exceptions {
			if p, ok := st.registry.Get(e.Project); ok && p.Organization != o.ID {
				diags = append(diags, core.Diagnostic{
					Code: core.CodeBadException, File: e.File, Line: e.Value.Line, Col: e.Value.Column,
					Msg: fmt.Sprintf(i18n.T("Exception to policy.%s for a project of another scope: %s is registered in %s, not in %s.",
						"Excepción de policy.%s sobre un proyecto ajeno: %s está registrado en %s, no en %s."), e.Key, e.Project, p.Scope(), o.ID),
					Hint: i18n.T("Correct project in the exception, or remove it.", "Corrige project en la excepción, o quítala."),
				})
			}
		}
	}
	return diags
}

func (st *state) org(id string) (organization.Organization, bool) {
	for _, o := range st.orgs {
		if o.ID == id {
			return o, true
		}
	}
	return organization.Organization{}, false
}

func (st *state) remotePatterns() map[string][]string {
	m := map[string][]string{}
	for _, o := range st.orgs {
		m[o.ID] = o.Remotes
	}
	return m
}

// withProject runs f with the project of the current folder and the database.
// Only a person may write: that is why it requires a terminal.
func withProject(cmd *cobra.Command, d Deps, write bool, f func(context.Context, *bufio.Reader, io.Writer, *state, *storage.Store, project.Project) error) error {
	if write && (!d.Interactive || d.In == nil) {
		return fmt.Errorf(i18n.T("%s %s needs an interactive terminal", "%s %s necesita una terminal interactiva"), cmd.Parent().Name(), cmd.Name())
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
		return fmt.Errorf(i18n.T("the current folder could not be read: %w", "no se pudo leer la carpeta actual: %w"), err)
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
	var s *storage.Store
	if write {
		s, err = openMigrated(ctx, st.paths)
	} else {
		s, err = storage.OpenReadOnly(st.paths.Database())
	}
	if err != nil {
		return err
	}
	defer s.Close()
	if v, err := s.Version(ctx); err != nil {
		return err
	} else if v < storage.LatestVersion() {
		return errors.New(i18n.T("the database is from an earlier version: run client-ai init to update it",
			"la base de datos es de una versión anterior: ejecuta client-ai init para actualizarla"))
	}
	return f(ctx, in, out, st, s, p)
}

// confirm asks a question whose default answer is no.
func confirm(in *bufio.Reader, out io.Writer, question string) bool {
	fmt.Fprintf(out, "%s %s: ", question, i18n.T("[y/N]", "[s/N]"))
	line, _ := in.ReadString('\n')
	return isYes(line)
}

// isYes accepts both languages, whichever the question is in.
func isYes(answer string) bool {
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes", "s", "si", "sí":
		return true
	}
	return false
}

func (st *state) display(p string) string {
	return core.Diagnostic{File: p}.Location(st.home)
}
