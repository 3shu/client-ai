package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/core"
)

const testRoot = "/cfg"

func parse(t *testing.T, src string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatalf("bad test YAML: %v", err)
	}
	return doc.Content[0]
}

// layer builds a layer from YAML; "" is an empty layer.
func layer(t *testing.T, l Layer, file, src string) *Values {
	t.Helper()
	v := NewValues(l)
	if src != "" {
		v.Add(filepath.Join(testRoot, filepath.FromSlash(file)), parse(t, src))
	}
	return v
}

type layers struct{ org, profile, project, task string }

// input uses "-" as the org source for a personal project.
func input(t *testing.T, l layers) Input {
	t.Helper()
	in := Input{
		Root: testRoot, Project: "project-a", Scope: "acme", Now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local),
		Organization: layer(t, LayerOrganization, "organizations/acme/policy.yaml", strings.TrimPrefix(l.org, "-")),
		Profile:      layer(t, LayerProfile, "profiles/acme.yaml", l.profile),
		Repository:   layer(t, LayerProject, "projects/project-a.yaml", l.project),
		Task:         layer(t, LayerTask, "tarea", l.task),
	}
	if l.org == "-" {
		in.Scope, in.Organization = "personal", nil
	}
	return in
}

func codes(ds core.Diagnostics) string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Code)
	}
	return strings.Join(out, ",")
}

func TestLayerValues(t *testing.T) {
	v := layer(t, LayerProject, "p.yaml", `
policy:
  models:
    allowed: [opus, haiku, opus]
  limits:
    max_parallel_agents: 4
  quality:
    tests_required: True
  mcp:
    allowed_servers: []
  network:
    allowed_hosts: [API.Example.com, "*.example.com"]
preferences:
  model: opus
conventions:
  naming:
    rule: camelCase
    locked: true
`)
	want := map[string]any{
		"policy.models.allowed":             []string{"haiku", "opus"},
		"policy.limits.max_parallel_agents": 4,
		"policy.quality.tests_required":     true,
		"policy.mcp.allowed_servers":        []string{},
		"policy.network.allowed_hosts":      []string{"*.example.com"},
		"preferences.model":                 "opus",
		"conventions.naming":                "camelCase",
	}
	got := map[string]any{}
	for k, x := range v.Items {
		got[k] = x.Data
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("values = %#v\nwant %#v", got, want)
	}
	if x := v.Items["policy.limits.max_parallel_agents"]; x.Line != 6 || filepath.Base(x.File) != "p.yaml" || x.Layer != LayerProject {
		t.Errorf("source = %+v", x)
	}
	if !v.Items["conventions.naming"].Locked {
		t.Error("locked was lost")
	}
	if _, ok := v.Items["policy.commands.deny"]; ok {
		t.Error("an absent key has a value")
	}
}

