package policy

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/core"
)

// validate parses src and runs ValidateBlock on every top-level key.
func validate(t *testing.T, scope Scope, src string) core.Diagnostics {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatalf("bad test YAML: %v", err)
	}
	root := doc.Content[0]
	var diags core.Diagnostics
	for i := 0; i+1 < len(root.Content); i += 2 {
		diags = append(diags, ValidateBlock("test.yaml", scope, root.Content[i], root.Content[i+1])...)
	}
	return diags
}

var (
	profile  = Scope{Layer: LayerProfile}
	project  = Scope{Layer: LayerProject}
	task     = Scope{Layer: LayerTask}
	orgPol   = Scope{Layer: LayerOrganization, OrgFile: "policy"}
	orgSec   = Scope{Layer: LayerOrganization, OrgFile: "security"}
	orgMod   = Scope{Layer: LayerOrganization, OrgFile: "models"}
	orgFlows = Scope{Layer: LayerOrganization, OrgFile: "workflows"}
)

type want struct {
	code string
	line int
	col  int
	hint string // substring; "" skips the check
}

func TestValidateBlock(t *testing.T) {
	tests := []struct {
		name  string
		scope Scope
		src   string
		want  []want
	}{
		// Valid files from docs/politicas.md, with generic names.
		{name: "profile personal", scope: profile, src: `
preferences:
  model: opus
  language: es
  output_format: markdown
  parallel_agents: 4
policy:
  limits:
    max_parallel_agents: 4
  mcp:
    allowed_servers: [github, postgres-dev]
`},
		{name: "org policy.yaml", scope: orgPol, src: `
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
  naming:
    rule: Usar camelCase.
`},
		{name: "org security.yaml", scope: orgSec, src: `
policy:
  permissions:
    read: allow
    write: allow
    execute: ask
    infrastructure: deny
    production: deny
  commands:
    deny: ["git push --force*"]
  network:
    allowed_hosts: [github.com, registry.npmjs.org]
  mcp:
    allowed_servers: [github, jira]
`},
		{name: "org models.yaml", scope: orgMod, src: "policy:\n  models:\n    allowed: [haiku, sonnet]\n"},
		{name: "org workflows.yaml", scope: orgFlows, src: `
policy:
  quality:
    tests_required: true
    review_minimum: medium
  workflow:
    required_steps: [plan, verify]
`},
		{name: "project that contradicts the organization is still valid", scope: project, src: `
preferences:
  model: opus
  parallel_agents: 4
  models_by_role:
    architect: opus
    security_reviewer: sonnet
policy:
  limits:
    max_parallel_agents: 4
  permissions:
    execute: deny
    production: allow
  commands:
    deny: ["terraform *"]
  quality:
    tests_required: false
conventions:
  layers:
    rule: Los controladores no acceden a la base de datos.
`},
		{name: "task restricts", scope: task, src: "preferences:\n  model: haiku\n  language: en\npolicy:\n  limits:\n    max_parallel_agents: 1\n"},
		{name: "empty list allows nothing but is valid", scope: project, src: "policy:\n  mcp:\n    allowed_servers: []\n"},
		{name: "empty block", scope: project, src: "policy: {}\n"},

		// CFG-002
		{name: "typo in leaf", scope: project, src: "policy:\n  limits:\n    max_paralel_agents: 2\n",
			want: []want{{"CFG-002", 3, 5, "¿Quisiste decir max_parallel_agents?"}}},
		{name: "typo in group", scope: project, src: "policy:\n  limitz:\n    max_parallel_agents: 2\n",
			want: []want{{"CFG-002", 2, 3, "¿Quisiste decir limits?"}}},
		{name: "unknown key without suggestion", scope: project, src: "policy:\n  rocket: true\n",
			want: []want{{"CFG-002", 2, 3, ""}}},
		{name: "unknown role", scope: profile, src: "preferences:\n  models_by_role:\n    wizard: opus\n",
			want: []want{{"CFG-002", 3, 5, ""}}},
		{name: "unknown block", scope: project, src: "polices: {}\n",
			want: []want{{"CFG-002", 1, 1, "¿Quisiste decir policy?"}}},

		// CFG-004
		{name: "preferences in organization", scope: orgPol, src: "preferences:\n  model: opus\n",
			want: []want{{"CFG-004", 1, 1, "perfil"}}},
		{name: "group in the wrong organization file", scope: orgPol, src: "policy:\n  permissions:\n    execute: ask\n",
			want: []want{{"CFG-004", 2, 3, "security.yaml"}}},
		{name: "models in security.yaml", scope: orgSec, src: "policy:\n  models:\n    allowed: [haiku]\n",
			want: []want{{"CFG-004", 2, 3, "models.yaml"}}},
		{name: "conventions outside policy.yaml", scope: orgSec, src: "conventions:\n  naming:\n    rule: x\n",
			want: []want{{"CFG-004", 1, 1, "policy.yaml"}}},
		{name: "output format in project", scope: project, src: "preferences:\n  output_format: text\n",
			want: []want{{"CFG-004", 2, 3, "perfil, tarea"}}},
		{name: "preference written as policy", scope: project, src: "policy:\n  model: opus\n",
			want: []want{{"CFG-004", 2, 3, "preferences.model"}}},
		{name: "policy written as preference", scope: profile, src: "preferences:\n  limits:\n    max_parallel_agents: 2\n",
			want: []want{{"CFG-004", 2, 3, "policy.limits"}}},
		{name: "conventions in task", scope: task, src: "conventions:\n  naming:\n    rule: x\n",
			want: []want{{"CFG-004", 1, 1, ""}}},
		{name: "locked outside organization", scope: project, src: "conventions:\n  naming:\n    rule: x\n    locked: true\n",
			want: []want{{"CFG-004", 4, 5, "organización"}}},

		// CFG-003
		{name: "enum value", scope: project, src: "policy:\n  permissions:\n    execute: maybe\n",
			want: []want{{"CFG-003", 3, 14, "allow, ask, deny"}}},
		{name: "negative int", scope: project, src: "policy:\n  limits:\n    max_escalations: -1\n",
			want: []want{{"CFG-003", 3, 22, "mayor o igual que 0"}}},
		{name: "int as string", scope: project, src: "policy:\n  limits:\n    max_escalations: \"2\"\n",
			want: []want{{"CFG-003", 3, 22, ""}}},
		{name: "float", scope: profile, src: "preferences:\n  parallel_agents: 2.5\n",
			want: []want{{"CFG-003", 2, 20, ""}}},
		{name: "yes is not a boolean", scope: project, src: "policy:\n  quality:\n    tests_required: yes\n",
			want: []want{{"CFG-003", 3, 21, "true o false"}}},
		{name: "null leaf", scope: project, src: "policy:\n  limits:\n    max_escalations:\n",
			want: []want{{"CFG-003", 3, 0, ""}}},
		{name: "null block", scope: project, src: "policy:\n",
			want: []want{{"CFG-003", 1, 0, ""}}},
		{name: "group is not a mapping", scope: project, src: "policy:\n  limits: 3\n",
			want: []want{{"CFG-003", 2, 11, ""}}},
		{name: "scalar instead of list", scope: orgMod, src: "policy:\n  models:\n    allowed: haiku\n",
			want: []want{{"CFG-003", 3, 14, "haiku, sonnet, opus"}}},
		{name: "bad item in enum list", scope: orgMod, src: "policy:\n  models:\n    allowed: [haiku, gpt]\n",
			want: []want{{"CFG-003", 3, 22, ""}}},
		{name: "unknown workflow step", scope: orgFlows, src: "policy:\n  workflow:\n    required_steps: [deploy]\n",
			want: []want{{"CFG-003", 3, 22, "verify"}}},
		{name: "unknown workflow", scope: profile, src: "preferences:\n  workflow: strict\n",
			want: []want{{"CFG-003", 2, 13, "adaptive"}}},
		{name: "empty text", scope: profile, src: "preferences:\n  output_format: \"\"\n",
			want: []want{{"CFG-003", 2, 18, ""}}},
		{name: "unknown language", scope: profile, src: "preferences:\n  language: fr\n",
			want: []want{{"CFG-003", 2, 13, "en, es"}}},
		{name: "bad convention id", scope: project, src: "conventions:\n  Commit_Format:\n    rule: x\n",
			want: []want{{"CFG-003", 2, 3, ""}}},

		// CFG-008
		{name: "convention without rule", scope: orgPol, src: "conventions:\n  naming:\n    locked: true\n",
			want: []want{{"CFG-008", 2, 3, ""}}},
		{name: "convention typo reports both problems", scope: project, src: "conventions:\n  naming:\n    rul: x\n",
			want: []want{{"CFG-002", 3, 5, "¿Quisiste decir rule?"}, {"CFG-008", 2, 3, ""}}},

		// Every problem is reported at once.
		{name: "several problems", scope: project, src: `
policy:
  limits:
    max_paralel_agents: 2
  permissions:
    execute: maybe
preferences:
  output_format: text
`, want: []want{{"CFG-002", 4, 5, ""}, {"CFG-003", 6, 14, ""}, {"CFG-004", 8, 3, ""}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diags := validate(t, tt.scope, tt.src)
			if len(diags) != len(tt.want) {
				t.Fatalf("got %d diagnostics, want %d:\n%s", len(diags), len(tt.want), diags.Format(""))
			}
			for i, w := range tt.want {
				d := diags[i]
				if d.Code != w.code || d.Line != w.line || (w.col != 0 && d.Col != w.col) {
					t.Errorf("diagnostic %d = %s %d:%d, want %s %d:%d\n%s", i, d.Code, d.Line, d.Col, w.code, w.line, w.col, d.Format(""))
				}
				if w.hint != "" && !strings.Contains(d.Hint, w.hint) {
					t.Errorf("diagnostic %d hint = %q, want it to contain %q", i, d.Hint, w.hint)
				}
				if d.Msg == "" || d.File != "test.yaml" || d.Severity != core.SeverityError {
					t.Errorf("diagnostic %d is incomplete: %+v", i, d)
				}
			}
		})
	}
}

