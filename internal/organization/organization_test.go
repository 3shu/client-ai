package organization

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

const (
	acmePolicy = `schema_version: 1
organization:
  id: acme
  name: Acme
  remotes:
    - github.com/acme/*
policy:
  limits:
    max_parallel_agents: 2
    max_delegation_depth: 1
    max_escalations: 2
  memory:
    share_between_projects: false
conventions:
  commit-format:
    rule: Usar Conventional Commits.
    locked: true
exceptions:
  - project: project-b
    key: models.allowed
    value: [haiku, sonnet, opus]
    reason: Migración de autenticación
    approved_by: Responsable técnico
    expires: "2027-03-31"
`
	acmeSecurity = `schema_version: 1
policy:
  permissions:
    execute: ask
    production: deny
  commands:
    deny: ["git push --force*"]
`
	acmeModels    = "schema_version: 1\npolicy:\n  models:\n    allowed: [haiku, sonnet]\n"
	acmeWorkflows = "schema_version: 1\npolicy:\n  quality:\n    tests_required: true\n  workflow:\n    required_steps: [plan, verify]\n"
)

// newPaths returns a fresh ~/.client-ai layout inside the temp home.
func newPaths(t *testing.T) core.Paths {
	t.Helper()
	p, err := core.NewPaths(filepath.Join(t.TempDir(), ".client-ai"))
	if err != nil {
		t.Fatal(err)
	}
	testenv.AssertIsolated(t, p.Root)
	return p
}

