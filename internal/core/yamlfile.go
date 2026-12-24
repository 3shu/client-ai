package core

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/security"
)

// SchemaVersion is the only schema_version this build reads.
const SchemaVersion = 1

// MaxFileSize bounds configuration files; they are small by design.
const MaxFileSize = 1 << 20

var yamlLineRe = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)

// LoadYAML reads a configuration file and returns its top-level mapping.
// It reports CFG-001 when the file cannot be read or parsed, CFG-003 when
// the top level is not a mapping, CFG-005 for repeated keys, CFG-006
// when schema_version is missing or unsupported and CFG-007 for values that
// look like secrets. The node is nil only when
// the file could not be parsed into a mapping.
func LoadYAML(path string) (*yaml.Node, Diagnostics) {
	data, err := readLimited(path)
	if err != nil {
		return nil, Diagnostics{{
			Code: CodeUnreadable, File: path,
			Msg:  "No se puede leer el archivo: " + err.Error(),
			Hint: "Comprueba que existe y que tienes permiso de lectura.",
		}}
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, Diagnostics{syntaxDiagnostic(path, err)}
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, Diagnostics{{
			Code: CodeUnreadable, File: path, Line: extra.Line, Col: extra.Column,
			Msg:  "El archivo contiene más de un documento YAML.",
			Hint: "Deja un solo documento; quita el separador ---.",
		}}
	} else if !errors.Is(err, io.EOF) {
		return nil, Diagnostics{syntaxDiagnostic(path, err)}
	}

	if doc.Kind == 0 || len(doc.Content) == 0 {
		return nil, Diagnostics{{
			Code: CodeSchemaVersion, File: path,
			Msg:  "El archivo está vacío y falta schema_version.",
			Hint: fmt.Sprintf("Empieza el archivo con schema_version: %d.", SchemaVersion),
		}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, Diagnostics{{
			Code: CodeInvalidValue, File: path, Line: root.Line, Col: root.Column,
			Msg:  "El archivo debe ser un mapa de claves y valores.",
			Hint: fmt.Sprintf("Empieza el archivo con schema_version: %d.", SchemaVersion),
		}}
	}

	var diags Diagnostics
	diags = append(diags, secretDiagnostics(path, root)...)
	diags = append(diags, duplicateKeys(path, root, "")...)
	if d, ok := checkSchemaVersion(path, root); !ok {
		diags = append(diags, d)
	}
	return root, diags
}

func secretDiagnostics(path string, root *yaml.Node) Diagnostics {
	var diags Diagnostics
	for _, f := range security.ScanNode(root) {
		diags = append(diags, Diagnostic{
			Code: CodeSecret, File: path, Line: f.Line, Col: f.Col,
			Msg:  "Parece haber un secreto en " + f.Path + ". El valor no se muestra.",
			Hint: "Quítalo del archivo: los secretos van en el almacén de credenciales del sistema operativo.",
		})
	}
	return diags
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileSize {
		return nil, fmt.Errorf("supera el máximo de %d bytes", MaxFileSize)
	}
	return data, nil
}

func syntaxDiagnostic(path string, err error) Diagnostic {
	d := Diagnostic{
		Code: CodeUnreadable, File: path,
		Msg:  "YAML no válido: " + err.Error(),
		Hint: "Revisa la sangría con espacios y los dos puntos tras cada clave.",
	}
	if m := yamlLineRe.FindStringSubmatch(err.Error()); m != nil {
		d.Line, _ = strconv.Atoi(m[1])
		d.Msg = "YAML no válido: " + m[2]
	}
	return d
}

// duplicateKeys reports every key repeated within the same mapping.
func duplicateKeys(path string, n *yaml.Node, prefix string) Diagnostics {
	var diags Diagnostics
	switch n.Kind {
	case yaml.MappingNode:
		first := map[string]*yaml.Node{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			full := joinKey(prefix, k.Value)
			if prev, ok := first[k.Value]; ok {
				diags = append(diags, Diagnostic{
					Code: CodeDuplicate, File: path, Line: k.Line, Col: k.Column,
					Msg:  "Clave repetida: " + full,
					Hint: fmt.Sprintf("Ya aparece en la línea %d, columna %d. Deja una sola.", prev.Line, prev.Column),
				})
			} else {
				first[k.Value] = k
			}
			diags = append(diags, duplicateKeys(path, v, full)...)
		}
	case yaml.SequenceNode:
		for i, item := range n.Content {
			diags = append(diags, duplicateKeys(path, item, fmt.Sprintf("%s[%d]", prefix, i))...)
		}
	}
	return diags
}

func joinKey(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

func checkSchemaVersion(path string, root *yaml.Node) (Diagnostic, bool) {
	hint := fmt.Sprintf("Versiones compatibles: %d.", SchemaVersion)
	key, val := MappingValue(root, "schema_version")
	if val == nil {
		return Diagnostic{
			Code: CodeSchemaVersion, File: path, Line: root.Line, Col: root.Column,
			Msg:  "Falta schema_version.",
			Hint: fmt.Sprintf("Añade schema_version: %d al principio del archivo.", SchemaVersion),
		}, false
	}
	if val.Kind != yaml.ScalarNode || val.Tag != "!!int" {
		return Diagnostic{
			Code: CodeSchemaVersion, File: path, Line: val.Line, Col: val.Column,
			Msg:  fmt.Sprintf("schema_version debe ser un número entero; se encontró %q.", val.Value),
			Hint: hint,
		}, false
	}
	v, err := strconv.Atoi(val.Value)
	if err != nil || v != SchemaVersion {
		return Diagnostic{
			Code: CodeSchemaVersion, File: path, Line: key.Line, Col: val.Column,
			Msg:  fmt.Sprintf("schema_version %s no es compatible con esta versión de client-ai.", val.Value),
			Hint: hint,
		}, false
	}
	return Diagnostic{}, true
}

// MappingValue returns the key and value nodes for key in a mapping node,
// or nils when the key is absent. With repeated keys it returns the first.
func MappingValue(m *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

// SameYAML reports whether two nodes say the same, comments aside.
func SameYAML(a, b *yaml.Node) bool {
	if a.Kind != b.Kind || a.Tag != b.Tag || a.Value != b.Value || a.Anchor != b.Anchor || len(a.Content) != len(b.Content) {
		return false
	}
	for i := range a.Content {
		if !SameYAML(a.Content[i], b.Content[i]) {
			return false
		}
	}
	return true
}
