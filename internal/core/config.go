package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/security"
)

// PersonalScope is the scope of repositories that belong to no organization.
const PersonalScope = "personal"

// DefaultLogRetentionDays applies when config.yaml does not set logs.retention_days.
const DefaultLogRetentionDays = 90

// ClaudeInstance is one configured installation of Claude Code.
type ClaudeInstance struct {
	Name       string
	Executable string // absolute path
	// ConfigDir is the absolute CLAUDE_CONFIG_DIR. Empty means Claude's
	// default directory, and the inherited CLAUDE_CONFIG_DIR is removed.
	ConfigDir string
}

// Config is ~/.client-ai/config.yaml. It holds installation settings only;
// it is not a policy layer.
type Config struct {
	File             string
	Instances        map[string]ClaudeInstance
	Scopes           map[string]string // scope ("personal" or an organization id) -> instance name
	LogRetentionDays int
	// Language is used outside a scope; each scope has its own in its profile.
	Language string
	// Labels are the names the shell shows for the organizations, by their id.
	Labels map[string]string

	scopesNode *yaml.Node
	scopeKeys  map[string]*yaml.Node
}

// InstanceFor returns the instance assigned to scope.
func (c *Config) InstanceFor(scope string) (ClaudeInstance, bool) {
	name, ok := c.Scopes[scope]
	if !ok {
		return ClaudeInstance{}, false
	}
	inst, ok := c.Instances[name]
	return inst, ok
}

// DefaultClaudeConfigDir is the directory Claude Code uses when
// CLAUDE_CONFIG_DIR is not set.
func DefaultClaudeConfigDir(home string) string {
	return filepath.Join(home, ".claude")
}

var (
	configTopKeys      = []string{"schema_version", "language", "labels", "claude", "logs"}
	configClaudeKeys   = []string{"instances", "scopes"}
	configInstanceKeys = []string{"executable", "config_dir"}
	configLogsKeys     = []string{"retention_days"}
)

// LoadConfig reads and statically validates config.yaml: paths must be
// absolute and exist, every scope needs its own instance, and no two
// instances may share a configuration directory. It only stats the Claude
// directories; it never writes to them. The returned Config is nil only
// when the file could not be parsed; with errors it may be incomplete.
func LoadConfig(path string) (*Config, Diagnostics) {
	root, diags := LoadYAML(path)
	if root == nil {
		return nil, diags
	}
	l := &configLoader{file: path, diags: diags}
	c := &Config{
		File:             path,
		Instances:        map[string]ClaudeInstance{},
		Scopes:           map[string]string{},
		Labels:           map[string]string{},
		LogRetentionDays: DefaultLogRetentionDays,
		Language:         i18n.English,
		scopeKeys:        map[string]*yaml.Node{},
	}

	hasClaude := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		switch k.Value {
		case "schema_version":
			// checked by LoadYAML
		case "language":
			l.language(c, v)
		case "labels":
			l.labels(c, v)
		case "claude":
			hasClaude = true
			l.claude(c, v)
		case "logs":
			l.logs(c, v)
		case "policy", "preferences", "conventions":
			l.add(CodeWrongPlace, k, i18n.T("config.yaml only holds settings of the installation; it does not accept ",
				"config.yaml solo guarda ajustes de la instalación; no admite ")+k.Value+".",
				i18n.T("Write it in profiles/<profile>.yaml, in organizations/<id>/ or in projects/<id>.yaml.",
					"Escríbelo en profiles/<perfil>.yaml, en organizations/<id>/ o en projects/<id>.yaml."))
		default:
			l.unknown(k, "", configTopKeys)
		}
	}
	if !hasClaude {
		l.add(CodeMissingField, root, i18n.T("The claude block is missing.", "Falta el bloque claude."),
			i18n.T("Register the Claude Code instances with client-ai init.", "Registra las instancias de Claude Code con client-ai init."))
	}
	return c, l.diags
}

