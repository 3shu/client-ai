package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/testenv"
)

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadYAML(t *testing.T) {
	type want struct {
		code string
		line int
		col  int
	}
	tests := []struct {
		name     string
		content  string
		want     []want // empty means no diagnostics
		wantRoot bool
	}{
		{
			name:     "valid",
			content:  "schema_version: 1\nlogs:\n  retention_days: 90\n",
			wantRoot: true,
		},
		{
			name:    "broken flow sequence",
			content: "schema_version: 1\npolicy:\n  commands:\n    deny: [\"git push\"\n",
			want:    []want{{code: "CFG-001", line: 3}},
		},
		{
			name:    "tab indentation",
			content: "schema_version: 1\npolicy:\n\tlimits: 1\n",
			want:    []want{{code: "CFG-001", line: 3}},
		},
		{
			name:    "bad mapping value",
			content: "schema_version: 1\nlogs: retention_days: 90\n",
			want:    []want{{code: "CFG-001", line: 2}},
		},
		{
			name:    "two documents",
			content: "schema_version: 1\n---\nschema_version: 1\n",
			want:    []want{{code: "CFG-001", line: 2, col: 1}},
		},
		{
			name:    "empty file",
			content: "",
			want:    []want{{code: "CFG-006"}},
		},
		{
			name:    "only comments",
			content: "# nothing here\n",
			want:    []want{{code: "CFG-006"}},
		},
		{
			name:    "top level is a list",
			content: "- schema_version: 1\n",
			want:    []want{{code: "CFG-003", line: 1, col: 1}},
		},
		{
			name:     "missing schema_version",
			content:  "logs:\n  retention_days: 90\n",
			want:     []want{{code: "CFG-006", line: 1, col: 1}},
			wantRoot: true,
		},
		{
			name:     "unsupported schema_version",
			content:  "schema_version: 2\n",
			want:     []want{{code: "CFG-006", line: 1, col: 17}},
			wantRoot: true,
		},
		{
			name:     "schema_version as string",
			content:  "schema_version: \"1\"\n",
			want:     []want{{code: "CFG-006", line: 1, col: 17}},
			wantRoot: true,
		},
		{
			name:     "schema_version null",
			content:  "schema_version:\n",
			want:     []want{{code: "CFG-006", line: 1}},
			wantRoot: true,
		},
		{
			name:     "schema_version float",
			content:  "schema_version: 1.0\n",
			want:     []want{{code: "CFG-006", line: 1, col: 17}},
			wantRoot: true,
		},
		{
			name:     "repeated top-level key",
			content:  "schema_version: 1\nlogs: {}\nlogs: {}\n",
			want:     []want{{code: "CFG-005", line: 3, col: 1}},
			wantRoot: true,
		},
		{
			name:     "repeated nested key",
			content:  "schema_version: 1\npolicy:\n  limits:\n    max_parallel_agents: 2\n    max_parallel_agents: 4\n",
			want:     []want{{code: "CFG-005", line: 5, col: 5}},
			wantRoot: true,
		},
		{
			name:     "secret under a sensitive key",
			content:  "schema_version: 1\nlogs:\n  api_token: abc123\n",
			want:     []want{{code: "CFG-007", line: 3, col: 14}},
			wantRoot: true,
		},
		{
			name:     "repeated key and bad version are both reported",
			content:  "schema_version: 9\nlogs: {}\nlogs: {}\n",
			want:     []want{{code: "CFG-005", line: 3, col: 1}, {code: "CFG-006", line: 1, col: 17}},
			wantRoot: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, "config.yaml", tt.content)
			root, diags := LoadYAML(path)
			if (root != nil) != tt.wantRoot {
				t.Errorf("root != nil is %v, want %v", root != nil, tt.wantRoot)
			}
			if len(diags) != len(tt.want) {
				t.Fatalf("got %d diagnostics, want %d:\n%s", len(diags), len(tt.want), diags.Format(""))
			}
			for i, w := range tt.want {
				d := diags[i]
				if d.Code != w.code || d.Line != w.line || (w.col != 0 && d.Col != w.col) {
					t.Errorf("diagnostic %d = %s %d:%d, want %s %d:%d\n%s", i, d.Code, d.Line, d.Col, w.code, w.line, w.col, d.Format(""))
				}
				if d.File != path {
					t.Errorf("diagnostic %d file = %s, want %s", i, d.File, path)
				}
				if d.Severity != SeverityError {
					t.Errorf("diagnostic %d is not an error", i)
				}
				if d.Msg == "" || d.Hint == "" {
					t.Errorf("diagnostic %d lacks message or hint: %+v", i, d)
				}
			}
		})
	}
}