func TestDefaultsMatchPolicyDocument(t *testing.T) {
	d := Defaults()
	tests := []struct {
		key  string
		want any
	}{
		{"policy.models.allowed", []string{"haiku", "sonnet", "opus"}},
		{"policy.limits.max_parallel_agents", 3},
		{"policy.limits.max_delegation_depth", 1},
		{"policy.limits.max_escalations", 2},
		{"policy.permissions.read", "allow"},
		{"policy.permissions.write", "allow"},
		{"policy.permissions.execute", "ask"},
		{"policy.permissions.infrastructure", "ask"},
		{"policy.permissions.production", "deny"},
		{"policy.commands.deny", []string{}},
		{"policy.workspace.additional_directories", []string{}},
		{"policy.network.allowed_hosts", []string{}},
		{"policy.mcp.allowed_servers", []string{}},
		{"policy.quality.tests_required", false},
		{"policy.quality.review_minimum", "low"},
		{"policy.workflow.required_steps", []string{"verify"}},
		{"policy.memory.share_between_projects", false},
		{"preferences.model", "sonnet"},
		{"preferences.models_by_role.explorer", "haiku"},
		{"preferences.models_by_role.implementer", "sonnet"},
		{"preferences.models_by_role.reviewer", "sonnet"},
		{"preferences.models_by_role.architect", "opus"},
		{"preferences.models_by_role.security_reviewer", "opus"},
		{"preferences.parallel_agents", 3},
		{"preferences.topology", "auto"},
		{"preferences.workflow", "adaptive"},
		{"preferences.tools", []string{}},
		{"preferences.language", "en"},
		{"preferences.output_format", "markdown"},
	}
	if len(d) != len(tests) {
		t.Errorf("Defaults has %d keys, want %d", len(d), len(tests))
	}
	for _, tt := range tests {
		got, ok := d[tt.key]
		if !ok {
			t.Errorf("%s: missing", tt.key)
			continue
		}
		if !equal(got, tt.want) {
			t.Errorf("%s = %#v, want %#v", tt.key, got, tt.want)
		}
	}

	// Defaults returns copies.
	d["policy.models.allowed"].([]string)[0] = "changed"
	if Defaults()["policy.models.allowed"].([]string)[0] != "haiku" {
		t.Error("Defaults shares slices with the schema")
	}
}

