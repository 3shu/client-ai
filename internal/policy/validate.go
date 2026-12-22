package policy

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/security"
)

// Scope says where a block was read.
type Scope struct {
	Layer Layer
	// OrgFile is the organization file being read ("policy", "security",
	// "models" or "workflows"). Only used with LayerOrganization.
	OrgFile string
}

// Blocks are the top-level keys ValidateBlock understands.
var Blocks = []string{BlockPolicy, BlockPreferences, BlockConventions}

// IsBlock reports whether name is one of Blocks.
func IsBlock(name string) bool {
	for _, b := range Blocks {
		if b == name {
			return true
		}
	}
	return false
}

// ValidateBlock checks one top-level block of a layer file: key is the
// block's key node and value its content. It reports CFG-002 for unknown
// keys, CFG-003 for values the schema does not accept (null included),
// CFG-004 for keys the layer or file does not admit and CFG-008 for
// missing required fields. Merging is not checked here.
func ValidateBlock(file string, scope Scope, key, value *yaml.Node) core.Diagnostics {
	v := &validator{file: file, scope: scope}
	switch key.Value {
	case BlockPolicy:
		v.walk(BlockPolicy, "", value)
	case BlockPreferences:
		if scope.Layer == LayerOrganization {
			v.add(core.CodeWrongPlace, key, "La organización no define preferences.",
				"Las preferencias van en el perfil (profiles/<organización>.yaml) o en el proyecto.")
			break
		}
		v.walk(BlockPreferences, "", value)
	case BlockConventions:
		switch {
		case scope.Layer == LayerTask:
			v.add(core.CodeWrongPlace, key, "La tarea no define conventions.",
				"Escribe esas reglas en las instrucciones de la tarea.")
		case scope.Layer == LayerOrganization && scope.OrgFile != ConventionsOrgFile:
			v.add(core.CodeWrongPlace, key, fmt.Sprintf("conventions no va en %s.yaml.", scope.OrgFile),
				fmt.Sprintf("Muévelo a organizations/<id>/%s.yaml.", ConventionsOrgFile))
		default:
			v.conventions(value)
		}
	default:
		hint := ""
		if s := core.Suggest(key.Value, Blocks); s != "" {
			hint = fmt.Sprintf("¿Quisiste decir %s?", s)
		}
		v.add(core.CodeUnknownKey, key, "Clave desconocida: "+key.Value, hint)
	}
	return v.diags
}

// ValidateValue checks one value against the schema key block.path, for
// places that carry a policy value outside a block, such as exceptions.
// It reports CFG-002 if the key does not exist and CFG-003 if the value
// does not fit.
func ValidateValue(file, block, path string, key, value *yaml.Node) core.Diagnostics {
	v := &validator{file: file}
	def, ok := Lookup(block, path)
	if !ok {
		hint := ""
		var all []string
		for _, k := range schema {
			if k.Block == block {
				all = append(all, k.Path)
			}
		}
		if s := core.Suggest(path, all); s != "" {
			hint = fmt.Sprintf("¿Quisiste decir %s?", s)
		}
		v.add(core.CodeUnknownKey, key, "Clave desconocida: "+block+"."+path, hint)
		return v.diags
	}
	v.value(def, block+"."+path, value)
	return v.diags
}

type validator struct {
	file  string
	scope Scope
	diags core.Diagnostics
}

