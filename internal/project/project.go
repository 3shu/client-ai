// Package project holds the schema of projects/<id>.yaml and the project
// registry. The YAML files are the source of truth; SQLite keeps a copy.
package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/policy"
)

// Project is one registered repository.
type Project struct {
	ID   string
	Path string // absolute, with ~ expanded
	// Organization is the organization id; empty means personal.
	Organization string
	// Label is the name of the work a repository of the personal scope is for.
	// It is only shown: the instance, the policy and the profile are the personal ones.
	Label         string
	RepositoryURL string // as written
	Remote        string // RepositoryURL normalized; empty if absent
	Artifacts     string // repository, local or empty: not asked yet
	Type          string
	Language      string
	Database      string
	DefaultBranch string
	Risk          string
	DependsOn     []string
	TestCommand   string

	File string
	Root *yaml.Node // the parsed file, for the policy resolver
}

// Personal reports whether the project belongs to the personal scope.
func (p Project) Personal() bool { return p.Organization == "" }

// Scope returns "personal" or the organization id.
func (p Project) Scope() string {
	if p.Personal() {
		return core.PersonalScope
	}
	return p.Organization
}

var (
	topKeys     = []string{"schema_version", "project", "policy", "preferences", "conventions"}
	projectKeys = []string{"id", "path", "organization", "label", "repository_url", "artifacts",
		"type", "language", "database", "default_branch", "risk", "depends_on", "test_command"}
	artifactValues = []string{ArtifactsRepository, ArtifactsLocal}
	riskValues     = []string{"low", "medium", "high"}
)

// Registry is the set of projects under projects/.
type Registry struct {
	paths    core.Paths
	orgIDs   []string
	projects []Project // sorted by id
	diags    core.Diagnostics
	// duplicates holds the CFG-005 of each path that two projects use, by
	// platform.PathKey: only the first one is in projects.
	duplicates map[string]core.Diagnostic
}

// LoadRegistry loads every projects/*.yaml. orgIDs are the registered
// organizations, for POL-101. Invalid files are reported and left out;
// projects with errors in policy blocks are kept, so commands can still
// list them, but the diagnostics must stop a session.
func LoadRegistry(paths core.Paths, orgIDs []string) (*Registry, core.Diagnostics) {
	r := &Registry{paths: paths, orgIDs: orgIDs, duplicates: map[string]core.Diagnostic{}}
	r.load()
	return r, r.diags
}

