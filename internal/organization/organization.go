// Package organization loads organizations/<id>/*.yaml. The four files of
// an organization form one layer; each key belongs to exactly one file.
package organization

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/policy"
)

// Organization is one loaded organization layer.
type Organization struct {
	ID         string
	Name       string
	Remotes    []string // normalized patterns, e.g. github.com/acme/*
	Dir        string
	Exceptions []policy.Exception
	// Files holds the parsed top-level mapping of each file present,
	// keyed by "policy", "security", "models" or "workflows".
	Files map[string]*yaml.Node
}

var (
	policyFileKeys  = []string{"schema_version", "organization", "policy", "conventions", "exceptions"}
	otherFileKeys   = []string{"schema_version", "policy"}
	orgFields       = []string{"id", "name", "remotes"}
	exceptionFields = []string{"project", "key", "value", "reason", "approved_by", "expires"}
)

// LoadAll loads every organization under organizations/, sorted by id.
// A missing organizations/ directory means no organizations.
func LoadAll(paths core.Paths) ([]Organization, core.Diagnostics) {
	entries, err := os.ReadDir(paths.OrganizationsDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, core.Diagnostics{{
			Code: core.CodeUnreadable, File: paths.OrganizationsDir(),
			Msg:  i18n.T("The organizations folder cannot be read: ", "No se puede leer la carpeta de organizaciones: ") + err.Error(),
			Hint: i18n.T("Check its permissions.", "Comprueba sus permisos."),
		}}
	}
	var orgs []Organization
	var diags core.Diagnostics
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(paths.OrganizationsDir(), e.Name())
		if !e.IsDir() {
			diags = append(diags, core.Diagnostic{
				Code: core.CodeWrongPlace, File: full,
				Msg: i18n.T("Loose file in organizations/: ", "Archivo suelto en organizations/: ") + e.Name(),
				Hint: i18n.T("Each organization is a folder: organizations/<id>/policy.yaml.",
					"Cada organización es una carpeta: organizations/<id>/policy.yaml."),
			})
			continue
		}
		org, d := Load(paths, e.Name())
		diags = append(diags, d...)
		if org != nil {
			orgs = append(orgs, *org)
		}
	}
	return orgs, diags
}

// IDs returns the ids of orgs, in order.
func IDs(orgs []Organization) []string {
	ids := make([]string, len(orgs))
	for i, o := range orgs {
		ids[i] = o.ID
	}
	return ids
}

// Load reads organizations/<id>/. The result is nil when the folder name
// is not a valid id or policy.yaml cannot be parsed.
func Load(paths core.Paths, id string) (*Organization, core.Diagnostics) {
	dir := filepath.Join(paths.OrganizationsDir(), id)
	if err := core.ValidateID(id); err != nil {
		return nil, core.Diagnostics{{
			Code: core.CodeInvalidValue, File: dir,
			Msg: i18n.T("Invalid organization folder name: ", "Nombre de carpeta de organización no válido: ") + id,
			Hint: i18n.T("Use lowercase letters, numbers and hyphens; the name of the folder is the identifier.",
				"Usa minúsculas, números y guiones; el nombre de la carpeta es el identificador."),
		}}
	}
	if id == core.PersonalScope {
		return nil, core.Diagnostics{{
			Code: core.CodeInvalidValue, File: dir,
			Msg: i18n.T("personal is a reserved identifier and cannot be an organization.",
				"personal es un identificador reservado y no puede ser una organización."),
			Hint: i18n.T("Rename the folder with the identifier of the company.", "Renombra la carpeta con el identificador de la empresa."),
		}}
	}

	l := &loader{org: &Organization{ID: id, Dir: dir, Files: map[string]*yaml.Node{}}}
	l.unexpectedFiles(dir)

	for _, name := range core.OrganizationFiles {
		file := filepath.Join(dir, name+".yaml")
		// Lstat: a broken link is an error, not an absent policy.
		if _, err := os.Lstat(file); errors.Is(err, fs.ErrNotExist) {
			if name == "policy" {
				l.diags = append(l.diags, core.Diagnostic{
					Code: core.CodeMissingField, File: file,
					Msg: i18n.T("policy.yaml is missing in organization ", "Falta policy.yaml en la organización ") + id + ".",
					Hint: i18n.T("Create it with schema_version: 1 and the organization block (id and remotes).",
						"Créalo con schema_version: 1 y el bloque organization (id y remotes)."),
				})
			}
			continue
		}
		root, d := core.LoadYAML(file)
		l.diags = append(l.diags, d...)
		if root == nil {
			if name == "policy" {
				return nil, l.diags
			}
			continue
		}
		l.org.Files[name] = root
		l.file(name, file, root)
	}
	if _, ok := l.org.Files["policy"]; !ok {
		return nil, l.diags
	}
	return l.org, l.diags
}

