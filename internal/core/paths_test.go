package core

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func mustDefaultPaths(t *testing.T) Paths {
	t.Helper()
	p, err := DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaultPathsUseTempHome(t *testing.T) {
	p := mustDefaultPaths(t)
	if want := filepath.Join(testenv.Home(), ".client-ai"); p.Root != want {
		t.Fatalf("Root = %s, want %s", p.Root, want)
	}
}

func TestPathsStayInsideRoot(t *testing.T) {
	p := mustDefaultPaths(t)
	must := func(s string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	tests := []struct {
		name string
		got  string
		want string // relative to Root
	}{
		{"config", p.ConfigFile(), "config.yaml"},
		{"profiles", p.ProfilesDir(), "profiles"},
		{"profile", must(p.ProfileFile("acme")), "profiles/acme.yaml"},
		{"organizations", p.OrganizationsDir(), "organizations"},
		{"organization", must(p.OrganizationDir("acme")), "organizations/acme"},
		{"organization policy", must(p.OrganizationFile("acme", "policy")), "organizations/acme/policy.yaml"},
		{"organization workflows", must(p.OrganizationFile("acme", "workflows")), "organizations/acme/workflows.yaml"},
		{"projects", p.ProjectsDir(), "projects"},
		{"project", must(p.ProjectFile("my-app")), "projects/my-app.yaml"},
		{"skills", p.SkillsDir(), "skills"},
		{"memory", p.MemoryDir(), "memory"},
		{"work", p.WorkDir(), "work"},
		{"data", p.DataDir(), "data"},
		{"database", p.Database(), "data/client-ai.db"},
		{"backups", p.BackupsDir(), "data/backups"},
		{"logs", p.LogsDir(), "logs"},
		{"cache", p.CacheDir(), "cache"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if want := filepath.Join(p.Root, filepath.FromSlash(tt.want)); tt.got != want {
				t.Errorf("got %s, want %s", tt.got, want)
			}
			testenv.AssertIsolated(t, tt.got)
		})
	}
}

func TestDirsAreInsideRootParentsFirst(t *testing.T) {
	p := mustDefaultPaths(t)
	seen := map[string]bool{}
	for _, d := range p.Dirs() {
		testenv.AssertIsolated(t, d)
		if d != p.Root && !strings.HasPrefix(d, p.Root+string(filepath.Separator)) {
			t.Errorf("%s is outside %s", d, p.Root)
		}
		if d != p.Root && !seen[filepath.Dir(d)] {
			t.Errorf("%s is listed before its parent", d)
		}
		seen[d] = true
	}
}

func TestValidateID(t *testing.T) {
	tests := []struct {
		id      string
		wantErr bool
	}{
		{"my-app", false},
		{"acme", false},
		{"app2", false},
		{"", true},
		{"My-App", true},
		{"my_app", true},
		{"-app", true},
		{"app-", true},
		{"my--app", true},
		{"..", true},
		{"../etc", true},
		{"a/b", true},
		{`a\b`, true},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			if err := ValidateID(tt.id); (err != nil) != tt.wantErr {
				t.Errorf("ValidateID(%q) error = %v, wantErr %v", tt.id, err, tt.wantErr)
			}
		})
	}
}

func TestPathsRejectBadInput(t *testing.T) {
	p := mustDefaultPaths(t)
	if _, err := p.ProjectFile("../escape"); err == nil {
		t.Error("ProjectFile accepted a traversal id")
	}
	if _, err := p.ProfileFile("Acme"); err == nil {
		t.Error("ProfileFile accepted an uppercase id")
	}
	if _, err := p.OrganizationFile("acme", "secrets"); err == nil {
		t.Error("OrganizationFile accepted an unknown file")
	}
	if _, err := NewPaths("relative/.client-ai"); err == nil {
		t.Error("NewPaths accepted a relative root")
	}
}
