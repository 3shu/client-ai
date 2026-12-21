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
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/policy"
)

// Exception widens a corporate limit for one project until a date
// (docs/politicas.md, "Excepciones corporativas"). Week 1 checks its
// structure; applying it is week 3.
type Exception struct {
	Project    string
	Key        string // policy path, e.g. models.allowed
	Value      *yaml.Node
	Reason     string
	ApprovedBy string
	Expires    time.Time // last valid day, local time
}

// Organization is one loaded organization layer.
type Organization struct {
	ID         string
	Name       string
	Remotes    []string // normalized patterns, e.g. github.com/acme/*
	Dir        string
	Exceptions []Exception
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
			Msg:  "No se puede leer la carpeta de organizaciones: " + err.Error(),
			Hint: "Comprueba sus permisos.",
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
				Msg:  "Archivo suelto en organizations/: " + e.Name(),
				Hint: "Cada organización es una carpeta: organizations/<id>/policy.yaml.",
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
			Msg:  "Nombre de carpeta de organización no válido: " + id,
			Hint: "Usa minúsculas, números y guiones; el nombre de la carpeta es el identificador.",
		}}
	}
	if id == core.PersonalScope {
		return nil, core.Diagnostics{{
			Code: core.CodeInvalidValue, File: dir,
			Msg:  "personal es un identificador reservado y no puede ser una organización.",
			Hint: "Renombra la carpeta con el identificador de la empresa.",
		}}
	}

	l := &loader{org: &Organization{ID: id, Dir: dir, Files: map[string]*yaml.Node{}}}
	l.unexpectedFiles(dir)

	for _, name := range core.OrganizationFiles {
		file := filepath.Join(dir, name+".yaml")
		if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
			if name == "policy" {
				l.diags = append(l.diags, core.Diagnostic{
					Code: core.CodeMissingField, File: file,
					Msg:  "Falta policy.yaml en la organización " + id + ".",
					Hint: "Créalo con schema_version: 1 y el bloque organization (id y remotes).",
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
	hint := "Claves válidas: " + strings.Join(valid, ", ") + "."
	if s := core.Suggest(k.Value, valid); s != "" {
		hint = fmt.Sprintf("¿Quisiste decir %s?", s)
	}
	l.add(core.CodeUnknownKey, file, k, "Clave desconocida: "+full, hint)
}

// unexpectedFiles reports anything in the folder besides the four files.
func (l *loader) unexpectedFiles(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		l.add(core.CodeUnreadable, dir, nil, "No se puede leer la carpeta: "+err.Error(), "Comprueba sus permisos.")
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
			hint := "Archivos válidos: " + strings.Join(valid, ", ") + "."
			if s := core.Suggest(name, valid); s != "" {
				hint = fmt.Sprintf("¿Quisiste decir %s?", s)
			}
			l.add(core.CodeUnknownKey, filepath.Join(dir, name), nil, "Archivo desconocido en la organización: "+name, hint)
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
				l.add(core.CodeWrongPlace, file, k, k.Value+" no va en "+name+".yaml.",
					"Muévelo a organizations/"+l.org.ID+"/policy.yaml.")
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
		l.add(core.CodeMissingField, file, root, "Falta el bloque organization.",
			"Añade organization con id: "+l.org.ID+" y al menos un patrón en remotes.")
	}
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.Tag == "!!null" }

func isText(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!str" && strings.TrimSpace(n.Value) != ""
}

func (l *loader) mapping(file, full string, n *yaml.Node) bool {
	if isNull(n) || n.Kind != yaml.MappingNode {
		l.add(core.CodeInvalidValue, file, n, full+" debe ser un mapa de claves.", "Escribe sus claves debajo, con sangría.")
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
				l.add(core.CodeInvalidValue, file, v, "organization.id debe ser un texto.", "Usa el nombre de la carpeta: "+l.org.ID+".")
			case v.Value != l.org.ID:
				l.add(core.CodeInvalidValue, file, v,
					fmt.Sprintf("organization.id es %s, pero la carpeta se llama %s.", v.Value, l.org.ID),
					"El identificador debe ser igual al nombre de la carpeta. Cambia uno de los dos.")
			}
		case "name":
			if !isText(v) {
				l.add(core.CodeInvalidValue, file, v, "organization.name debe ser un texto no vacío.", "Por ejemplo, name: Acme.")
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
			l.add(core.CodeMissingField, file, n, "Falta el campo obligatorio organization."+f+".",
				map[string]string{
					"id":      "Añade id: " + l.org.ID + ".",
					"remotes": "Añade al menos un patrón, por ejemplo remotes: [github.com/" + l.org.ID + "/*].",
				}[f])
		}
	}
}

func (l *loader) remotes(file string, n *yaml.Node) {
	if n.Kind != yaml.SequenceNode {
		l.add(core.CodeInvalidValue, file, n, "organization.remotes debe ser una lista de patrones.",
			"Por ejemplo, remotes: [github.com/"+l.org.ID+"/*].")
		return
	}
	if len(n.Content) == 0 {
		l.add(core.CodeMissingField, file, n, "organization.remotes está vacío.",
			"Añade al menos un patrón, por ejemplo github.com/"+l.org.ID+"/*.")
		return
	}
	for _, item := range n.Content {
		if !isText(item) {
			l.add(core.CodeInvalidValue, file, item, "Patrón de remote no válido.", "Un texto sin espacios, por ejemplo github.com/"+l.org.ID+"/*.")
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
	return "Escribe host/ruta, sin protocolo, usuario ni espacios: github.com/" + id + "/*."
}

// ValidateRemotePattern checks a pattern of organization.remotes: host/path,
// normalized, without protocol, user or spaces.
func ValidateRemotePattern(p string) *PatternError {
	switch {
	case strings.TrimSpace(p) == "" || strings.ContainsAny(p, " \t"):
		return &PatternError{"Patrón de remote no válido."}
	case strings.Contains(p, "://") || strings.Contains(p, "@"):
		return &PatternError{"El patrón de remote no está normalizado."}
	}
	return nil
}

func (l *loader) exceptions(file string, n *yaml.Node) {
	if n.Kind != yaml.SequenceNode {
		l.add(core.CodeInvalidValue, file, n, "exceptions debe ser una lista.", "Cada elemento empieza con - project: ...")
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
				fmt.Sprintf("Excepción repetida para %s y %s.", ex.Project, ex.Key),
				fmt.Sprintf("Ya hay una en la línea %d. Deja una sola.", prev.Line))
			continue
		}
		seen[id] = item
		l.org.Exceptions = append(l.org.Exceptions, ex)
	}
}

func (l *loader) exception(file, full string, n *yaml.Node) (Exception, bool) {
	var ex Exception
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
		l.add(core.CodeBadException, file, n, "Excepción incompleta en "+full+": falta "+strings.Join(missing, ", ")+".",
			"Una excepción exige project, key, value, reason, approved_by y expires.")
		return ex, false
	}

	if v := fields["project"]; !isText(v) || core.ValidateID(v.Value) != nil {
		l.add(core.CodeInvalidValue, file, v, full+".project no es un identificador de proyecto.", "Usa el id de projects/<id>.yaml, por ejemplo my-app.")
		ok = false
	} else {
		ex.Project = v.Value
	}
	for _, f := range []string{"reason", "approved_by"} {
		if v := fields[f]; !isText(v) {
			l.add(core.CodeInvalidValue, file, v, full+"."+f+" debe ser un texto no vacío.", "Explica el motivo y quién lo aprobó.")
			ok = false
		}
	}
	ex.Reason, ex.ApprovedBy = fields["reason"].Value, fields["approved_by"].Value

	expires := fields["expires"]
	if t, err := time.ParseInLocation("2006-01-02", expires.Value, time.Local); err != nil || expires.Kind != yaml.ScalarNode {
		l.add(core.CodeInvalidValue, file, expires, full+".expires no es una fecha válida.", "Usa el formato AAAA-MM-DD, por ejemplo \"2027-03-31\".")
		ok = false
	} else {
		ex.Expires = t
	}

	keyNode := fields["key"]
	if !isText(keyNode) {
		l.add(core.CodeInvalidValue, file, keyNode, full+".key debe ser una clave de policy.", "Por ejemplo, key: models.allowed.")
		return ex, false
	}
	ex.Key = strings.TrimPrefix(keyNode.Value, policy.BlockPolicy+".")
	if def, found := policy.Lookup(policy.BlockPolicy, ex.Key); found && def.Fixed {
		l.add(core.CodeBadException, file, keyNode, full+": policy."+ex.Key+" es una regla fija y no admite excepciones.",
			"Las reglas fijas valen para todos los proyectos.")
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
		return false, fmt.Errorf("%s está reservado para el ámbito personal; elige otro identificador de organización", id)
	}
	file, err := PolicyFile(paths, id)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(file); err == nil {
		return false, nil
	}
	if len(remotes) == 0 {
		return false, fmt.Errorf("falta al menos un patrón de remote para la organización %s; usa --org-remote github.com/%s/*", id, id)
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
		return false, fmt.Errorf("no se pudo generar %s: %w", file, err)
	}
	dir := filepath.Dir(file)
	dirCreated := false
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(dir, platform.SecureDirPerm); err != nil {
			return false, fmt.Errorf("no se pudo crear %s: %w", dir, err)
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
		return false, fmt.Errorf("el archivo generado no es válido:\n%w", diags)
	}
	return true, nil
}
