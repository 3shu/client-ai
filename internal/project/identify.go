package project

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
)

// Identify returns the project registered as id or, when id is empty, the
// one whose repository contains dir. It contrasts path, remote and registry
// (docs/politicas.md, "Identificación del repositorio") and never assumes
// that a repository is personal: any discrepancy is an error. Only ID-201
// comes with the project, because start lets the user confirm it. patterns are
// the remote patterns of every organization; the caller must have loaded
// them without errors.
func (r *Registry) Identify(ctx context.Context, git Git, patterns map[string][]string, id, dir string) (Project, core.Diagnostics, error) {
	fail := func(code, file, msg, hint string) (Project, core.Diagnostics, error) {
		return Project{}, core.Diagnostics{{Code: code, File: file, Msg: msg, Hint: hint}}, nil
	}
	if id != "" {
		p, ok := r.Get(id)
		if !ok {
			file := filepath.Join(r.paths.ProjectsDir(), id+".yaml")
			if own := r.errorsIn(file); len(own) > 0 {
				return Project{}, own, nil
			}
			return fail(core.CodeNotRegistered, file, i18n.T("Project "+id+" is not registered.", "El proyecto "+id+" no está registrado."),
				i18n.T("See the registered ones with client-ai project list.", "Consulta los registrados con client-ai project list."))
		}
		dir = p.Path
	}

	top, err := git.TopLevel(ctx, dir)
	if errors.Is(err, ErrNotRepository) {
		return fail(core.CodeNotRegistered, dir, i18n.T("The folder is not inside a Git repository.", "La carpeta no está dentro de un repositorio Git."),
			i18n.T("Run the command inside a registered repository, or give the project by its id.",
				"Ejecuta el comando dentro de un repositorio registrado, o indica el proyecto por su id."))
	}
	if err != nil {
		return Project{}, nil, err
	}
	p, ok := r.FindByPath(top)
	if !ok {
		// A linked worktree inherits the identity of its main repository.
		main, err := git.MainWorktree(ctx, top)
		if err != nil {
			return Project{}, nil, err
		}
		p, ok = r.FindByPath(main)
	}
	switch {
	case !ok && r.broken():
		return fail(core.CodeNotRegistered, top, i18n.T("The repository is not in the registry, and there are project files with errors.",
			"El repositorio no aparece en el registro, y hay archivos de proyecto con errores."),
			i18n.T("Check them with client-ai config validate; if none is yours, register it with client-ai project add.",
				"Revísalos con client-ai config validate; si ninguno es el suyo, regístralo con client-ai project add."))
	case !ok:
		return fail(core.CodeNotRegistered, top, i18n.T("The repository is not registered.", "El repositorio no está registrado."),
			i18n.T("Register it with client-ai project add <path> --org <id> | --personal.",
				"Regístralo con client-ai project add <ruta> --org <id> | --personal."))
	case id != "" && p.ID != id:
		return fail(core.CodeNotRegistered, dir, i18n.T("project.path of "+id+" is not the root of a repository: it belongs to "+p.ID+".",
			"project.path de "+id+" no es la raíz de un repositorio: pertenece a "+p.ID+"."),
			i18n.T("Correct project.path; each project is a whole repository.", "Corrige project.path; cada proyecto es un repositorio completo."))
	}
	if d, dup := r.duplicates[platform.PathKey(p.Path)]; dup {
		return Project{}, core.Diagnostics{d}, nil
	}
	if own := r.errorsIn(p.File); len(own) > 0 {
		return Project{}, own, nil
	}

	raw, err := git.RemoteURL(ctx, top)
	if err != nil {
		return Project{}, nil, err
	}
	// As in project add, a local path is not a network remote.
	actual, err := NormalizeRemote(raw)
	if err != nil {
		actual = ""
	}
	for _, remote := range []string{actual, p.Remote} {
		if remote == "" {
			continue
		}
		owners := OrganizationsFor(remote, patterns)
		if len(owners) > 0 && !contains(owners, p.Organization) {
			return fail(core.CodePersonalOrgRepo, p.File,
				fmt.Sprintf(i18n.T("%s is registered in scope %s, but the remote %s belongs to organization %s.",
					"%s está registrado en el ámbito %s, pero el remote %s pertenece a la organización %s."), p.ID, p.Scope(), remote, strings.Join(owners, ", ")),
				i18n.T("Correct project.organization or the remote; a repository of an organization is only used in its scope.",
					"Corrige project.organization o el remote; un repositorio de una organización solo se usa en su ámbito."))
		}
	}
	if actual != p.Remote {
		_, diags, _ := fail(core.CodeRemoteMismatch, p.File,
			fmt.Sprintf(i18n.T("The remote of %s does not match the registry. Registered: %s. Current: %s.",
				"El remote de %s no coincide con el registro. Registrado: %s. Actual: %s."), p.ID, orNone(p.Remote), orNone(actual)),
			i18n.T("If the change is right, update project.repository_url in its file.",
				"Si el cambio es correcto, actualiza project.repository_url en su archivo."))
		return p, diags, nil
	}
	return p, nil, nil
}

func orNone(s string) string {
	if s == "" {
		return i18n.T("none", "ninguno")
	}
	return s
}

// errorsIn returns the errors found in one project file.
func (r *Registry) errorsIn(file string) core.Diagnostics {
	var out core.Diagnostics
	for _, d := range r.diags {
		if d.File == file && d.Severity == core.SeverityError {
			out = append(out, d)
		}
	}
	return out
}

// broken reports whether a project file was left out of the registry, or
// the folder could not be read.
func (r *Registry) broken() bool {
	kept := map[string]bool{}
	for _, p := range r.projects {
		kept[p.File] = true
	}
	for _, d := range r.diags {
		if !kept[d.File] {
			return true
		}
	}
	return false
}