func (r *Registry) load() {
	paths, orgIDs := r.paths, r.orgIDs
	entries, err := os.ReadDir(paths.ProjectsDir())
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		r.diags = core.Diagnostics{{
			Code: core.CodeUnreadable, File: paths.ProjectsDir(),
			Msg: i18n.T("The projects folder cannot be read: ", "No se puede leer la carpeta de proyectos: ") + err.Error(), Hint: i18n.T("Check its permissions.", "Comprueba sus permisos."),
		}}
		return
	}
	var diags core.Diagnostics
	type loaded struct {
		p        Project
		pathNode *yaml.Node
		depNodes map[string]*yaml.Node
	}
	var all []loaded
	for _, e := range entries {
		name := e.Name()
		file := filepath.Join(paths.ProjectsDir(), name)
		if strings.HasPrefix(name, ".") {
			continue
		}
		id, isYAML := strings.CutSuffix(name, ".yaml")
		if e.IsDir() || !isYAML {
			diags = append(diags, core.Diagnostic{
				Code: core.CodeWrongPlace, File: file,
				Msg:  i18n.T("Unexpected file in projects/: ", "Archivo no esperado en projects/: ") + name,
				Hint: i18n.T("Each project is a file projects/<id>.yaml.", "Cada proyecto es un archivo projects/<id>.yaml."),
			})
			continue
		}
		if err := core.ValidateID(id); err != nil {
			diags = append(diags, core.Diagnostic{
				Code: core.CodeInvalidValue, File: file,
				Msg: i18n.T("Invalid project file name: ", "Nombre de archivo de proyecto no válido: ") + name,
				Hint: i18n.T("The name is the identifier: lowercase letters, numbers and hyphens, for example my-app.yaml.",
					"El nombre es el identificador: minúsculas, números y guiones, por ejemplo my-app.yaml."),
			})
			continue
		}
		l := &fileLoader{file: file, id: id, orgIDs: orgIDs, depNodes: map[string]*yaml.Node{}}
		p, ok := l.load()
		diags = append(diags, l.diags...)
		if ok {
			all = append(all, loaded{p, l.pathNode, l.depNodes})
		}
	}

	// Cross-file rules: unique paths and dependencies in the same scope.
	byPath := map[string]loaded{}
	byID := map[string]Project{}
	for _, x := range all {
		byID[x.p.ID] = x.p
	}
	for _, x := range all {
		key := platform.PathKey(x.p.Path)
		if prev, dup := byPath[key]; dup {
			d := core.Diagnostic{
				Code: core.CodeDuplicate, File: x.p.File, Line: x.pathNode.Line, Col: x.pathNode.Column,
				Msg: fmt.Sprintf(i18n.T("Projects %s and %s use the same path: %s", "Los proyectos %s y %s usan la misma ruta: %s"), prev.p.ID, x.p.ID, x.p.Path),
				Hint: fmt.Sprintf(i18n.T("It is already at %s:%d. Each repository is registered only once.",
					"Ya está en %s:%d. Cada repositorio se registra una sola vez."),
					displayFile(prev.p.File), prev.pathNode.Line),
			}
			r.duplicates[key] = d
			diags = append(diags, d)
			continue
		}
		byPath[key] = x
		for _, dep := range x.p.DependsOn {
			n := x.depNodes[dep]
			other, found := byID[dep]
			switch {
			case dep == x.p.ID:
				diags = append(diags, core.Diagnostic{Code: core.CodeInvalidValue, File: x.p.File, Line: n.Line, Col: n.Column,
					Msg: i18n.T("project.depends_on: the project depends on itself.", "project.depends_on: el proyecto depende de sí mismo."), Hint: i18n.T("Remove "+dep+" from the list.", "Quita "+dep+" de la lista.")})
			case !found:
				diags = append(diags, core.Diagnostic{Code: core.CodeInvalidValue, File: x.p.File, Line: n.Line, Col: n.Column,
					Msg: i18n.T("project.depends_on: project "+dep+" is not registered.", "project.depends_on: el proyecto "+dep+" no está registrado."), Hint: i18n.T("Register it with client-ai project add or remove it from the list.",
						"Regístralo con client-ai project add o quítalo de la lista.")})
			case other.Scope() != x.p.Scope():
				diags = append(diags, core.Diagnostic{Code: core.CodeInvalidValue, File: x.p.File, Line: n.Line, Col: n.Column,
					Msg:  fmt.Sprintf(i18n.T("project.depends_on: %s belongs to %s and %s to %s.", "project.depends_on: %s pertenece a %s y %s a %s."), dep, other.Scope(), x.p.ID, x.p.Scope()),
					Hint: i18n.T("A project can only depend on projects of the same scope.", "Solo se puede depender de proyectos del mismo ámbito.")})
			}
		}
		r.projects = append(r.projects, x.p)
	}
	sort.Slice(r.projects, func(i, j int) bool { return r.projects[i].ID < r.projects[j].ID })
	r.diags = diags
}

// List returns the projects sorted by id.
func (r *Registry) List() []Project { return append([]Project(nil), r.projects...) }

// Get returns the project with id.
func (r *Registry) Get(id string) (Project, bool) {
	for _, p := range r.projects {
		if p.ID == id {
			return p, true
		}
	}
	return Project{}, false
}

// FindByPath returns the project registered at dir.
func (r *Registry) FindByPath(dir string) (Project, bool) {
	key := platform.PathKey(dir)
	for _, p := range r.projects {
		if platform.PathKey(p.Path) == key {
			return p, true
		}
	}
	return Project{}, false
}

func displayFile(file string) string {
	if home, err := platform.HomeDir(); err == nil {
		return core.Diagnostic{File: file}.Location(home)
	}
	return file
}

// ExpandPath turns ~ or ~/x into an absolute path under the home directory.
func ExpandPath(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := platform.HomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, p[1:]), nil
	}
	if strings.HasPrefix(p, "~") {
		return "", errors.New(i18n.T("~user paths are not supported; write the full path", "no se admiten rutas ~usuario; escribe la ruta completa"))
	}
	if !filepath.IsAbs(p) {
		return "", errors.New(i18n.T("the path is not absolute", "la ruta no es absoluta"))
	}
	return filepath.Clean(p), nil
}