func TestMergePolicy(t *testing.T) {
	const agents = "limits.max_parallel_agents"
	limit := func(n string) string { return "policy: {limits: {max_parallel_agents: " + n + "}}" }
	perm := func(k, v string) string { return "policy: {permissions: {" + k + ": " + v + "}}" }
	list := func(group, key, v string) string { return "policy: {" + group + ": {" + key + ": " + v + "}}" }
	tests := []struct {
		name  string
		l     layers
		key   string
		want  any
		diags string
	}{
		{"min: product value without layers", layers{}, agents, 3, ""},
		{"min: organization silent, default is a ceiling", layers{project: limit("4")}, agents, 3, "AVI-301"},
		{"min: personal may exceed the default", layers{org: "-", profile: limit("4")}, agents, 4, ""},
		{"min: personal project restricts its profile", layers{org: "-", profile: limit("4"), project: limit("2")}, agents, 2, ""},
		{"min: personal project asks for more than its profile", layers{org: "-", profile: limit("2"), project: limit("4")}, agents, 2, "AVI-301"},
		{"min: task cannot exceed the default", layers{org: "-", task: limit("5")}, agents, 3, "AVI-301"},
		{"min: task restricts", layers{org: limit("2"), task: limit("1")}, agents, 1, ""},
		{"min: zero is a value", layers{org: limit("0")}, agents, 0, ""},
		{"min: profile is checked before the project", layers{org: limit("5"), profile: limit("2"), project: limit("3")}, agents, 2, "AVI-301"},
		{"strictest: deny wins", layers{org: perm("execute", "ask"), project: perm("execute", "deny"), task: perm("execute", "allow")}, "permissions.execute", "deny", "AVI-301"},
		{"strictest: personal allow over default ask", layers{org: "-", project: perm("execute", "allow")}, "permissions.execute", "allow", ""},
		{"intersection", layers{org: list("mcp", "allowed_servers", "[github, jira]"), project: list("mcp", "allowed_servers", "[github, postgres-dev]")}, "mcp.allowed_servers", []string{"github"}, "AVI-301"},
		{"intersection: empty list allows nothing", layers{org: list("mcp", "allowed_servers", "[github]"), project: list("mcp", "allowed_servers", "[]")}, "mcp.allowed_servers", []string{}, ""},
		{"directories: organization silent", layers{project: list("workspace", "additional_directories", "[~/x]")}, "workspace.additional_directories", []string{}, "AVI-301"},
		{"directories: both", layers{org: list("workspace", "additional_directories", "[~/x/, ~/y]"), project: list("workspace", "additional_directories", "[~/x]")}, "workspace.additional_directories", []string{"~/x"}, ""},
		{"intersection: organization silent", layers{project: list("network", "allowed_hosts", "[github.com]")}, "network.allowed_hosts", []string{}, "AVI-301"},
		{"union", layers{org: list("commands", "deny", `["a *"]`), project: list("commands", "deny", `["b *", "a *"]`)}, "commands.deny", []string{"a *", "b *"}, ""},
		{"union: workflow order, verify always", layers{org: list("workflow", "required_steps", "[implement, plan]")}, "workflow.required_steps", []string{"plan", "implement", "verify"}, ""},
		{"true wins", layers{org: list("quality", "tests_required", "true"), project: list("quality", "tests_required", "false")}, "quality.tests_required", true, "AVI-301"},
		{"true wins: project may require", layers{project: list("quality", "tests_required", "true")}, "quality.tests_required", true, ""},
		{"max", layers{org: list("quality", "review_minimum", "medium"), profile: list("quality", "review_minimum", "high"), project: list("quality", "review_minimum", "low")}, "quality.review_minimum", "high", "AVI-301"},
		{"false wins", layers{org: list("memory", "share_between_projects", "true"), project: list("memory", "share_between_projects", "false")}, "memory.share_between_projects", false, ""},
		{"false wins: organization silent", layers{project: list("memory", "share_between_projects", "true")}, "memory.share_between_projects", false, "AVI-301"},
		{"fixed: organization cannot allow production", layers{org: perm("production", "allow")}, "permissions.production", "deny", "AVI-301"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eff, diags := Resolve(input(t, tt.l))
			if eff == nil {
				t.Fatalf("no policy:\n%v", diags)
			}
			r, _ := eff.Get("policy." + tt.key)
			if !reflect.DeepEqual(r.Value, tt.want) {
				t.Errorf("value = %#v, want %#v", r.Value, tt.want)
			}
			if got := codes(diags); got != tt.diags {
				t.Errorf("codes = %q, want %q\n%v", got, tt.diags, diags)
			}
		})
	}
}

// No combination of layers changes the fixed rules.
func TestFixedRules(t *testing.T) {
	srcs := []string{"", "policy: {permissions: {production: allow}, workflow: {required_steps: []}}",
		"policy: {permissions: {production: ask}, workflow: {required_steps: [plan]}}"}
	for _, org := range append([]string{"-"}, srcs...) {
		for _, prof := range srcs {
			for _, proj := range srcs {
				for _, task := range srcs {
					eff, _ := Resolve(input(t, layers{org, prof, proj, task}))
					p, _ := eff.Get("policy.permissions.production")
					w, _ := eff.Get("policy.workflow.required_steps")
					if p.Value != "deny" || !contains(w.Value.([]string), "verify") {
						t.Fatalf("org %q profile %q project %q task %q: production %v, steps %v", org, prof, proj, task, p.Value, w.Value)
					}
					if len(eff.Rules) != 9 {
						t.Fatalf("%d fixed rules", len(eff.Rules))
					}
				}
			}
		}
	}
}