// CheckOrganizations reports organizations without an instance (CFG-008)
// and scopes that name an unknown organization (CFG-003).
func (c *Config) CheckOrganizations(orgIDs []string) Diagnostics {
	l := &configLoader{file: c.File}
	known := map[string]bool{}
	for _, id := range orgIDs {
		known[id] = true
		if _, ok := c.Scopes[id]; !ok && c.scopesNode != nil {
			l.add(CodeMissingField, c.scopesNode, i18n.T("claude.scopes."+id+" is missing: organization "+id+" has no Claude Code instance.",
				"Falta claude.scopes."+id+": la organización "+id+" no tiene instancia de Claude Code."),
				i18n.T("Assign it its own instance, for example ", "Asígnale su propia instancia, por ejemplo ")+id+": work.")
		}
	}
	scopes := make([]string, 0, len(c.scopeKeys))
	for s := range c.scopeKeys {
		scopes = append(scopes, s)
	}
	sort.Strings(scopes)
	for _, s := range scopes {
		if s == PersonalScope || known[s] {
			continue
		}
		registered := i18n.T("none", "ninguna")
		if len(orgIDs) > 0 {
			registered = strings.Join(orgIDs, ", ")
		}
		l.add(CodeInvalidValue, c.scopeKeys[s], i18n.T("claude.scopes."+s+": organization "+s+" does not exist.", "claude.scopes."+s+": la organización "+s+" no existe."),
			i18n.T("Registered organizations: ", "Organizaciones registradas: ")+registered+".")
	}
	return l.diags
}

type configLoader struct {
	file  string
	diags Diagnostics
}

func (l *configLoader) add(code string, n *yaml.Node, msg, hint string) {
	l.diags = append(l.diags, Diagnostic{Code: code, File: l.file, Line: n.Line, Col: n.Column, Msg: msg, Hint: hint})
}

func (l *configLoader) unknown(k *yaml.Node, prefix string, valid []string) {
	full := k.Value
	if prefix != "" {
		full = prefix + "." + k.Value
	}
	hint := i18n.T("Valid keys: ", "Claves válidas: ") + strings.Join(valid, ", ") + "."
	if s := Suggest(k.Value, valid); s != "" {
		hint = fmt.Sprintf(i18n.T("Did you mean %s?", "¿Quisiste decir %s?"), s)
	}
	l.add(CodeUnknownKey, k, i18n.T("Unknown key: ", "Clave desconocida: ")+full, hint)
}

func (l *configLoader) mapping(full string, n *yaml.Node) bool {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		l.add(CodeInvalidValue, n, full+i18n.T(" does not accept a null value.", " no admite un valor nulo."), i18n.T("Write its keys below it, indented.", "Escribe sus claves debajo, con sangría."))
		return false
	}
	if n.Kind != yaml.MappingNode {
		l.add(CodeInvalidValue, n, full+i18n.T(" must be a mapping of keys.", " debe ser un mapa de claves."), i18n.T("Write its keys below it, indented.", "Escribe sus claves debajo, con sangría."))
		return false
	}
	return true
}

func (l *configLoader) claude(c *Config, n *yaml.Node) {
	if !l.mapping("claude", n) {
		return
	}
	var instances, scopes *yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		switch k.Value {
		case "instances":
			instances = v
			l.instances(c, v)
		case "scopes":
			scopes = v
			c.scopesNode = k
		default:
			l.unknown(k, "claude", configClaudeKeys)
		}
	}
	if instances == nil {
		l.add(CodeMissingField, n, i18n.T("claude.instances is missing.", "Falta claude.instances."), i18n.T("Register at least the personal instance and the work one.", "Registra al menos la instancia personal y la de trabajo."))
	}
	if scopes == nil {
		l.add(CodeMissingField, n, i18n.T("claude.scopes is missing.", "Falta claude.scopes."), i18n.T("Assign an instance to each scope, for example personal: personal.",
			"Asigna una instancia a cada ámbito, por ejemplo personal: personal."))
	} else {
		l.scopes(c, scopes)
	}
}