func TestLoadYAMLSecretIsNotShown(t *testing.T) {
	secret := "abc123-not-real"
	_, diags := LoadYAML(writeFile(t, "config.yaml", "schema_version: 1\npassword: "+secret+"\n"))
	if len(diags) != 1 || diags[0].Code != CodeSecret {
		t.Fatalf("got %s", diags.Format(""))
	}
	if strings.Contains(diags.Format(""), secret) {
		t.Error("CFG-007 shows the secret value")
	}
}

func TestLoadYAMLUnreadable(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		_, diags := LoadYAML(filepath.Join(t.TempDir(), "missing.yaml"))
		if len(diags) != 1 || diags[0].Code != CodeUnreadable || diags[0].Line != 0 {
			t.Fatalf("got %+v, want one CFG-001 without line", diags)
		}
	})
	t.Run("too large", func(t *testing.T) {
		content := "schema_version: 1\n# " + strings.Repeat("x", MaxFileSize) + "\n"
		_, diags := LoadYAML(writeFile(t, "big.yaml", content))
		if len(diags) != 1 || diags[0].Code != CodeUnreadable {
			t.Fatalf("got %+v, want one CFG-001", diags)
		}
	})
}

func TestDiagnosticFormat(t *testing.T) {
	home := testenv.Home()
	d := Diagnostic{
		Code: CodeUnknownKey,
		File: filepath.Join(home, ".client-ai", "projects", "project-a.yaml"),
		Line: 10, Col: 5,
		Msg:  "Clave desconocida: policy.limits.max_paralel_agents",
		Hint: "¿Quisiste decir max_parallel_agents?",
	}
	want := "ERROR CFG-002  " + filepath.Join("~", ".client-ai", "projects", "project-a.yaml") + ":10:5\n" +
		"  Clave desconocida: policy.limits.max_paralel_agents\n" +
		"  ¿Quisiste decir max_parallel_agents?\n"
	if got := d.Format(home); got != want {
		t.Errorf("Format:\n%s\nwant:\n%s", got, want)
	}

	tests := []struct {
		name string
		d    Diagnostic
		home string
		want string
	}{
		{"no line", Diagnostic{File: "/x/a.yaml"}, "", "/x/a.yaml"},
		{"line only", Diagnostic{File: "/x/a.yaml", Line: 3}, "", "/x/a.yaml:3"},
		{"outside home", Diagnostic{File: "/x/a.yaml", Line: 3, Col: 2}, home, "/x/a.yaml:3:2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Paths outside home are shown as written.
			if got := tt.d.Location(tt.home); got != tt.want {
				t.Errorf("Location = %s, want %s", got, tt.want)
			}
		})
	}

	w := Diagnostic{Code: "AVI-301", Severity: SeverityWarning, File: "/x/a.yaml", Msg: "m"}
	if got := w.Format(""); !strings.HasPrefix(got, "AVISO AVI-301") {
		t.Errorf("warning Format = %q", got)
	}
	if (Diagnostics{w}).HasErrors() {
		t.Error("a warning counts as an error")
	}
	if !(Diagnostics{w, d}).HasErrors() {
		t.Error("an error is not detected")
	}
}