func TestNoModelAllowed(t *testing.T) {
	eff, diags := Resolve(input(t, layers{
		org:     "policy: {models: {allowed: [haiku, sonnet]}}",
		project: "policy: {models: {allowed: [opus]}}",
	}))
	if eff != nil || !diags.HasErrors() {
		t.Fatalf("eff = %v, diags = %v", eff, diags)
	}
	var msg string
	for _, d := range diags {
		if d.Code == core.CodeNoModelAllowed {
			msg = d.Msg
		}
	}
	for _, want := range []string{"haiku, sonnet", "organizations/acme/policy.yaml", "opus", "projects/project-a.yaml"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q: %s", want, msg)
		}
	}
	if eff, diags = Resolve(input(t, layers{org: "-", project: "policy: {models: {allowed: []}}"})); eff != nil || codes(diags) != "POL-102" {
		t.Errorf("empty list: eff = %v, codes = %s", eff, codes(diags))
	}
}

func TestHostPatterns(t *testing.T) {
	merge := []struct {
		name, a, b string
		want       []string
		diags      string
	}{
		{"exact and wildcard", `["*.example.com"]`, "[api.example.com]", []string{"api.example.com"}, ""},
		{"wildcard and exact", "[api.example.com]", `["*.example.com"]`, []string{"api.example.com"}, "AVI-301"},
		{"wildcard inside another", `["*.example.com"]`, `["*.eu.example.com"]`, []string{"*.eu.example.com"}, ""},
		{"wildcard does not cover its domain", `["*.example.com"]`, "[example.com]", []string{}, "AVI-301"},
		{"suffix is not a subdomain", `["*.example.com"]`, "[badexample.com]", []string{}, "AVI-301"},
		{"nothing in common", "[a.com]", "[b.com]", []string{}, "AVI-301"},
	}
	for _, tt := range merge {
		t.Run(tt.name, func(t *testing.T) {
			eff, diags := Resolve(input(t, layers{
				org:     "policy: {network: {allowed_hosts: " + tt.a + "}}",
				project: "policy: {network: {allowed_hosts: " + tt.b + "}}",
			}))
			r, _ := eff.Get("policy.network.allowed_hosts")
			if !reflect.DeepEqual(r.Value, tt.want) || codes(diags) != tt.diags {
				t.Errorf("value = %v, codes = %s; want %v, %s", r.Value, codes(diags), tt.want, tt.diags)
			}
		})
	}
	for host, ok := range map[string]bool{
		"github.com": true, "*.github.com": true, "localhost": true, "127.0.0.1": true, "GitHub.com": true,
		"*": false, "api.*.com": false, "*github.com": false, "https://github.com": false, "github.com:443": false,
		"github.com/acme": false, "github..com": false, "*.": false, ".github.com": false, "github.com.": false, "a b": false,
	} {
		diags := validate(t, orgSec, "policy: {network: {allowed_hosts: ['"+host+"']}}")
		if got := codes(diags); (got == "") != ok || (!ok && got != "CFG-003") {
			t.Errorf("%q: codes = %q, want valid = %v", host, got, ok)
		}
	}
}

