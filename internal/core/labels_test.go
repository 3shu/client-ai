package core

import (
	"os"
	"path/filepath"
	"testing"
)

// Older versions wrote labels in config.yaml: the file still opens.
func TestConfigIgnoresLabels(t *testing.T) {
	dir := t.TempDir()
	exe, _ := os.Executable()
	base := "schema_version: 1\nclaude:\n  instances:\n    personal:\n      executable: '" + exe + "'\n      config_dir: '" + dir + "'\n  scopes:\n    personal: personal\n"
	if _, diags := LoadConfig(writeFile(t, "config.yaml", base+"labels:\n  acme: office\n")); len(diags) != 0 {
		t.Errorf("diags = %v", diags)
	}
}

func TestValidateLabel(t *testing.T) {
	for label, ok := range map[string]bool{"Office-1": true, "Compañía": true, "": false, "two words": false, "a/b": false, "\x1b[2K": false,
		"Personal": false, "abcdefghijklmnopqrstu": false} {
		if err := ValidateLabel(label); (err == nil) != ok {
			t.Errorf("%q: %v", label, err)
		}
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
