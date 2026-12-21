package organization

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/3shu/client-ai/internal/core"
)

// A broken link must not pass as an absent policy file.
func TestBrokenLinkIsAnError(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(paths.OrganizationsDir(), "acme")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	src := "schema_version: 1\norganization:\n  id: acme\n  remotes: [github.com/acme/*]\n"
	if err := os.WriteFile(filepath.Join(dir, "policy.yaml"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "gone.yaml"), filepath.Join(dir, "security.yaml")); err != nil {
		t.Skip("symbolic links are not available:", err)
	}
	if _, diags := Load(paths, "acme"); len(diags) != 1 || diags[0].Code != core.CodeUnreadable {
		t.Errorf("diagnostics = %v, want one CFG-001", diags)
	}
}