type fileLoader struct {
	file     string
	id       string
	orgIDs   []string
	diags    core.Diagnostics
	pathNode *yaml.Node
	depNodes map[string]*yaml.Node
}

func (l *fileLoader) add(code string, n *yaml.Node, msg, hint string) {
	d := core.Diagnostic{Code: code, File: l.file, Msg: msg, Hint: hint}
	if n != nil {
		d.Line, d.Col = n.Line, n.Column
	}
	l.diags = append(l.diags, d)
}

func (l *fileLoader) unknown(k *yaml.Node, full string, valid []string) {
	hint := i18n.T("Valid keys: ", "Claves válidas: ") + strings.Join(valid, ", ") + "."
	if s := core.Suggest(k.Value, valid); s != "" {
		hint = fmt.Sprintf(i18n.T("Did you mean %s?", "¿Quisiste decir %s?"), s)
	}
	l.add(core.CodeUnknownKey, k, i18n.T("Unknown key: ", "Clave desconocida: ")+full, hint)
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.Tag == "!!null" }

func isText(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!str" && strings.TrimSpace(n.Value) != ""
}

// load returns the project and whether it is usable (identity complete).
func (l *fileLoader) load() (Project, bool) {
	root, diags := core.LoadYAML(l.file)
	l.diags = append(l.diags, diags...)
	if root == nil {
		return Project{}, false
	}
	p := Project{File: l.file, Root: root}
	scope := policy.Scope{Layer: policy.LayerProject}
	identityOK := false
	hasProject := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		switch {
		case k.Value == "schema_version":
		case k.Value == "project":
			hasProject = true
			identityOK = l.project(&p, v)
		case policy.IsBlock(k.Value):
			l.diags = append(l.diags, policy.ValidateBlock(l.file, scope, k, v)...)
		default:
			l.unknown(k, k.Value, topKeys)
		}
	}
	if !hasProject {
		l.add(core.CodeMissingField, root, i18n.T("The project block is missing.", "Falta el bloque project."), i18n.T("Register the repository with client-ai project add.", "Registra el repositorio con client-ai project add."))
	}
	return p, identityOK
}