type loader struct {
	org   *Organization
	diags core.Diagnostics
}

func (l *loader) add(code, file string, n *yaml.Node, msg, hint string) {
	d := core.Diagnostic{Code: code, File: file, Msg: msg, Hint: hint}
	if n != nil {
		d.Line, d.Col = n.Line, n.Column
	}
	l.diags = append(l.diags, d)
}

func (l *loader) unknown(file string, k *yaml.Node, full string, valid []string) {
	hint := i18n.T("Valid keys: ", "Claves válidas: ") + strings.Join(valid, ", ") + "."
	if s := core.Suggest(k.Value, valid); s != "" {
		hint = fmt.Sprintf(i18n.T("Did you mean %s?", "¿Quisiste decir %s?"), s)
	}
	l.add(core.CodeUnknownKey, file, k, i18n.T("Unknown key: ", "Clave desconocida: ")+full, hint)
}

// unexpectedFiles reports anything in the folder besides the four files.
func (l *loader) unexpectedFiles(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		l.add(core.CodeUnreadable, dir, nil, i18n.T("The folder cannot be read: ", "No se puede leer la carpeta: ")+err.Error(), i18n.T("Check its permissions.", "Comprueba sus permisos."))
		return
	}
	valid := make([]string, len(core.OrganizationFiles))
	for i, n := range core.OrganizationFiles {
		valid[i] = n + ".yaml"
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		ok := !e.IsDir()
		if ok {
			ok = false
			for _, v := range valid {
				if name == v {
					ok = true
				}
			}
		}
		if !ok {
			hint := i18n.T("Valid files: ", "Archivos válidos: ") + strings.Join(valid, ", ") + "."
			if s := core.Suggest(name, valid); s != "" {
				hint = fmt.Sprintf(i18n.T("Did you mean %s?", "¿Quisiste decir %s?"), s)
			}
			l.add(core.CodeUnknownKey, filepath.Join(dir, name), nil, i18n.T("Unknown file in the organization: ", "Archivo desconocido en la organización: ")+name, hint)
		}
	}
}

func (l *loader) file(name, file string, root *yaml.Node) {
	scope := policy.Scope{Layer: policy.LayerOrganization, OrgFile: name}
	valid := otherFileKeys
	if name == "policy" {
		valid = policyFileKeys
	}
	hasOrg := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		switch {
		case k.Value == "schema_version":
		case policy.IsBlock(k.Value):
			l.diags = append(l.diags, policy.ValidateBlock(file, scope, k, v)...)
		case k.Value == "organization" || k.Value == "exceptions":
			if name != "policy" {
				l.add(core.CodeWrongPlace, file, k, k.Value+i18n.T(" does not go in ", " no va en ")+name+".yaml.",
					i18n.T("Move it to organizations/", "Muévelo a organizations/")+l.org.ID+"/policy.yaml.")
				continue
			}
			if k.Value == "organization" {
				hasOrg = true
				l.organization(file, v)
			} else {
				l.exceptions(file, v)
			}
		default:
			l.unknown(file, k, k.Value, valid)
		}
	}
	if name == "policy" && !hasOrg {
		l.add(core.CodeMissingField, file, root, i18n.T("The organization block is missing.", "Falta el bloque organization."),
			i18n.T("Add organization with id: "+l.org.ID+" and at least one pattern in remotes.",
				"Añade organization con id: "+l.org.ID+" y al menos un patrón en remotes."))
	}
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.Tag == "!!null" }