func (l *configLoader) instances(c *Config, n *yaml.Node) {
	if !l.mapping("claude.instances", n) {
		return
	}
	if len(n.Content) == 0 {
		l.add(CodeMissingField, n, i18n.T("claude.instances is empty.", "claude.instances está vacío."), i18n.T("Register at least the personal instance and the work one.", "Registra al menos la instancia personal y la de trabajo."))
		return
	}
	home, homeErr := platform.HomeDir()

	type seenDir struct {
		instance string
	}
	dirs := map[string]seenDir{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		full := "claude.instances." + k.Value
		if err := ValidateID(k.Value); err != nil {
			l.add(CodeInvalidValue, k, i18n.T("Invalid instance name: ", "Nombre de instancia no válido: ")+k.Value,
				i18n.T("Use lowercase letters, numbers and hyphens, for example personal or work.",
					"Usa minúsculas, números y guiones, por ejemplo personal o work."))
			continue
		}
		if !l.mapping(full, v) {
			continue
		}
		inst := ClaudeInstance{Name: k.Value}
		var dirNode *yaml.Node
		hasExec, dirOK := false, true
		for j := 0; j+1 < len(v.Content); j += 2 {
			fk, fv := v.Content[j], v.Content[j+1]
			switch fk.Value {
			case "executable":
				hasExec = true
				if p, ok := l.absPath(full+".executable", fv); ok {
					l.checkExecutable(full+".executable", fv, p)
					inst.Executable = p
				}
			case "config_dir":
				dirNode = fv
				p, ok := l.absPath(full+".config_dir", fv)
				dirOK = ok && l.checkDir(full+".config_dir", fv, p)
				inst.ConfigDir = p
			default:
				l.unknown(fk, full, configInstanceKeys)
			}
		}
		if !hasExec {
			l.add(CodeMissingField, k, i18n.T("The required field "+full+".executable is missing.", "Falta el campo obligatorio "+full+".executable."),
				i18n.T("Write the absolute path of the Claude Code executable.", "Escribe la ruta absoluta del ejecutable de Claude Code."))
		}
		c.Instances[inst.Name] = inst

		// Two instances with the same directory are one instance in disguise.
		if !dirOK {
			continue
		}
		dir := inst.ConfigDir
		if dir == "" {
			if homeErr != nil {
				continue
			}
			dir = DefaultClaudeConfigDir(home)
		}
		if prev, ok := dirs[platform.PathKey(dir)]; ok {
			at := k
			if dirNode != nil {
				at = dirNode
			}
			l.add(CodeDuplicate, at,
				fmt.Sprintf(i18n.T("Instances %s and %s use the same configuration directory: %s", "Las instancias %s y %s usan el mismo directorio de configuración: %s"), prev.instance, inst.Name, dir),
				i18n.T("Each scope needs its own instance: use a different config_dir in each one.",
					"Cada ámbito necesita su propia instancia: usa un config_dir distinto en cada una."))
			continue
		}
		dirs[platform.PathKey(dir)] = seenDir{instance: inst.Name}
	}
}

// absPath checks that n is an absolute path written in full.
func (l *configLoader) absPath(full string, n *yaml.Node) (string, bool) {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" || strings.TrimSpace(n.Value) == "" {
		l.add(CodeInvalidValue, n, full+i18n.T(" must be an absolute path.", " debe ser una ruta absoluta."), i18n.T("Write the full path, for example /usr/local/bin/claude.", "Escribe la ruta completa, por ejemplo /usr/local/bin/claude."))
		return "", false
	}
	if strings.HasPrefix(n.Value, "~") {
		l.add(CodeInvalidValue, n, full+i18n.T(" uses ~: ", " usa ~: ")+security.Redact(n.Value),
			i18n.T("Write the full path, without ~. A program does not expand ~ as the shell does.",
				"Escribe la ruta completa, sin ~. Un programa no expande ~ como la shell."))
		return "", false
	}
	if !filepath.IsAbs(n.Value) {
		l.add(CodeInvalidValue, n, full+i18n.T(" is not an absolute path: ", " no es una ruta absoluta: ")+security.Redact(n.Value),
			i18n.T("Write the full path from the root.", "Escribe la ruta completa desde la raíz."))
		return "", false
	}
	return filepath.Clean(n.Value), true
}