// project parses the project block; it returns false if id, path or
// organization are missing or invalid.
func (l *fileLoader) project(p *Project, n *yaml.Node) bool {
	if isNull(n) || n.Kind != yaml.MappingNode {
		l.add(core.CodeInvalidValue, n, i18n.T("project must be a mapping of keys.", "project debe ser un mapa de claves."), i18n.T("Write its keys below it, indented.", "Escribe sus claves debajo, con sangría."))
		return false
	}
	ok := true
	var labelNode *yaml.Node
	seen := map[string]bool{}
	text := func(full string, v *yaml.Node, dst *string) {
		if !isText(v) {
			l.add(core.CodeInvalidValue, v, full+i18n.T(" must be a non-empty text.", " debe ser un texto no vacío."), i18n.T("Remove the key if you do not use it.", "Quita la clave si no la usas."))
			return
		}
		*dst = v.Value
	}
	enum := func(full string, v *yaml.Node, values []string, dst *string) {
		if !isText(v) || !contains(values, v.Value) {
			l.add(core.CodeInvalidValue, v, i18n.T("Invalid value in ", "Valor no admitido en ")+full+".", i18n.T("Accepted values: ", "Valores aceptados: ")+strings.Join(values, ", ")+".")
			return
		}
		*dst = v.Value
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		full := "project." + k.Value
		seen[k.Value] = true
		switch k.Value {
		case "id":
			switch {
			case !isText(v):
				l.add(core.CodeInvalidValue, v, i18n.T("project.id must be a text.", "project.id debe ser un texto."), i18n.T("Use the name of the file: ", "Usa el nombre del archivo: ")+l.id+".")
				ok = false
			case v.Value != l.id:
				l.add(core.CodeInvalidValue, v, fmt.Sprintf(i18n.T("project.id is %s, but the file is called %s.yaml.", "project.id es %s, pero el archivo se llama %s.yaml."), v.Value, l.id),
					i18n.T("The identifier must be the same as the name of the file. Change one of the two.",
						"El identificador debe ser igual al nombre del archivo. Cambia uno de los dos."))
				ok = false
			default:
				p.ID = v.Value
			}
		case "path":
			l.pathNode = v
			if !l.path(p, v) {
				ok = false
			}
		case "organization":
			switch {
			case isNull(v):
				p.Organization = ""
			case !isText(v):
				l.add(core.CodeInvalidValue, v, i18n.T("project.organization must be an identifier or null.", "project.organization debe ser un identificador o null."), i18n.T("Use null for a personal project.", "Usa null para un proyecto personal."))
				ok = false
			case v.Value == core.PersonalScope:
				l.add(core.CodeInvalidValue, v, i18n.T("project.organization cannot be personal.", "project.organization no puede ser personal."), i18n.T("Use organization: null for a personal project.", "Usa organization: null para un proyecto personal."))
				ok = false
			case !contains(l.orgIDs, v.Value):
				registered := i18n.T("none", "ninguna")
				if len(l.orgIDs) > 0 {
					registered = strings.Join(l.orgIDs, ", ")
				}
				l.add(core.CodeUnknownOrganization, v, i18n.T("Organization "+v.Value+" does not exist.", "La organización "+v.Value+" no existe."), i18n.T("Registered organizations: ", "Organizaciones registradas: ")+registered+".")
				ok = false
			default:
				p.Organization = v.Value
			}
		case "label":
			text(full, v, &p.Label)
			labelNode = v
		case "repository_url":
			if !isText(v) {
				l.add(core.CodeInvalidValue, v, i18n.T("project.repository_url must be a text.", "project.repository_url debe ser un texto."), i18n.T("For example, git@github.com:acme/my-app.git.", "Por ejemplo, git@github.com:acme/my-app.git."))
				continue
			}
			norm, err := NormalizeRemote(v.Value)
			if err != nil {
				l.add(core.CodeInvalidValue, v, i18n.T("project.repository_url is not a valid remote: ", "project.repository_url no es un remote válido: ")+err.Error(),
					i18n.T("Use the URL of `git remote get-url origin`, for example git@github.com:acme/my-app.git.",
						"Usa la URL de `git remote get-url origin`, por ejemplo git@github.com:acme/my-app.git."))
				continue
			}
			p.RepositoryURL, p.Remote = v.Value, norm
		case "artifacts":
			enum(full, v, artifactValues, &p.Artifacts)
		case "risk":
			enum(full, v, riskValues, &p.Risk)
		case "type":
			text(full, v, &p.Type)
		case "language":
			text(full, v, &p.Language)
		case "database":
			text(full, v, &p.Database)
		case "default_branch":
			text(full, v, &p.DefaultBranch)
		case "test_command":
			text(full, v, &p.TestCommand)
		case "depends_on":
			if v.Kind != yaml.SequenceNode {
				l.add(core.CodeInvalidValue, v, i18n.T("project.depends_on must be a list of projects.", "project.depends_on debe ser una lista de proyectos."), i18n.T("For example, depends_on: [project-b].", "Por ejemplo, depends_on: [project-b]."))
				continue
			}
			for _, item := range v.Content {
				if !isText(item) || core.ValidateID(item.Value) != nil {
					l.add(core.CodeInvalidValue, item, i18n.T("project.depends_on contains an invalid identifier.", "project.depends_on contiene un identificador no válido."), i18n.T("Use the id of another registered project.", "Usa el id de otro proyecto registrado."))
					continue
				}
				p.DependsOn = append(p.DependsOn, item.Value)
				l.depNodes[item.Value] = item
			}
		default:
			l.unknown(k, full, projectKeys)
		}
	}
	if p.Label != "" {
		if err := l.checkLabel(*p); err != nil {
			l.add(core.CodeInvalidValue, labelNode, i18n.T("Invalid value in ", "Valor no admitido en ")+"project.label.", err.Error())
			p.Label = ""
		}
	}
	for _, f := range []string{"id", "path", "organization"} {
		if !seen[f] {
			hint := map[string]string{
				"id":   i18n.T("Add id: ", "Añade id: ") + l.id + ".",
				"path": i18n.T("Add the absolute path of the repository.", "Añade la ruta absoluta del repositorio."),
				"organization": i18n.T("Add the identifier of the organization, or null if it is personal.",
					"Añade el identificador de la organización, o null si es personal."),
			}[f]
			l.add(core.CodeMissingField, n, i18n.T("The required field project."+f+" is missing.", "Falta el campo obligatorio project."+f+"."), hint)
			ok = false
		}
	}
	return ok
}