func isText(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!str" && strings.TrimSpace(n.Value) != ""
}

func (l *loader) mapping(file, full string, n *yaml.Node) bool {
	if isNull(n) || n.Kind != yaml.MappingNode {
		l.add(core.CodeInvalidValue, file, n, full+i18n.T(" must be a mapping of keys.", " debe ser un mapa de claves."), i18n.T("Write its keys below it, indented.", "Escribe sus claves debajo, con sangría."))
		return false
	}
	return true
}

func (l *loader) organization(file string, n *yaml.Node) {
	if !l.mapping(file, "organization", n) {
		return
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		seen[k.Value] = true
		switch k.Value {
		case "id":
			switch {
			case !isText(v):
				l.add(core.CodeInvalidValue, file, v, i18n.T("organization.id must be a text.", "organization.id debe ser un texto."), i18n.T("Use the name of the folder: ", "Usa el nombre de la carpeta: ")+l.org.ID+".")
			case v.Value != l.org.ID:
				l.add(core.CodeInvalidValue, file, v,
					fmt.Sprintf(i18n.T("organization.id is %s, but the folder is called %s.", "organization.id es %s, pero la carpeta se llama %s."), v.Value, l.org.ID),
					i18n.T("The identifier must be the same as the name of the folder. Change one of the two.",
						"El identificador debe ser igual al nombre de la carpeta. Cambia uno de los dos."))
			}
		case "name":
			if !isText(v) {
				l.add(core.CodeInvalidValue, file, v, i18n.T("organization.name must be a non-empty text.", "organization.name debe ser un texto no vacío."), i18n.T("For example, name: Acme.", "Por ejemplo, name: Acme."))
				continue
			}
			l.org.Name = v.Value
		case "remotes":
			l.remotes(file, v)
		default:
			l.unknown(file, k, "organization."+k.Value, orgFields)
		}
	}
	for _, f := range []string{"id", "remotes"} {
		if !seen[f] {
			l.add(core.CodeMissingField, file, n, i18n.T("The required field organization."+f+" is missing.", "Falta el campo obligatorio organization."+f+"."),
				map[string]string{
					"id": i18n.T("Add id: ", "Añade id: ") + l.org.ID + ".",
					"remotes": i18n.T("Add at least one pattern, for example remotes: [github.com/",
						"Añade al menos un patrón, por ejemplo remotes: [github.com/") + l.org.ID + "/*].",
				}[f])
		}
	}
}

func (l *loader) remotes(file string, n *yaml.Node) {
	if n.Kind != yaml.SequenceNode {
		l.add(core.CodeInvalidValue, file, n, i18n.T("organization.remotes must be a list of patterns.", "organization.remotes debe ser una lista de patrones."),
			i18n.T("For example, remotes: [github.com/", "Por ejemplo, remotes: [github.com/")+l.org.ID+"/*].")
		return
	}
	if len(n.Content) == 0 {
		l.add(core.CodeMissingField, file, n, i18n.T("organization.remotes is empty.", "organization.remotes está vacío."),
			i18n.T("Add at least one pattern, for example github.com/", "Añade al menos un patrón, por ejemplo github.com/")+l.org.ID+"/*.")
		return
	}
	for _, item := range n.Content {
		if !isText(item) {
			l.add(core.CodeInvalidValue, file, item, i18n.T("Invalid remote pattern.", "Patrón de remote no válido."), i18n.T("A text without spaces, for example github.com/", "Un texto sin espacios, por ejemplo github.com/")+l.org.ID+"/*.")
			continue
		}
		if err := ValidateRemotePattern(item.Value); err != nil {
			l.add(core.CodeInvalidValue, file, item, err.Msg, err.Hint(l.org.ID))
			continue
		}
		l.org.Remotes = append(l.org.Remotes, strings.TrimSuffix(item.Value, ".git"))
	}
}

// PatternError explains why a remote pattern is not valid.
type PatternError struct{ Msg string }

func (e *PatternError) Error() string { return e.Msg }