func TestAdditionalDirectories(t *testing.T) {
	// On Windows a path without a drive, such as \cfg, is not absolute.
	cache, err := filepath.Abs(filepath.Join(testRoot, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	for dir, ok := range map[string]bool{
		"~/go/pkg/mod": true, "~/.cache/": true, cache: true,
		"~": false, "~/": false, "~/.": false, "/": false, "cache": false, "./x": false, "~other/x": false,
		"~/a/../..": false, "~/*": false, "~/a/[b]": false,
		filepath.VolumeName(cache) + string(filepath.Separator): false, // D:\ on Windows
	} {
		diags := validate(t, orgSec, "policy: {workspace: {additional_directories: ['"+dir+"']}}")
		if got := codes(diags); (got == "") != ok || (!ok && got != "CFG-003") {
			t.Errorf("%q: codes = %q, want valid = %v", dir, got, ok)
		}
	}
}

func TestExceptions(t *testing.T) {
	last := time.Date(2027, 3, 31, 0, 0, 0, 0, time.Local)
	exception := func(project string) Exception {
		return Exception{Project: project, Key: "models.allowed", Value: parse(t, "[haiku, sonnet, opus]"), Expires: last,
			File: filepath.Join(testRoot, "organizations", "acme", "policy.yaml")}
	}
	const org = "policy: {models: {allowed: [haiku, sonnet]}}"
	tests := []struct {
		name    string
		ex      Exception
		project string
		now     time.Time
		want    []string
		diags   string
	}{
		{"in force", exception("project-a"), "", last.AddDate(0, -1, 0), []string{"haiku", "sonnet", "opus"}, ""},
		{"last day at 23:59", exception("project-a"), "", time.Date(2027, 3, 31, 23, 59, 59, 0, time.Local), []string{"haiku", "sonnet", "opus"}, ""},
		{"next day at 00:00", exception("project-a"), "", time.Date(2027, 4, 1, 0, 0, 0, 0, time.Local), []string{"haiku", "sonnet"}, "AVI-303"},
		{"another project", exception("project-b"), "", last, []string{"haiku", "sonnet"}, ""},
		{"the repository still restricts", exception("project-a"), "policy: {models: {allowed: [opus]}}", last, []string{"opus"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := input(t, layers{org: org, project: tt.project})
			in.Exceptions, in.Now = []Exception{tt.ex}, tt.now
			eff, diags := Resolve(in)
			r, _ := eff.Get("policy.models.allowed")
			if !reflect.DeepEqual(r.Value, tt.want) || codes(diags) != tt.diags {
				t.Errorf("value = %v, codes = %s; want %v, %s", r.Value, codes(diags), tt.want, tt.diags)
			}
			if _, ok := in.Organization.Items["policy.models.allowed"]; !ok || len(in.Organization.Items["policy.models.allowed"].Data.([]string)) != 2 {
				t.Error("Resolve changed its input")
			}
		})
	}
}

func TestPreferences(t *testing.T) {
	allow := func(m string) string { return "policy: {models: {allowed: " + m + "}}" }
	tests := []struct {
		name  string
		l     layers
		key   string
		want  any // nil: not in the result
		diags string
	}{
		{"product value", layers{}, "model", "sonnet", ""},
		{"most specific wins", layers{profile: "preferences: {model: haiku}", project: "preferences: {model: opus}"}, "model", "opus", ""},
		{"task wins", layers{project: "preferences: {model: opus}", task: "preferences: {model: haiku}"}, "model", "haiku", ""},
		{"nearest below", layers{org: allow("[haiku, sonnet]"), task: "preferences: {model: opus}"}, "model", "sonnet", "AVI-302"},
		{"nearest below skips a gap", layers{org: allow("[haiku]"), project: "preferences: {model: opus}"}, "model", "haiku", "AVI-302"},
		{"lowest above", layers{org: allow("[sonnet, opus]"), project: "preferences: {model: haiku}"}, "model", "sonnet", "AVI-302"},
		{"adjusted product value gives no warning", layers{org: allow("[haiku]")}, "model", "haiku", ""},
		{"agents trimmed", layers{org: "policy: {limits: {max_parallel_agents: 2}}", project: "preferences: {parallel_agents: 4}"}, "parallel_agents", 2, "AVI-302"},
		{"product agents trimmed without warning", layers{org: "policy: {limits: {max_parallel_agents: 2}}"}, "parallel_agents", 2, ""},
		{"role from the product", layers{}, "models_by_role.explorer", "haiku", ""},
		{"role by role: from the profile", layers{profile: "preferences: {models_by_role: {explorer: haiku, architect: haiku}}", project: "preferences: {models_by_role: {architect: opus}}"}, "models_by_role.explorer", "haiku", ""},
		{"role by role: adjusted", layers{org: allow("[haiku, sonnet]"), profile: "preferences: {models_by_role: {explorer: haiku}}", project: "preferences: {models_by_role: {architect: opus}}"}, "models_by_role.architect", "sonnet", "AVI-302"},
		{"tools of unauthorized servers removed", layers{org: "policy: {mcp: {allowed_servers: [github]}}", project: "preferences: {tools: [Read, mcp__github__get, mcp__github, mcp__github-evil__get, mcp__jira__get]}"}, "tools", []string{"Read", "mcp__github__get", "mcp__github"}, "AVI-302"},
		{"tool lists are replaced", layers{profile: "preferences: {tools: [Read]}", project: "preferences: {tools: []}"}, "tools", []string{}, ""},
		{"text passes as is", layers{project: "preferences: {workflow: quick}"}, "workflow", "quick", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eff, diags := Resolve(input(t, tt.l))
			r, ok := eff.Get("preferences." + tt.key)
			if ok != (tt.want != nil) || !reflect.DeepEqual(r.Value, tt.want) {
				t.Errorf("value = %#v, want %#v", r.Value, tt.want)
			}
			if got := codes(diags); got != tt.diags {
				t.Errorf("codes = %q, want %q\n%v", got, tt.diags, diags)
			}
		})
	}
}

func TestConventions(t *testing.T) {
	conv := func(id, rule, extra string) string {
		return "conventions: {" + id + ": {rule: " + rule + extra + "}}"
	}
	tests := []struct {
		name  string
		l     layers
		want  map[string]string
		diags string
	}{
		{"accumulate", layers{org: conv("a", "org", ""), profile: conv("b", "profile", ""), project: conv("c", "project", "")},
			map[string]string{"a": "org", "b": "profile", "c": "project"}, ""},
		{"repository, organization, profile", layers{org: conv("a", "org", ""), profile: conv("a", "profile", ""), project: conv("a", "project", "")},
			map[string]string{"a": "project"}, ""},
		{"organization over profile", layers{org: conv("a", "org", ""), profile: conv("a", "profile", "")}, map[string]string{"a": "org"}, ""},
		{"locked", layers{org: conv("a", "org", ", locked: true"), profile: conv("a", "profile", ""), project: conv("a", "project", "")},
			map[string]string{"a": "org"}, "AVI-304,AVI-304"},
		{"personal", layers{org: "-", profile: conv("a", "profile", "")}, map[string]string{"a": "profile"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eff, diags := Resolve(input(t, tt.l))
			got := map[string]string{}
			for _, r := range eff.Items {
				if r.Key.Block == BlockConventions {
					got[r.Key.Path] = r.Value.(string)
				}
			}
			if !reflect.DeepEqual(got, tt.want) || codes(diags) != tt.diags {
				t.Errorf("conventions = %v, codes = %s; want %v, %s", got, codes(diags), tt.want, tt.diags)
			}
		})
	}
}

func TestHash(t *testing.T) {
	hash := func(in Input) string {
		eff, diags := Resolve(in)
		if eff == nil {
			t.Fatal(diags)
		}
		return eff.Hash
	}
	base := layers{
		org:     "policy: {mcp: {allowed_servers: [github, jira]}, commands: {deny: [a, b]}}",
		project: "preferences: {model: opus, tools: [Read, Edit]}\nconventions: {x: {rule: one}, y: {rule: two}}",
	}
	want := hash(input(t, base))
	if len(want) != 64 {
		t.Fatalf("hash = %q", want)
	}
	same := input(t, layers{
		org:     "policy: {commands: {deny: [b, a]}, mcp: {allowed_servers: [jira, github]}}",
		project: "conventions: {y: {rule: two}, x: {rule: one}}\npreferences: {tools: [Edit, Read], model: opus}",
	})
	same.Root = "/another/computer"
	if got := hash(same); got != want {
		t.Error("the hash depends on the order or on the root")
	}
	moved := base
	moved.project, moved.task = "conventions: {x: {rule: one}, y: {rule: two}}", "preferences: {model: opus, tools: [Read, Edit]}"
	if hash(input(t, moved)) != want {
		t.Error("the hash depends on where a value comes from")
	}
	for name, change := range map[string]func(*Input){
		"value":      func(in *Input) { in.Task = layer(t, LayerTask, "tarea", "preferences: {model: haiku}") },
		"convention": func(in *Input) { in.Profile = layer(t, LayerProfile, "p", "conventions: {z: {rule: three}}") },
		"project":    func(in *Input) { in.Project = "other" },
		"scope":      func(in *Input) { in.Scope = "globex" },
	} {
		in := input(t, base)
		change(&in)
		if hash(in) == want {
			t.Errorf("the hash ignores a change of %s", name)
		}
	}
}

func TestExplain(t *testing.T) {
	in := input(t, layers{
		org:     "policy: {limits: {max_parallel_agents: 2}, mcp: {allowed_servers: [github, jira]}}\nconventions: {commits: {rule: Conventional, locked: true}}",
		profile: "preferences: {model: haiku}",
		project: "preferences: {model: opus}\npolicy: {limits: {max_parallel_agents: 4}, mcp: {allowed_servers: [github, postgres-dev]}}\nconventions: {commits: {rule: Free}}",
	})
	in.Organization.Add(filepath.Join(testRoot, "organizations", "acme", "models.yaml"), parse(t, "policy: {models: {allowed: [haiku, sonnet]}}"))
	eff, _ := Resolve(in)
	for key, want := range map[string]string{
		"preferences.model": `Modelo: sonnet

  Pedido:     opus     projects/project-a.yaml
  Descartado: haiku    profiles/acme.yaml (menor precedencia)
  Límite:     haiku, sonnet    organizations/acme/models.yaml
  Ajuste:     opus no está autorizado; se usa el permitido más cercano
`,
		"policy.limits.max_parallel_agents": `policy.limits.max_parallel_agents: 2

  Origen:     2    organizations/acme/policy.yaml
  Descartado: 4    projects/project-a.yaml (amplía el límite)
`,
		"policy.mcp.allowed_servers": `policy.mcp.allowed_servers: github

  Origen:     github, jira            organizations/acme/policy.yaml
  Origen:     github, postgres-dev    projects/project-a.yaml
  Descartado: postgres-dev            projects/project-a.yaml (amplía el límite)
`,
		"policy.permissions.production": `policy.permissions.production: deny

  Origen:     deny    valor inicial del producto (regla fija)
`,
		"policy.commands.deny": `policy.commands.deny: ninguno

  Origen:     ninguno    valor inicial del producto
`,
		"conventions.commits": `conventions.commits: Conventional

  Origen:     Conventional    organizations/acme/policy.yaml (bloqueada)
  Descartado: Free            projects/project-a.yaml (la organización la bloquea)
`,
	} {
		r, ok := eff.Get(key)
		if !ok {
			t.Errorf("%s is missing", key)
			continue
		}
		if got := eff.Explain(r); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", key, got, want)
		}
	}
}

