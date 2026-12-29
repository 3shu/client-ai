package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func put(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCatalog(t *testing.T) {
	l := Catalog()
	if len(l) != 7 {
		t.Errorf("%d skills", len(l))
	}
	for _, s := range l {
		if err := check(s.Name, s.Text); err != nil {
			t.Errorf("%s: %v", s.Name, err)
		}
	}
}

func TestOfScope(t *testing.T) {
	const good = "---\nname: rules\ndescription: The rules\n---\nText\n"
	for _, tt := range []struct{ name, dir, text, want string }{
		{"valid", "rules", good, ""},
		{"Windows line endings", "rules", strings.ReplaceAll(good, "\n", "\r\n"), ""},
		{"permissions", "rules", strings.Replace(good, "\n---\n", "\nallowed-tools: Bash\n---\n", 1), "solo admite"},
		{"hooks", "rules", strings.Replace(good, "\n---\n", "\nhooks: {}\n---\n", 1), "solo admite"},
		{"command", "rules", good + "!`date`\n", "comando"},
		{"block of commands", "rules", good + "```!\ndate\n```\n", "comando"},
		{"no header", "rules", "Text\n", "cabecera"},
		{"empty", "rules", "", "cabecera"},
		{"no text", "rules", "---\nname: rules\ndescription: d\n---\n \n", "no tiene texto"},
		{"no description", "rules", "---\nname: rules\n---\nText\n", "description"},
		{"another name", "other", good, "name debe ser"},
		{"name of the catalog", "testing", strings.Replace(good, "rules", "testing", 1), "catálogo"},
		{"invalid name", "Rules_1", good, "identificador"},
		{"large", "rules", good + strings.Repeat("a", maxSize), "32 KB"},
		{"secret", "rules", good + "ghp_" + strings.Repeat("a1", 20), "secreto"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, filepath.Join(dir, tt.dir, fileName), tt.text)
			put(t, filepath.Join(dir, "valid", fileName), strings.Replace(good, "rules", "valid", 1))
			l, problems := OfScope(dir)
			if tt.want == "" {
				if len(l) != 2 || len(problems) != 0 {
					t.Errorf("%d skills, %v", len(l), problems)
				}
				return
			}
			// The others still load.
			if len(l) != 1 || l[0].Name != "valid" || len(problems) != 1 || !strings.Contains(problems[0].Err.Error(), tt.want) {
				t.Errorf("%+v, %v", l, problems)
			}
		})
	}
	if l, p := OfScope(filepath.Join(t.TempDir(), "missing")); l != nil || p != nil {
		t.Errorf("%v, %v", l, p)
	}
}

func TestOfScopeLinks(t *testing.T) {
	outside, dir := t.TempDir(), t.TempDir()
	text := "---\nname: rules\ndescription: d\n---\nText\n"
	put(t, filepath.Join(outside, "rules", fileName), text)
	if err := os.Symlink(filepath.Join(outside, "rules"), filepath.Join(dir, "rules")); err != nil {
		t.Skip("links are not available:", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "file"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "rules", fileName), filepath.Join(dir, "file", fileName)); err != nil {
		t.Fatal(err)
	}
	if l, problems := OfScope(dir); len(l) != 0 || len(problems) != 2 {
		t.Errorf("%v, %v", l, problems)
	}
	whole := filepath.Join(t.TempDir(), "scope")
	if err := os.Symlink(outside, whole); err != nil {
		t.Fatal(err)
	}
	if l, problems := OfScope(whole); len(l) != 0 || len(problems) != 1 {
		t.Errorf("%v, %v", l, problems)
	}
}

func TestWritePlugin(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plugin")
	if err := WritePlugin(dir, Catalog()); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, ".claude-plugin", "plugin.json")); err != nil || !strings.Contains(string(data), `"client-ai"`) {
		t.Errorf("%s, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "skills", "testing", fileName)); err != nil || !strings.Contains(string(data), "# Testing") {
		t.Errorf("%s, %v", data, err)
	}
	if err := WritePlugin(dir, nil); err == nil {
		t.Error("it wrote over another plugin")
	}
}