// checkLabel keeps a name from hiding which instance the project uses.
func (l *fileLoader) checkLabel(p Project) error {
	if p.Organization != "" {
		return errors.New(i18n.T("The project already shows the name of its organization; remove the key.", "El proyecto ya muestra el nombre de su organización; quita la clave."))
	}
	for _, id := range l.orgIDs {
		if strings.EqualFold(id, p.Label) {
			return fmt.Errorf(i18n.T("%s is an organization and this project is personal; use another name.", "%s es una organización y este proyecto es personal; usa otro nombre."), id)
		}
	}
	return core.ValidateLabel(p.Label)
}

func (l *fileLoader) path(p *Project, v *yaml.Node) bool {
	if !isText(v) {
		l.add(core.CodeInvalidValue, v, i18n.T("project.path must be a path.", "project.path debe ser una ruta."), i18n.T("Write the absolute path of the repository.", "Escribe la ruta absoluta del repositorio."))
		return false
	}
	abs, err := ExpandPath(v.Value)
	if err != nil {
		l.add(core.CodeInvalidValue, v, i18n.T("project.path is not valid: ", "project.path no es válida: ")+err.Error(), i18n.T("Write the absolute path of the repository, or one that begins with ~/.",
			"Escribe la ruta absoluta del repositorio, o una que empiece por ~/."))
		return false
	}
	info, err := os.Stat(abs)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		l.add(core.CodeInvalidValue, v, i18n.T("project.path does not exist: ", "project.path no existe: ")+abs, i18n.T("Correct the path if you moved the repository, or remove the project with client-ai rmp "+l.id+".",
			"Corrige la ruta si moviste el repositorio, o quita el proyecto con client-ai rmp "+l.id+"."))
		return false
	case err != nil:
		l.add(core.CodeInvalidValue, v, i18n.T("project.path cannot be checked: ", "No se puede comprobar project.path: ")+err.Error(), i18n.T("Check the permissions of the path.", "Revisa los permisos de la ruta."))
		return false
	case !info.IsDir():
		l.add(core.CodeInvalidValue, v, i18n.T("project.path is not a directory: ", "project.path no es un directorio: ")+abs, i18n.T("Give the root folder of the repository.", "Indica la carpeta raíz del repositorio."))
		return false
	}
	p.Path = abs
	return true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// NewProject is what `project add` registers.
type NewProject struct {
	ID            string
	Path          string // absolute
	Organization  string // empty means personal
	Label         string // optional, only if personal
	RepositoryURL string // optional; credentials are stripped before writing
	Language      string // of the conversation; "" leaves the one of the profile
	Commands      *Commands
}

// Commands is what the commands of a repository can do. It is written whole,
// also what is empty, so that nothing comes from the profile.
type Commands struct {
	Execute string
	Dirs    []string // caches of the tools
	Hosts   []string
}

type fileProject struct {
	ID            string  `yaml:"id"`
	Path          string  `yaml:"path"`
	Organization  *string `yaml:"organization"`
	Label         string  `yaml:"label,omitempty"`
	RepositoryURL string  `yaml:"repository_url,omitempty"`
}

type fileDoc struct {
	SchemaVersion int               `yaml:"schema_version"`
	Project       fileProject       `yaml:"project"`
	Preferences   map[string]string `yaml:"preferences,omitempty"`
	Policy        map[string]any    `yaml:"policy,omitempty"`
}