func TestLoadProfile(t *testing.T) {
	dir := t.TempDir()
	v, diags := LoadProfile(filepath.Join(dir, "missing.yaml"))
	if len(diags) != 0 || v == nil || len(v.Items) != 0 {
		t.Errorf("missing profile: %+v, %v", v, diags)
	}
	write(t, filepath.Join(dir, "acme.yaml"), "schema_version: 1\npreferences:\n  model: opus\n")
	v, diags = LoadProfile(filepath.Join(dir, "acme.yaml"))
	if len(diags) != 0 || v.Items["preferences.model"].Data != "opus" || v.Layer != LayerProfile {
		t.Errorf("profile: %+v, %v", v, diags)
	}
	write(t, filepath.Join(dir, "bad.yaml"), "schema_version: 1\npreferences:\n  modle: opus\n")
	if _, diags = LoadProfile(filepath.Join(dir, "bad.yaml")); codes(diags) != "CFG-002" {
		t.Errorf("bad profile: %v", diags)
	}
}

func write(t *testing.T, file, content string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// In the personal scope each repository has its own: the profile neither limits
// it nor adds to it. An organization still limits all of its repositories.
func TestValuesOfTheRepository(t *testing.T) {
	const wide = "policy: {permissions: {execute: allow}, workspace: {additional_directories: [~/a]}, network: {allowed_hosts: [a.com]}}"
	const none = "policy: {permissions: {execute: ask}, workspace: {additional_directories: []}, network: {allowed_hosts: []}}"
	for _, tt := range []struct {
		name   string
		layers layers
		want   string
		codes  string
	}{
		{"narrower than the profile", layers{org: "-", profile: wide, project: none}, "ask [] []", ""},
		{"wider than the profile", layers{org: "-", profile: none, project: wide}, "allow [~/a] [a.com]", ""},
		{"without its own", layers{org: "-", profile: wide}, "allow [~/a] [a.com]", ""},
		{"the organization says nothing", layers{org: "", profile: none, project: wide}, "ask [] []", "AVI-301,AVI-301,AVI-301"},
		{"the task still restricts", layers{org: "-", project: wide, task: none}, "ask [] []", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			eff, diags := Resolve(input(t, tt.layers))
			var got []any
			for _, key := range []string{"permissions.execute", "workspace.additional_directories", "network.allowed_hosts"} {
				r, _ := eff.Get("policy." + key)
				got = append(got, r.Value)
			}
			if s := strings.Trim(fmt.Sprint(got), "[]"); s != strings.Trim(tt.want, "[]") || codes(diags) != tt.codes {
				t.Errorf("got %v, %s", got, codes(diags))
			}
		})
	}
}
