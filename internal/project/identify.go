package project

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/3shu/client-ai/internal/core"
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
			return fail(core.CodeNotRegistered, file, "El proyecto "+id+" no está registrado.",
				"Consulta los registrados con client-ai project list.")
		}
		dir = p.Path
	}

	top, err := git.TopLevel(ctx, dir)
	if errors.Is(err, ErrNotRepository) {
		return fail(core.CodeNotRegistered, dir, "La carpeta no está dentro de un repositorio Git.",
			"Ejecuta el comando dentro de un repositorio registrado, o indica el proyecto por su id.")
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
		return fail(core.CodeNotRegistered, top, "El repositorio no aparece en el registro, y hay archivos de proyecto con errores.",
			"Revísalos con client-ai config validate; si ninguno es el suyo, regístralo con client-ai project add.")
	case !ok:
		return fail(core.CodeNotRegistered, top, "El repositorio no está registrado.",
			"Regístralo con client-ai project add <ruta> --org <id> | --personal.")
	case id != "" && p.ID != id:
		return fail(core.CodeNotRegistered, dir, "project.path de "+id+" no es la raíz de un repositorio: pertenece a "+p.ID+".",
			"Corrige project.path; cada proyecto es un repositorio completo.")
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
				fmt.Sprintf("%s está registrado en el ámbito %s, pero el remote %s pertenece a la organización %s.", p.ID, p.Scope(), remote, strings.Join(owners, ", ")),
				"Corrige project.organization o el remote; un repositorio de una organización solo se usa en su ámbito.")
		}
	}
	if actual != p.Remote {
		_, diags, _ := fail(core.CodeRemoteMismatch, p.File,
			fmt.Sprintf("El remote de %s no coincide con el registro. Registrado: %s. Actual: %s.", p.ID, orNone(p.Remote), orNone(actual)),
			"Si el cambio es correcto, actualiza project.repository_url en su archivo.")
		return p, diags, nil
	}
	return p, nil, nil
}

func orNone(s string) string {
	if s == "" {
		return "ninguno"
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