func (v *validator) add(code string, n *yaml.Node, msg, hint string) {
	v.diags = append(v.diags, core.Diagnostic{
		Code: code, File: v.file, Line: n.Line, Col: n.Column, Msg: msg, Hint: hint,
	})
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

// mapping checks that n is a mapping; full is the key shown to the user.
func (v *validator) mapping(full string, n *yaml.Node) bool {
	if isNull(n) {
		v.add(core.CodeInvalidValue, n, full+" no admite un valor nulo.",
			"Escribe sus claves debajo, o quita "+full+" si no defines nada.")
		return false
	}
	if n.Kind != yaml.MappingNode {
		v.add(core.CodeInvalidValue, n, full+" debe ser un mapa de claves.",
			"Escribe sus claves debajo, con sangría.")
		return false
	}
	return true
}

func (v *validator) walk(block, prefix string, n *yaml.Node) {
	if !v.mapping(joinKey(block, prefix), n) {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, val := n.Content[i], n.Content[i+1]
		path := joinKey(prefix, k.Value)
		full := block + "." + path

		if def, ok := Lookup(block, path); ok {
			if !def.allows(v.scope.Layer) {
				v.add(core.CodeWrongPlace, k,
					fmt.Sprintf("%s no se admite en la capa %s.", full, v.scope.Layer.Name()),
					"Se admite en: "+layerNames(def.Layers)+".")
				continue
			}
			v.value(def, full, val)
			continue
		}
		if isGroup(block, path) {
			if block == BlockPolicy && prefix == "" && v.scope.Layer == LayerOrganization {
				if f, _ := OrgFileFor(path); f != v.scope.OrgFile {
					v.add(core.CodeWrongPlace, k, fmt.Sprintf("%s no va en %s.yaml.", full, v.scope.OrgFile),
						fmt.Sprintf("Muévelo a organizations/<id>/%s.yaml.", f))
					continue
				}
			}
			v.walk(block, path, val)
			continue
		}
		other := BlockPreferences
		if block == BlockPreferences {
			other = BlockPolicy
		}
		if _, ok := Lookup(other, path); ok || isGroup(other, path) {
			v.add(core.CodeWrongPlace, k, fmt.Sprintf("%s no va en %s.", path, block),
				fmt.Sprintf("Va en %s.%s.", other, path))
			continue
		}
		hint := ""
		if s := core.Suggest(k.Value, children(block, prefix)); s != "" {
			hint = fmt.Sprintf("¿Quisiste decir %s?", s)
		}
		v.add(core.CodeUnknownKey, k, "Clave desconocida: "+full, hint)
	}
}

func (v *validator) value(def Key, full string, n *yaml.Node) {
	hint := acceptedHint(def)
	if isNull(n) {
		v.add(core.CodeInvalidValue, n, full+" no admite un valor nulo.", hint)
		return
	}
	switch def.Kind {
	case KindEnum:
		if !isString(n) || !contains(def.Values, n.Value) {
			v.add(core.CodeInvalidValue, n, fmt.Sprintf("Valor no admitido en %s: %s", full, show(n)), hint)
		}
	case KindInt:
		i, err := strconv.Atoi(n.Value)
		if n.Kind != yaml.ScalarNode || n.Tag != "!!int" || err != nil || i < def.Min {
			v.add(core.CodeInvalidValue, n, fmt.Sprintf("Valor no admitido en %s: %s", full, show(n)), hint)
		}
	case KindBool:
		if n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
			v.add(core.CodeInvalidValue, n, fmt.Sprintf("Valor no admitido en %s: %s", full, show(n)), hint)
		}
	case KindText:
		if !isString(n) || strings.TrimSpace(n.Value) == "" {
			v.add(core.CodeInvalidValue, n, fmt.Sprintf("Valor no admitido en %s: %s", full, show(n)), hint)
		}
	case KindEnumList, KindTextList, KindHostList, KindDirList:
		if n.Kind != yaml.SequenceNode {
			v.add(core.CodeInvalidValue, n, full+" debe ser una lista.", hint)
			return
		}
		for _, item := range n.Content {
			ok := isString(item) && strings.TrimSpace(item.Value) != ""
			if ok && def.Kind == KindEnumList {
				ok = contains(def.Values, item.Value)
			}
			if ok && def.Kind == KindHostList {
				ok = hostRe.MatchString(item.Value)
			}
			if ok && def.Kind == KindDirList {
				ok = validDir(item.Value)
			}
			if !ok {
				v.add(core.CodeInvalidValue, item, fmt.Sprintf("Elemento no admitido en %s: %s", full, show(item)), hint)
			}
		}
	}
}

var conventionFields = []string{"rule", "locked"}

