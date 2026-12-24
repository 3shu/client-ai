package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
)

// A label must not say that a project uses the instance of an organization.
func TestLabel(t *testing.T) {
	for _, tt := range []struct{ name, org, label, want string }{
		{"personal", "null", "joml", ""},
		{"name of an organization", "null", "ACME", "acme"},
		{"with an organization", "acme", "joml", "project.label"},
		{"invalid", "null", "'two words'", "project.label"},
		{"not a text", "null", "12", "project.label"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, repo := t.TempDir(), t.TempDir()
			paths, err := core.NewPaths(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(paths.ProjectsDir(), 0o700); err != nil {
				t.Fatal(err)
			}
			text := "schema_version: 1\nproject:\n  id: app\n  label: " + tt.label + "\n  path: '" + repo + "'\n  organization: " + tt.org + "\n"
			if err := os.WriteFile(filepath.Join(paths.ProjectsDir(), "app.yaml"), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			_, diags := LoadRegistry(paths, []string{"acme"})
			if diags.HasErrors() != (tt.want != "") || !strings.Contains(diags.Error(), tt.want) {
				t.Errorf("diags = %v", diags)
			}
		})
	}
}