func (l *configLoader) checkExecutable(full string, n *yaml.Node, p string) {
	info, err := os.Stat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		l.add(CodeInvalidValue, n, full+i18n.T(": the executable does not exist: ", ": el ejecutable no existe: ")+p,
			i18n.T("Check the path with `type claude` or `which claude`.", "Comprueba la ruta con `type claude` o `which claude`."))
	case err != nil:
		l.add(CodeInvalidValue, n, full+i18n.T(": the executable cannot be checked: ", ": no se puede comprobar el ejecutable: ")+err.Error(), i18n.T("Check the permissions of the path.", "Revisa los permisos de la ruta."))
	case !platform.IsExecutable(p, info):
		l.add(CodeInvalidValue, n, full+i18n.T(": it is not an executable file: ", ": no es un archivo ejecutable: ")+p,
			i18n.T("Give the Claude Code executable, not a folder or a file without execute permission.",
				"Indica el ejecutable de Claude Code, no una carpeta ni un archivo sin permiso de ejecución."))
	}
}

func (l *configLoader) checkDir(full string, n *yaml.Node, p string) bool {
	info, err := os.Stat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		l.add(CodeInvalidValue, n, full+i18n.T(": the directory does not exist: ", ": el directorio no existe: ")+p,
			i18n.T("Open that Claude Code instance once to create it, or correct the path. Compare it with `claude auth status`.",
				"Abre esa instancia de Claude Code una vez para crearlo, o corrige la ruta. Compárala con `claude auth status`."))
		return false
	case err != nil:
		l.add(CodeInvalidValue, n, full+i18n.T(": the directory cannot be checked: ", ": no se puede comprobar el directorio: ")+err.Error(), i18n.T("Check the permissions of the path.", "Revisa los permisos de la ruta."))
		return false
	case !info.IsDir():
		l.add(CodeInvalidValue, n, full+i18n.T(": it is not a directory: ", ": no es un directorio: ")+p, i18n.T("Give the configuration directory of that instance.", "Indica el directorio de configuración de esa instancia."))
		return false
	}
	return true
}

func (l *configLoader) scopes(c *Config, n *yaml.Node) {
	if !l.mapping("claude.scopes", n) {
		return
	}
	names := make([]string, 0, len(c.Instances))
	for name := range c.Instances {
		names = append(names, name)
	}
	sort.Strings(names)

	usedBy := map[string]string{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		full := "claude.scopes." + k.Value
		if err := ValidateID(k.Value); err != nil {
			l.add(CodeInvalidValue, k, i18n.T("Invalid scope: ", "Ámbito no válido: ")+k.Value, i18n.T("Use personal or the identifier of an organization.", "Usa personal o el identificador de una organización."))
			continue
		}
		c.scopeKeys[k.Value] = k
		if v.Kind != yaml.ScalarNode || v.Tag != "!!str" {
			l.add(CodeInvalidValue, v, full+i18n.T(" must be the name of an instance.", " debe ser el nombre de una instancia."), i18n.T("Registered instances: ", "Instancias registradas: ")+strings.Join(names, ", ")+".")
			continue
		}
		if _, ok := c.Instances[v.Value]; !ok {
			l.add(CodeInvalidValue, v, i18n.T(full+": instance "+v.Value+" does not exist.", full+": la instancia "+v.Value+" no existe."), i18n.T("Registered instances: ", "Instancias registradas: ")+strings.Join(names, ", ")+".")
			continue
		}
		if prev, ok := usedBy[v.Value]; ok {
			l.add(CodeDuplicate, v, fmt.Sprintf(i18n.T("Scopes %s and %s use the same instance: %s", "Los ámbitos %s y %s usan la misma instancia: %s"), prev, k.Value, v.Value),
				i18n.T("Each scope uses its own Claude Code instance; nothing is shared between them.",
					"Cada ámbito usa su propia instancia de Claude Code; nada se comparte entre ellos."))
			continue
		}
		usedBy[v.Value] = k.Value
		c.Scopes[k.Value] = v.Value
	}
	if _, ok := c.scopeKeys[PersonalScope]; !ok {
		l.add(CodeMissingField, n, i18n.T("claude.scopes.personal is missing.", "Falta claude.scopes.personal."), i18n.T("Assign the personal instance, for example personal: personal.",
			"Asigna la instancia personal, por ejemplo personal: personal."))
	}
}