// Add writes projects/<id>.yaml and adds the project to the registry. It
// never overwrites a file. The caller decides the organization; Add only
// checks that it exists.
func (r *Registry) Add(np NewProject) (Project, error) {
	if err := core.ValidateID(np.ID); err != nil {
		return Project{}, err
	}
	if prev, ok := r.Get(np.ID); ok {
		return Project{}, fmt.Errorf(i18n.T("%s: there is already a project with the id %s in %s; choose another id with --id",
			"%s: ya hay un proyecto con el id %s en %s; elige otro id con --id"), core.CodeDuplicate, np.ID, prev.Path)
	}
	if !filepath.IsAbs(np.Path) {
		return Project{}, fmt.Errorf(i18n.T("the path %q is not absolute", "la ruta %q no es absoluta"), np.Path)
	}
	info, err := os.Stat(np.Path)
	if err != nil {
		return Project{}, fmt.Errorf(i18n.T("%s cannot be used: %w", "no se puede usar %s: %w"), np.Path, err)
	}
	if !info.IsDir() {
		return Project{}, fmt.Errorf(i18n.T("%s is not a directory", "%s no es un directorio"), np.Path)
	}
	if prev, ok := r.FindByPath(np.Path); ok {
		return Project{}, fmt.Errorf(i18n.T("%s: %s is already registered as %s; see client-ai project info %s",
			"%s: %s ya está registrado como %s; consulta client-ai project info %s"), core.CodeDuplicate, np.Path, prev.ID, prev.ID)
	}
	var org *string
	if np.Organization != "" {
		if !contains(r.orgIDs, np.Organization) {
			registered := i18n.T("none", "ninguna")
			if len(r.orgIDs) > 0 {
				registered = strings.Join(r.orgIDs, ", ")
			}
			return Project{}, fmt.Errorf(i18n.T("%s: organization %s does not exist; registered organizations: %s",
				"%s: la organización %s no existe; organizaciones registradas: %s"), core.CodeUnknownOrganization, np.Organization, registered)
		}
		org = &np.Organization
	}
	url := ""
	if np.RepositoryURL != "" {
		url = StripCredentials(np.RepositoryURL)
		if _, err := NormalizeRemote(url); err != nil {
			return Project{}, fmt.Errorf(i18n.T("the remote is not valid: %w", "el remote no es válido: %w"), err)
		}
	}

	file, err := r.paths.ProjectFile(np.ID)
	if err != nil {
		return Project{}, err
	}
	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	doc := fileDoc{SchemaVersion: core.SchemaVersion, Project: fileProject{ID: np.ID, Path: filepath.Clean(np.Path), Organization: org, Label: np.Label, RepositoryURL: url}}
	if np.Language != "" {
		doc.Preferences = map[string]string{"language": np.Language}
	}
	if c := np.Commands; c != nil {
		doc.Policy = map[string]any{
			"permissions": map[string]string{"execute": c.Execute},
			"workspace":   map[string][]string{"additional_directories": append([]string{}, c.Dirs...)},
			"network":     map[string][]string{"allowed_hosts": append([]string{}, c.Hosts...)},
		}
	}
	if err := enc.Encode(doc); err != nil {
		return Project{}, fmt.Errorf(i18n.T("%s could not be generated: %w", "no se pudo generar %s: %w"), file, err)
	}
	if err := enc.Close(); err != nil {
		return Project{}, fmt.Errorf(i18n.T("%s could not be generated: %w", "no se pudo generar %s: %w"), file, err)
	}
	if err := os.MkdirAll(r.paths.ProjectsDir(), platform.SecureDirPerm); err != nil {
		return Project{}, fmt.Errorf(i18n.T("%s could not be created: %w", "no se pudo crear %s: %w"), r.paths.ProjectsDir(), err)
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, platform.SecureFilePerm)
	if errors.Is(err, fs.ErrExist) {
		return Project{}, fmt.Errorf(i18n.T("%s: %s already exists; it is not overwritten", "%s: %s ya existe; no se sobrescribe"), core.CodeDuplicate, file)
	}
	if err != nil {
		return Project{}, fmt.Errorf(i18n.T("%s could not be created: %w", "no se pudo crear %s: %w"), file, err)
	}
	_, werr := f.WriteString(buf.String())
	cerr := f.Close()
	if werr != nil || cerr != nil {
		os.Remove(file)
		return Project{}, fmt.Errorf(i18n.T("%s could not be written: %w", "no se pudo escribir %s: %w"), file, errors.Join(werr, cerr))
	}

	// Read it back with the same rules as any other file.
	l := &fileLoader{file: file, id: np.ID, orgIDs: r.orgIDs, depNodes: map[string]*yaml.Node{}}
	p, ok := l.load()
	if !ok || l.diags.HasErrors() {
		os.Remove(file)
		return Project{}, fmt.Errorf(i18n.T("the generated file is not valid:\n%w", "el archivo generado no es válido:\n%w"), l.diags)
	}
	r.projects = append(r.projects, p)
	sort.Slice(r.projects, func(i, j int) bool { return r.projects[i].ID < r.projects[j].ID })
	return p, nil
}
