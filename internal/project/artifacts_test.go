package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetArtifacts(t *testing.T) {
	const head = "# mine\nschema_version: 1\n\nproject:\n"
	tests := []struct{ name, before, after string }{
		{"keeps comments and order", head + "  # who\n  path: /x # here\n  id: api   # name\n\n  organization: null\npolicy: {}\n# end\n",
			head + "  # who\n  path: /x # here\n  id: api   # name\n  artifacts: local\n\n  organization: null\npolicy: {}\n# end\n"},
		{"CRLF", "schema_version: 1\r\nproject:\r\n    id: api\r\n    path: /x\r\n", "schema_version: 1\r\nproject:\r\n    id: api\r\n    artifacts: local\r\n    path: /x\r\n"},
		{"no final newline", "project:\n  path: /x\n  id: api", "project:\n  path: /x\n  id: api\n  artifacts: local"},
		{"CRLF and no final newline", "project:\r\n  path: /x\r\n  id: api", "project:\r\n  path: /x\r\n  id: api\r\n  artifacts: local"},
		{"quoted id", "project:\n  'id': \"api\"\n  path: /x\n", "project:\n  'id': \"api\"\n  artifacts: local\n  path: /x\n"},
		{"id on its own line", "project:\n  id:\n    api\n  path: /x\n", "project:\n  id:\n    api\n  artifacts: local\n  path: /x\n"},
		{"already there", "project:\n  id: api\n  artifacts: local\n", "project:\n  id: api\n  artifacts: local\n"},
		{"flow mapping", "project: {id: api, path: /x}\n", ""},
		{"folded id", "project:\n  id: >-\n    api\n  path: /x\n", ""},
		{"explicit key", "project:\n  ? id\n  : api\n  path: /x\n", "project:\n  ? id\n  : api\n  artifacts: local\n  path: /x\n"},
		{"another value", "project:\n  id: api\n  artifacts: repository\n", ""},
		{"not YAML", "project: [\n", ""},
		{"no project", "schema_version: 1\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "api.yaml")
			if err := os.WriteFile(file, []byte(tt.before), 0o600); err != nil {
				t.Fatal(err)
			}
			err := SetArtifacts(file, "local")
			want := tt.after
			if want == "" {
				want = tt.before
				if err == nil || !strings.Contains(err.Error(), "artifacts: local") || !strings.Contains(err.Error(), "api.yaml") {
					t.Errorf("err = %v", err)
				}
			} else if err != nil {
				t.Error(err)
			}
			if got, _ := os.ReadFile(file); string(got) != want {
				t.Errorf("got\n%q\nwant\n%q", got, want)
			}
			if left, _ := os.ReadDir(filepath.Dir(file)); len(left) != 1 {
				t.Errorf("files left: %v", left)
			}
		})
	}
}

// The link of a person who keeps the configuration elsewhere stays a link.
func TestSetArtifactsThroughLink(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real.yaml"), filepath.Join(dir, "api.yaml")
	if err := os.WriteFile(real, []byte("project:\n  id: api\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	if err := SetArtifacts(link, "repository"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced")
	}
	if got, _ := os.ReadFile(real); !strings.Contains(string(got), "artifacts: repository") {
		t.Errorf("got %s", got)
	}
}