func equal(a, b any) bool {
	as, aok := a.([]string)
	bs, bok := b.([]string)
	if aok || bok {
		if !aok || !bok || len(as) != len(bs) {
			return false
		}
		for i := range as {
			if as[i] != bs[i] {
				return false
			}
		}
		return true
	}
	return a == b
}

func TestSchemaIsConsistent(t *testing.T) {
	fixed := map[string]bool{}
	for _, k := range Schema() {
		if len(k.Layers) == 0 {
			t.Errorf("%s.%s admits no layer", k.Block, k.Path)
		}
		if (k.Kind == KindEnum || k.Kind == KindEnumList) && len(k.Values) == 0 {
			t.Errorf("%s.%s is an enum without values", k.Block, k.Path)
		}
		if k.Block == BlockPolicy {
			if _, ok := OrgFileFor(k.Path); !ok {
				t.Errorf("policy.%s has no organization file", k.Path)
			}
		}
		if k.Fixed {
			fixed[k.Block+"."+k.Path] = true
		}
	}
	if len(fixed) != 2 || !fixed["policy.permissions.production"] || !fixed["policy.workflow.required_steps"] {
		t.Errorf("fixed keys = %v, want production and required_steps", fixed)
	}
}

func TestInvalidValueDoesNotEchoSecrets(t *testing.T) {
	token := "gh" + "p_" + strings.Repeat("Ab3Cd5", 7)
	diags := validate(t, project, "policy:\n  permissions:\n    execute: "+token+"\n")
	if len(diags) != 1 || diags[0].Code != core.CodeInvalidValue {
		t.Fatalf("got %s", diags.Format(""))
	}
	if strings.Contains(diags.Format(""), token) {
		t.Errorf("CFG-003 shows the secret: %s", diags.Format(""))
	}
}