// Hint suggests a valid pattern for organization id.
func (e *PatternError) Hint(id string) string {
	return i18n.T("Write host/path, without protocol, user or spaces: github.com/",
		"Escribe host/ruta, sin protocolo, usuario ni espacios: github.com/") + id + "/*."
}

// ValidateRemotePattern checks a pattern of organization.remotes: host/path,
// normalized, without protocol, user or spaces.
func ValidateRemotePattern(p string) *PatternError {
	switch {
	case strings.TrimSpace(p) == "" || strings.ContainsAny(p, " \t"):
		return &PatternError{i18n.T("Invalid remote pattern.", "Patrón de remote no válido.")}
	case strings.Contains(p, "://") || strings.Contains(p, "@"):
		return &PatternError{i18n.T("The remote pattern is not normalized.", "El patrón de remote no está normalizado.")}
	}
	return nil
}

func (l *loader) exceptions(file string, n *yaml.Node) {
	if n.Kind != yaml.SequenceNode {
		l.add(core.CodeInvalidValue, file, n, i18n.T("exceptions must be a list.", "exceptions debe ser una lista."), i18n.T("Each item begins with - project: ...", "Cada elemento empieza con - project: ..."))
		return
	}
	seen := map[string]*yaml.Node{}
	for i, item := range n.Content {
		full := fmt.Sprintf("exceptions[%d]", i)
		if !l.mapping(file, full, item) {
			continue
		}
		ex, ok := l.exception(file, full, item)
		if !ok {
			continue
		}
		id := ex.Project + " " + ex.Key
		if prev, dup := seen[id]; dup {
			l.add(core.CodeDuplicate, file, item,
				fmt.Sprintf(i18n.T("Repeated exception for %s and %s.", "Excepción repetida para %s y %s."), ex.Project, ex.Key),
				fmt.Sprintf(i18n.T("There is already one at line %d. Keep only one.", "Ya hay una en la línea %d. Deja una sola."), prev.Line))
			continue
		}
		seen[id] = item
		l.org.Exceptions = append(l.org.Exceptions, ex)
	}
}