func (v *validator) conventions(n *yaml.Node) {
	if !v.mapping(BlockConventions, n) {
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, val := n.Content[i], n.Content[i+1]
		full := BlockConventions + "." + k.Value
		if err := core.ValidateID(k.Value); err != nil {
			v.add(core.CodeInvalidValue, k, "Identificador de convención no válido: "+k.Value,
				"Usa minúsculas, números y guiones, por ejemplo commit-format.")
			continue
		}
		if !v.mapping(full, val) {
			continue
		}
		hasRule := false
		for j := 0; j+1 < len(val.Content); j += 2 {
			fk, fv := val.Content[j], val.Content[j+1]
			ffull := full + "." + fk.Value
			switch fk.Value {
			case "rule":
				hasRule = true
				if isNull(fv) || !isString(fv) || strings.TrimSpace(fv.Value) == "" {
					v.add(core.CodeInvalidValue, fv, fmt.Sprintf("Valor no admitido en %s: %s", ffull, show(fv)),
						"Un texto no vacío con la regla.")
				}
			case "locked":
				if v.scope.Layer != LayerOrganization {
					v.add(core.CodeWrongPlace, fk, fmt.Sprintf("%s no se admite en la capa %s.", ffull, v.scope.Layer.Name()),
						"Solo la organización puede bloquear una convención.")
					continue
				}
				if fv.Kind != yaml.ScalarNode || fv.Tag != "!!bool" {
					v.add(core.CodeInvalidValue, fv, fmt.Sprintf("Valor no admitido en %s: %s", ffull, show(fv)), "true o false.")
				}
			default:
				hint := ""
				if s := core.Suggest(fk.Value, conventionFields); s != "" {
					hint = fmt.Sprintf("¿Quisiste decir %s?", s)
				}
				v.add(core.CodeUnknownKey, fk, "Clave desconocida: "+ffull, hint)
			}
		}
		if !hasRule {
			v.add(core.CodeMissingField, k, "Falta el campo obligatorio "+full+".rule.",
				"Añade rule: con el texto de la convención.")
		}
	}
}

func isString(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!str"
}

func show(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		return "un mapa"
	case yaml.SequenceNode:
		return "una lista"
	}
	if security.LooksLikeSecret("", n.Value) {
		return security.Hidden
	}
	if n.Tag == "!!str" {
		return strconv.Quote(n.Value)
	}
	return n.Value
}

func acceptedHint(def Key) string {
	switch def.Kind {
	case KindEnum:
		return "Valores aceptados: " + strings.Join(def.Values, ", ") + "."
	case KindInt:
		return fmt.Sprintf("Un número entero mayor o igual que %d.", def.Min)
	case KindBool:
		return "true o false."
	case KindText:
		return "Un texto no vacío."
	case KindEnumList:
		return "Una lista con valores de: " + strings.Join(def.Values, ", ") + "."
	case KindTextList:
		return "Una lista de textos no vacíos, por ejemplo [a, b]."
	case KindDirList:
		return "Una carpeta con ruta absoluta o que empiece por ~/, sin comodines ni .., por ejemplo [~/go/pkg/mod]."
	case KindHostList:
		return "Un host exacto o *.dominio, sin protocolo, puerto ni ruta, por ejemplo [github.com, \"*.npmjs.org\"]."
	}
	return ""
}

// validDir accepts one folder. Whether it overlaps something that must stay
// closed depends on the computer, and start checks it.
func validDir(s string) bool {
	rest, underHome := strings.CutPrefix(filepath.ToSlash(s), "~/")
	if strings.ContainsAny(s, "*?[]{}") || slices.Contains(strings.Split(rest, "/"), "..") {
		return false
	}
	// Without its volume, the root of a Windows drive is "/", as on Unix.
	rest = rest[len(filepath.VolumeName(rest)):]
	return strings.Trim(rest, "/.") != "" && (underHome || filepath.IsAbs(s))
}

func isGroup(block, path string) bool {
	for _, k := range schema {
		if k.Block == block && strings.HasPrefix(k.Path, path+".") {
			return true
		}
	}
	return false
}

// children lists the names valid right below prefix in block.
func children(block, prefix string) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range schema {
		if k.Block != block {
			continue
		}
		rest := k.Path
		if prefix != "" {
			if !strings.HasPrefix(rest, prefix+".") {
				continue
			}
			rest = strings.TrimPrefix(rest, prefix+".")
		}
		name, _, _ := strings.Cut(rest, ".")
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func joinKey(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func layerNames(ls []Layer) string {
	names := make([]string, len(ls))
	for i, l := range ls {
		names[i] = l.Name()
	}
	return strings.Join(names, ", ")
}
