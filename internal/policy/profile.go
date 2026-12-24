package policy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
)

var profileTopKeys = []string{"schema_version", BlockPreferences, BlockPolicy, BlockConventions}

// LoadProfile reads one profiles/<scope>.yaml: the layer-2 blocks and
// nothing else. A missing file is an empty layer. The values can only be
// used when the diagnostics have no errors.
func LoadProfile(file string) (*Values, core.Diagnostics) {
	values := NewValues(LayerProfile)
	if _, err := os.Lstat(file); errors.Is(err, fs.ErrNotExist) {
		return values, nil
	}
	root, diags := core.LoadYAML(file)
	if root == nil {
		return values, diags
	}
	scope := Scope{Layer: LayerProfile}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		switch {
		case k.Value == "schema_version":
		case IsBlock(k.Value):
			diags = append(diags, ValidateBlock(file, scope, k, v)...)
		default:
			hint := i18n.T("Valid keys: ", "Claves válidas: ") + strings.Join(profileTopKeys, ", ") + "."
			if s := core.Suggest(k.Value, profileTopKeys); s != "" {
				hint = fmt.Sprintf(i18n.T("Did you mean %s?", "¿Quisiste decir %s?"), s)
			}
			diags = append(diags, core.Diagnostic{Code: core.CodeUnknownKey, File: file, Line: k.Line, Col: k.Column,
				Msg: i18n.T("Unknown key: ", "Clave desconocida: ") + k.Value, Hint: hint})
		}
	}
	if !diags.HasErrors() {
		values.Add(file, root)
	}
	return values, diags
}

// ValidateProfiles checks every file in profiles/. A missing folder means
// no profiles: each layer 2 is then empty.
func ValidateProfiles(paths core.Paths) core.Diagnostics {
	dir := paths.ProfilesDir()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return core.Diagnostics{{Code: core.CodeUnreadable, File: dir,
			Msg: i18n.T("The profiles folder cannot be read: ", "No se puede leer la carpeta de perfiles: ") + err.Error(), Hint: i18n.T("Check its permissions.", "Comprueba sus permisos.")}}
	}
	var diags core.Diagnostics
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		file := filepath.Join(dir, name)
		id, isYAML := strings.CutSuffix(name, ".yaml")
		if e.IsDir() || !isYAML || core.ValidateID(id) != nil {
			diags = append(diags, core.Diagnostic{Code: core.CodeWrongPlace, File: file,
				Msg: i18n.T("Unexpected file in profiles/: ", "Archivo no esperado en profiles/: ") + name,
				Hint: i18n.T("Each profile is profiles/<scope>.yaml: personal.yaml or <organization>.yaml.",
					"Cada perfil es profiles/<ámbito>.yaml: personal.yaml o <organización>.yaml.")})
			continue
		}
		_, d := LoadProfile(file)
		diags = append(diags, d...)
	}
	return diags
}
