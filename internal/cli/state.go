package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/organization"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/project"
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
		return nil, fmt.Errorf("no existe %s; ejecuta primero client-ai init", paths.Root)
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
					Msg:  fmt.Sprintf("Excepción de policy.%s sobre un proyecto ajeno: %s está registrado en %s, no en %s.", e.Key, e.Project, p.Scope(), o.ID),
					Hint: "Corrige project en la excepción, o quítala.",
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

func (st *state) display(p string) string {
	return core.Diagnostic{File: p}.Location(st.home)
}