// writeOrg writes files (name -> content) into organizations/<dir>/.
func writeOrg(t *testing.T, p core.Paths, dir string, files map[string]string) {
	t.Helper()
	base := filepath.Join(p.OrganizationsDir(), dir)
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(base, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func fullAcme() map[string]string {
	return map[string]string{
		"policy.yaml":    acmePolicy,
		"security.yaml":  acmeSecurity,
		"models.yaml":    acmeModels,
		"workflows.yaml": acmeWorkflows,
	}
}

func TestLoadValidOrganization(t *testing.T) {
	p := newPaths(t)
	writeOrg(t, p, "acme", fullAcme())
	orgs, diags := LoadAll(p)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics:\n%s", diags.Format(""))
	}
	if len(orgs) != 1 {
		t.Fatalf("got %d organizations", len(orgs))
	}
	o := orgs[0]
	if o.ID != "acme" || o.Name != "Acme" || strings.Join(o.Remotes, ",") != "github.com/acme/*" {
		t.Errorf("organization = %+v", o)
	}
	if len(o.Files) != 4 {
		t.Errorf("loaded %d files, want 4", len(o.Files))
	}
	if len(o.Exceptions) != 1 {
		t.Fatalf("got %d exceptions", len(o.Exceptions))
	}
	ex := o.Exceptions[0]
	wantDay := time.Date(2027, 3, 31, 0, 0, 0, 0, time.Local)
	if ex.Project != "project-b" || ex.Key != "models.allowed" || !ex.Expires.Equal(wantDay) || ex.Reason == "" || ex.ApprovedBy == "" {
		t.Errorf("exception = %+v", ex)
	}
	if got := IDs(orgs); len(got) != 1 || got[0] != "acme" {
		t.Errorf("IDs = %v", got)
	}
}

func TestLoadAllWithoutOrganizations(t *testing.T) {
	orgs, diags := LoadAll(newPaths(t))
	if len(orgs) != 0 || len(diags) != 0 {
		t.Errorf("got %d orgs and diagnostics:\n%s", len(orgs), diags.Format(""))
	}
}

func TestOnlyPolicyFileIsRequired(t *testing.T) {
	p := newPaths(t)
	writeOrg(t, p, "acme", map[string]string{"policy.yaml": acmePolicy})
	orgs, diags := LoadAll(p)
	if len(diags) != 0 || len(orgs) != 1 {
		t.Fatalf("got %d orgs and diagnostics:\n%s", len(orgs), diags.Format(""))
	}
}

func TestLoadOrganizationErrors(t *testing.T) {
	replace := func(file, old, new string) map[string]string {
		files := fullAcme()
		if !strings.Contains(files[file], old) {
			panic("fixture does not contain " + old)
		}
		files[file] = strings.Replace(files[file], old, new, 1)
		return files
	}
	tests := []struct {
		name    string
		dir     string
		files   map[string]string
		want    []string
		wantOrg bool
		hint    string
	}{
		{name: "key in the wrong file", dir: "acme",
			files: replace("policy.yaml", "  memory:\n", "  permissions:\n    execute: ask\n  memory:\n"),
			want:  []string{"CFG-004"}, wantOrg: true, hint: "security.yaml"},
		{name: "organization block outside policy.yaml", dir: "acme",
			files: replace("models.yaml", "policy:\n", "organization:\n  id: acme\npolicy:\n"),
			want:  []string{"CFG-004"}, wantOrg: true, hint: "policy.yaml"},
		{name: "preferences in the organization", dir: "acme",
			files: replace("workflows.yaml", "policy:\n", "preferences:\n  model: opus\npolicy:\n"),
			want:  []string{"CFG-004"}, wantOrg: true},
		{name: "id differs from folder", dir: "acme",
			files: replace("policy.yaml", "id: acme", "id: acme-corp"),
			want:  []string{"CFG-003"}, wantOrg: true, hint: "nombre de la carpeta"},
		{name: "personal is reserved", dir: "personal",
			files: replace("policy.yaml", "id: acme", "id: personal"),
			want:  []string{"CFG-003"}},
		{name: "invalid folder name", dir: "Acme", files: fullAcme(),
			want: []string{"CFG-003"}},
		{name: "missing remotes", dir: "acme",
			files: replace("policy.yaml", "  remotes:\n    - github.com/acme/*\n", ""),
			want:  []string{"CFG-008"}, wantOrg: true, hint: "github.com/acme/*"},
		{name: "empty remotes", dir: "acme",
			files: replace("policy.yaml", "  remotes:\n    - github.com/acme/*\n", "  remotes: []\n"),
			want:  []string{"CFG-008"}, wantOrg: true},
		{name: "remote not normalized", dir: "acme",
			files: replace("policy.yaml", "- github.com/acme/*", "- git@github.com:acme/*"),
			want:  []string{"CFG-003"}, wantOrg: true, hint: "sin protocolo"},
		{name: "missing organization block", dir: "acme",
			files: replace("policy.yaml", "organization:\n  id: acme\n  name: Acme\n  remotes:\n    - github.com/acme/*\n", ""),
			want:  []string{"CFG-008"}, wantOrg: true},
		{name: "missing policy.yaml", dir: "acme",
			files: map[string]string{"security.yaml": acmeSecurity},
			want:  []string{"CFG-008"}},
		{name: "broken policy.yaml", dir: "acme",
			files: map[string]string{"policy.yaml": "schema_version: 1\norganization: [\n"},
			want:  []string{"CFG-001"}},
		{name: "unknown file", dir: "acme",
			files: func() map[string]string { f := fullAcme(); f["polcy.yaml"] = "x"; return f }(),
			want:  []string{"CFG-002"}, wantOrg: true, hint: "policy.yaml"},
		{name: "unknown organization field", dir: "acme",
			files: replace("policy.yaml", "  name: Acme\n", "  nmae: Acme\n"),
			want:  []string{"CFG-002"}, wantOrg: true, hint: "name"},
		{name: "incomplete exception", dir: "acme",
			files: replace("policy.yaml", "    approved_by: Responsable técnico\n", ""),
			want:  []string{"POL-103"}, wantOrg: true, hint: "approved_by"},
		{name: "exception against a fixed rule", dir: "acme",
			files: replace("policy.yaml", "key: models.allowed\n    value: [haiku, sonnet, opus]", "key: permissions.production\n    value: allow"),
			want:  []string{"POL-103"}, wantOrg: true},
		{name: "exception with unknown key", dir: "acme",
			files: replace("policy.yaml", "key: models.allowed", "key: models.alowed"),
			want:  []string{"CFG-002"}, wantOrg: true, hint: "models.allowed"},
		{name: "exception with a bad value", dir: "acme",
			files: replace("policy.yaml", "value: [haiku, sonnet, opus]", "value: [haiku, gpt]"),
			want:  []string{"CFG-003"}, wantOrg: true},
		{name: "exception with a bad date", dir: "acme",
			files: replace("policy.yaml", `expires: "2027-03-31"`, `expires: "31/03/2027"`),
			want:  []string{"CFG-003"}, wantOrg: true, hint: "AAAA-MM-DD"},
		{name: "repeated exception", dir: "acme",
			files: replace("policy.yaml", "exceptions:\n", "exceptions:\n  - project: project-b\n    key: models.allowed\n    value: [opus]\n    reason: r\n    approved_by: a\n    expires: 2027-01-01\n"),
			want:  []string{"CFG-005"}, wantOrg: true},
		{name: "secret in a file", dir: "acme",
			files: replace("security.yaml", "policy:\n", "api_token: abc123-not-real\npolicy:\n"),
			want:  []string{"CFG-007", "CFG-002"}, wantOrg: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newPaths(t)
			writeOrg(t, p, tt.dir, tt.files)
			orgs, diags := LoadAll(p)
			var codes []string
			for _, d := range diags {
				codes = append(codes, d.Code)
			}
			if strings.Join(codes, ",") != strings.Join(tt.want, ",") {
				t.Fatalf("codes = %v, want %v\n%s", codes, tt.want, diags.Format(""))
			}
			if (len(orgs) == 1) != tt.wantOrg {
				t.Errorf("loaded %d organizations, wantOrg %v", len(orgs), tt.wantOrg)
			}
			if tt.hint != "" && !strings.Contains(diags[0].Hint, tt.hint) {
				t.Errorf("hint = %q, want it to contain %q", diags[0].Hint, tt.hint)
			}
			if strings.Contains(diags.Format(""), "abc123-not-real") {
				t.Error("a diagnostic shows a secret")
			}
		})
	}
}

func TestLooseFileInOrganizationsDir(t *testing.T) {
	p := newPaths(t)
	writeOrg(t, p, "acme", fullAcme())
	if err := os.WriteFile(filepath.Join(p.OrganizationsDir(), "acme.yaml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.OrganizationsDir(), ".DS_Store"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	orgs, diags := LoadAll(p)
	if len(orgs) != 1 || len(diags) != 1 || diags[0].Code != core.CodeWrongPlace {
		t.Fatalf("got %d orgs and diagnostics:\n%s", len(orgs), diags.Format(""))
	}
}