func (l *loader) exception(file, full string, n *yaml.Node) (policy.Exception, bool) {
	ex := policy.Exception{File: file}
	ok := true
	fields := map[string]*yaml.Node{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if !contains(exceptionFields, k.Value) {
			l.unknown(file, k, full+"."+k.Value, exceptionFields)
			ok = false
			continue
		}
		fields[k.Value] = v
	}
	var missing []string
	for _, f := range exceptionFields {
		if v, has := fields[f]; !has || isNull(v) {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		l.add(core.CodeBadException, file, n, i18n.T("Incomplete exception in "+full+": missing "+strings.Join(missing, ", ")+".", "Excepción incompleta en "+full+": falta "+strings.Join(missing, ", ")+"."),
			i18n.T("An exception requires project, key, value, reason, approved_by and expires.",
				"Una excepción exige project, key, value, reason, approved_by y expires."))
		return ex, false
	}

	if v := fields["project"]; !isText(v) || core.ValidateID(v.Value) != nil {
		l.add(core.CodeInvalidValue, file, v, full+i18n.T(".project is not a project identifier.", ".project no es un identificador de proyecto."), i18n.T("Use the id of projects/<id>.yaml, for example my-app.", "Usa el id de projects/<id>.yaml, por ejemplo my-app."))
		ok = false
	} else {
		ex.Project = v.Value
	}
	for _, f := range []string{"reason", "approved_by"} {
		if v := fields[f]; !isText(v) {
			l.add(core.CodeInvalidValue, file, v, full+"."+f+i18n.T(" must be a non-empty text.", " debe ser un texto no vacío."), i18n.T("Explain the reason and who approved it.", "Explica el motivo y quién lo aprobó."))
			ok = false
		}
	}
	ex.Reason, ex.ApprovedBy = fields["reason"].Value, fields["approved_by"].Value

	expires := fields["expires"]
	if t, err := time.ParseInLocation("2006-01-02", expires.Value, time.Local); err != nil || expires.Kind != yaml.ScalarNode {
		l.add(core.CodeInvalidValue, file, expires, full+i18n.T(".expires is not a valid date.", ".expires no es una fecha válida."), i18n.T("Use the format YYYY-MM-DD, for example \"2027-03-31\".", "Usa el formato AAAA-MM-DD, por ejemplo \"2027-03-31\"."))
		ok = false
	} else {
		ex.Expires = t
	}

	keyNode := fields["key"]
	if !isText(keyNode) {
		l.add(core.CodeInvalidValue, file, keyNode, full+i18n.T(".key must be a policy key.", ".key debe ser una clave de policy."), i18n.T("For example, key: models.allowed.", "Por ejemplo, key: models.allowed."))
		return ex, false
	}
	ex.Key = strings.TrimPrefix(keyNode.Value, policy.BlockPolicy+".")
	if def, found := policy.Lookup(policy.BlockPolicy, ex.Key); found && def.Fixed {
		l.add(core.CodeBadException, file, keyNode, full+": policy."+ex.Key+i18n.T(" is a fixed rule and does not accept exceptions.",
			" es una regla fija y no admite excepciones."),
			i18n.T("Fixed rules apply to every project.", "Las reglas fijas valen para todos los proyectos."))
		return ex, false
	}
	vd := policy.ValidateValue(file, policy.BlockPolicy, ex.Key, keyNode, fields["value"])
	l.diags = append(l.diags, vd...)
	if len(vd) > 0 {
		return ex, false
	}
	ex.Value = fields["value"]
	return ex, ok
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// PolicyFile returns organizations/<id>/policy.yaml.
func PolicyFile(paths core.Paths, id string) (string, error) {
	return paths.OrganizationFile(id, "policy")
}

type newOrgDoc struct {
	SchemaVersion int        `yaml:"schema_version"`
	Organization  newOrgInfo `yaml:"organization"`
}

type newOrgInfo struct {
	ID      string   `yaml:"id"`
	Name    string   `yaml:"name,omitempty"`
	Remotes []string `yaml:"remotes"`
}

// Create writes organizations/<id>/policy.yaml with the organization block
// only; the other three files are optional. It never overwrites: if the
// file exists it returns false and changes nothing. The new file is read
// back with the same rules as any other, and removed if it is not valid.
func Create(paths core.Paths, id, name string, remotes []string) (bool, error) {
	if err := core.ValidateID(id); err != nil {
		return false, err
	}
	if id == core.PersonalScope {
		return false, fmt.Errorf(i18n.T("%s is reserved for the personal scope; choose another organization identifier",
			"%s está reservado para el ámbito personal; elige otro identificador de organización"), id)
	}
	file, err := PolicyFile(paths, id)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(file); err == nil {
		return false, nil
	}
	if len(remotes) == 0 {
		return false, fmt.Errorf(i18n.T("at least one remote pattern is missing for organization %s; use --org-remote github.com/%s/*",
			"falta al menos un patrón de remote para la organización %s; usa --org-remote github.com/%s/*"), id, id)
	}
	for _, r := range remotes {
		if perr := ValidateRemotePattern(r); perr != nil {
			return false, fmt.Errorf("--org-remote %q: %s %s", r, perr.Msg, perr.Hint(id))
		}
	}
	data, err := core.EncodeYAML(newOrgDoc{
		SchemaVersion: core.SchemaVersion,
		Organization:  newOrgInfo{ID: id, Name: name, Remotes: remotes},
	})
	if err != nil {
		return false, fmt.Errorf(i18n.T("%s could not be generated: %w", "no se pudo generar %s: %w"), file, err)
	}
	dir := filepath.Dir(file)
	dirCreated := false
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := platform.MkdirPrivate(dir); err != nil {
			return false, fmt.Errorf(i18n.T("%s could not be created: %w", "no se pudo crear %s: %w"), dir, err)
		}
		dirCreated = true
	}
	created, err := core.CreateFile(file, data)
	if err != nil || !created {
		return false, err
	}
	if _, diags := Load(paths, id); diags.HasErrors() {
		os.Remove(file)
		if dirCreated {
			os.Remove(dir)
		}
		return false, fmt.Errorf(i18n.T("the generated file is not valid:\n%w", "el archivo generado no es válido:\n%w"), diags)
	}
	return true, nil
}
