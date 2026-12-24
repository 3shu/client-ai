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
			l.add(CodeWrongPlace, k, "config.yaml solo guarda ajustes de la instalación; no admite "+k.Value+".",
				"Escríbelo en profiles/<perfil>.yaml, en organizations/<id>/ o en projects/<id>.yaml.")
		default:
			l.unknown(k, "", configTopKeys)
		}
	}
	if !hasClaude {
		l.add(CodeMissingField, root, "Falta el bloque claude.",
			"Registra las instancias de Claude Code con client-ai init.")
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
			l.add(CodeMissingField, c.scopesNode, "Falta claude.scopes."+id+": la organización "+id+" no tiene instancia de Claude Code.",
				"Asígnale su propia instancia, por ejemplo "+id+": work.")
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
		registered := "ninguna"
		if len(orgIDs) > 0 {
			registered = strings.Join(orgIDs, ", ")
		}
		l.add(CodeInvalidValue, c.scopeKeys[s], "claude.scopes."+s+": la organización "+s+" no existe.",
			"Organizaciones registradas: "+registered+".")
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
	hint := "Claves válidas: " + strings.Join(valid, ", ") + "."
	if s := Suggest(k.Value, valid); s != "" {
		hint = fmt.Sprintf("¿Quisiste decir %s?", s)
	}
	l.add(CodeUnknownKey, k, "Clave desconocida: "+full, hint)
}

func (l *configLoader) mapping(full string, n *yaml.Node) bool {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		l.add(CodeInvalidValue, n, full+" no admite un valor nulo.", "Escribe sus claves debajo, con sangría.")
		return false
	}
	if n.Kind != yaml.MappingNode {
		l.add(CodeInvalidValue, n, full+" debe ser un mapa de claves.", "Escribe sus claves debajo, con sangría.")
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
		l.add(CodeMissingField, n, "Falta claude.instances.", "Registra al menos la instancia personal y la de trabajo.")
	}
	if scopes == nil {
		l.add(CodeMissingField, n, "Falta claude.scopes.", "Asigna una instancia a cada ámbito, por ejemplo personal: personal.")
	} else {
		l.scopes(c, scopes)
	}
}

func (l *configLoader) instances(c *Config, n *yaml.Node) {
	if !l.mapping("claude.instances", n) {
		return
	}
	if len(n.Content) == 0 {
		l.add(CodeMissingField, n, "claude.instances está vacío.", "Registra al menos la instancia personal y la de trabajo.")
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
			l.add(CodeInvalidValue, k, "Nombre de instancia no válido: "+k.Value,
				"Usa minúsculas, números y guiones, por ejemplo personal o work.")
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
			l.add(CodeMissingField, k, "Falta el campo obligatorio "+full+".executable.",
				"Escribe la ruta absoluta del ejecutable de Claude Code.")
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
				fmt.Sprintf("Las instancias %s y %s usan el mismo directorio de configuración: %s", prev.instance, inst.Name, dir),
				"Cada ámbito necesita su propia instancia: usa un config_dir distinto en cada una.")
			continue
		}
		dirs[platform.PathKey(dir)] = seenDir{instance: inst.Name}
	}
}

// absPath checks that n is an absolute path written in full.
func (l *configLoader) absPath(full string, n *yaml.Node) (string, bool) {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" || strings.TrimSpace(n.Value) == "" {
		l.add(CodeInvalidValue, n, full+" debe ser una ruta absoluta.", "Escribe la ruta completa, por ejemplo /usr/local/bin/claude.")
		return "", false
	}
	if strings.HasPrefix(n.Value, "~") {
		l.add(CodeInvalidValue, n, full+" usa ~: "+security.Redact(n.Value),
			"Escribe la ruta completa, sin ~. Un programa no expande ~ como la shell.")
		return "", false
	}
	if !filepath.IsAbs(n.Value) {
		l.add(CodeInvalidValue, n, full+" no es una ruta absoluta: "+security.Redact(n.Value),
			"Escribe la ruta completa desde la raíz.")
		return "", false
	}
	return filepath.Clean(n.Value), true
}

func (l *configLoader) checkExecutable(full string, n *yaml.Node, p string) {
	info, err := os.Stat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		l.add(CodeInvalidValue, n, full+": el ejecutable no existe: "+p,
			"Comprueba la ruta con `type claude` o `which claude`.")
	case err != nil:
		l.add(CodeInvalidValue, n, full+": no se puede comprobar el ejecutable: "+err.Error(), "Revisa los permisos de la ruta.")
	case !platform.IsExecutable(p, info):
		l.add(CodeInvalidValue, n, full+": no es un archivo ejecutable: "+p,
			"Indica el ejecutable de Claude Code, no una carpeta ni un archivo sin permiso de ejecución.")
	}
}

func (l *configLoader) checkDir(full string, n *yaml.Node, p string) bool {
	info, err := os.Stat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		l.add(CodeInvalidValue, n, full+": el directorio no existe: "+p,
			"Abre esa instancia de Claude Code una vez para crearlo, o corrige la ruta. Compárala con `claude auth status`.")
		return false
	case err != nil:
		l.add(CodeInvalidValue, n, full+": no se puede comprobar el directorio: "+err.Error(), "Revisa los permisos de la ruta.")
		return false
	case !info.IsDir():
		l.add(CodeInvalidValue, n, full+": no es un directorio: "+p, "Indica el directorio de configuración de esa instancia.")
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
			l.add(CodeInvalidValue, k, "Ámbito no válido: "+k.Value, "Usa personal o el identificador de una organización.")
			continue
		}
		c.scopeKeys[k.Value] = k
		if v.Kind != yaml.ScalarNode || v.Tag != "!!str" {
			l.add(CodeInvalidValue, v, full+" debe ser el nombre de una instancia.", "Instancias registradas: "+strings.Join(names, ", ")+".")
			continue
		}
		if _, ok := c.Instances[v.Value]; !ok {
			l.add(CodeInvalidValue, v, full+": la instancia "+v.Value+" no existe.", "Instancias registradas: "+strings.Join(names, ", ")+".")
			continue
		}
		if prev, ok := usedBy[v.Value]; ok {
			l.add(CodeDuplicate, v, fmt.Sprintf("Los ámbitos %s y %s usan la misma instancia: %s", prev, k.Value, v.Value),
				"Cada ámbito usa su propia instancia de Claude Code; nada se comparte entre ellos.")
			continue
		}
		usedBy[v.Value] = k.Value
		c.Scopes[k.Value] = v.Value
	}
	if _, ok := c.scopeKeys[PersonalScope]; !ok {
		l.add(CodeMissingField, n, "Falta claude.scopes.personal.", "Asigna la instancia personal, por ejemplo personal: personal.")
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
			l.add(CodeInvalidValue, v, "Valor no admitido en logs.retention_days: "+security.Redact(v.Value), "Un número entero de días, 1 o más.")
			continue
		}
		c.LogRetentionDays = d
	}
}