func (l *configLoader) language(c *Config, n *yaml.Node) {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" || !slices.Contains(i18n.Languages, n.Value) {
		l.add(CodeInvalidValue, n, i18n.T("Invalid value in language: ", "Valor no admitido en language: ")+security.Redact(n.Value),
			i18n.T("Accepted values: ", "Valores aceptados: ")+strings.Join(i18n.Languages, ", ")+".")
		return
	}
	c.Language = n.Value
}

var labelPattern = regexp.MustCompile(`^[\p{Latin}0-9]+(-[\p{Latin}0-9]+)*$`)

// ValidateLabel checks the name shown for an organization. It cannot pass as
// the personal scope, and it fits in the panel.
func ValidateLabel(s string) error {
	switch {
	case !labelPattern.MatchString(s) || utf8.RuneCountInString(s) > 20:
		return errors.New(i18n.T("Use letters, numbers and hyphens, without spaces, up to 20 characters.", "Usa letras, números y guiones, sin espacios, hasta 20 caracteres."))
	case strings.EqualFold(s, PersonalScope):
		return errors.New(i18n.T("personal is the name of your own scope; use another.", "personal es el nombre de tu propio ámbito; usa otro."))
	}
	return nil
}

func (l *configLoader) labels(c *Config, n *yaml.Node) {
	if !l.mapping("labels", n) {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if ValidateID(k.Value) != nil || k.Value == PersonalScope {
			l.add(CodeInvalidValue, k, i18n.T("Invalid key in labels: ", "Clave no admitida en labels: ")+security.Redact(k.Value),
				i18n.T("Use the identifier of an organization.", "Usa el identificador de una organización."))
			continue
		}
		err := ValidateLabel(v.Value)
		if v.Kind != yaml.ScalarNode || v.Tag != "!!str" {
			err = errors.New(i18n.T("It must be a text; a number goes in quotes.", "Debe ser un texto; un número va entre comillas."))
		}
		if err != nil {
			l.add(CodeInvalidValue, v, i18n.T("Invalid value in labels.", "Valor no admitido en labels.")+k.Value+": "+security.Redact(v.Value), err.Error())
			continue
		}
		c.Labels[k.Value] = v.Value
	}
}

func (l *configLoader) logs(c *Config, n *yaml.Node) {
	if !l.mapping("logs", n) {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Value != "retention_days" {
			l.unknown(k, "logs", configLogsKeys)
			continue
		}
		d, err := strconv.Atoi(v.Value)
		if v.Kind != yaml.ScalarNode || v.Tag != "!!int" || err != nil || d < 1 {
			l.add(CodeInvalidValue, v, i18n.T("Invalid value in logs.retention_days: ", "Valor no admitido en logs.retention_days: ")+security.Redact(v.Value), i18n.T("A whole number of days, 1 or more.", "Un número entero de días, 1 o más."))
			continue
		}
		c.LogRetentionDays = d
	}
}
