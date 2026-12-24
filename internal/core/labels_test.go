package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigLabels(t *testing.T) {
	dir := t.TempDir()
	exe, _ := os.Executable()
	base := "schema_version: 1\nclaude:\n  instances:\n    personal:\n      executable: '" + exe + "'\n      config_dir: '" + dir + "'\n  scopes:\n    personal: personal\n"
	for _, tt := range []struct{ name, labels, want string }{
		{"valid", "labels:\n  acme: Office-1\n", ""},
		{"quoted number", "labels:\n  acme: '12'\n", ""},
		{"space", "labels:\n  acme: my office\n", "CFG-003"},
		{"number", "labels:\n  acme: 12\n", "CFG-003"},
		{"passes as personal", "labels:\n  acme: personal\n", "CFG-003"},
		{"renames personal", "labels:\n  personal: mine\n", "CFG-003"},
		{"not a mapping", "labels: office\n", "CFG-003"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, diags := LoadConfig(writeFile(t, "config.yaml", base+tt.labels))
			if got := diags.Error(); (tt.want == "") != !diags.HasErrors() || !strings.Contains(got, tt.want) {
				t.Errorf("diags = %s", got)
			}
			if tt.want == "" && c.Labels["acme"] == "" {
				t.Errorf("labels = %v", c.Labels)
			}
		})
	}
}

// A text that YAML would read as something else stays a text.
func TestAddToBlockQuotes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f.yaml")
	if err := os.WriteFile(file, []byte("a: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][2]string{{"no", "123"}, {"acme", "true"}} {
		if err := AddToBlock(file, "labels", x[0], x[1]); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := os.ReadFile(file); string(got) != "a: 1\nlabels:\n  acme: \"true\"\n  \"no\": \"123\"\n" {
		t.Errorf("got:\n%s", got)
	}
}
