package policy

import (
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
)

func TestModelsByRole(t *testing.T) {
	tests := []struct {
		name string
		l    layers
		want string // explorer implementer reviewer architect security_reviewer
		diag string
	}{
		{"product", layers{}, "haiku sonnet sonnet opus opus", ""},
		{"without opus", layers{org: "policy: {models: {allowed: [haiku, sonnet]}}"}, "haiku sonnet sonnet sonnet sonnet", ""},
		{"only haiku", layers{org: "policy: {models: {allowed: [haiku]}}"}, "haiku haiku haiku haiku haiku", ""},
		{"only opus", layers{org: "policy: {models: {allowed: [opus]}}"}, "opus opus opus opus opus", ""},
		{"a layer chooses", layers{project: "preferences: {models_by_role: {explorer: sonnet}}"}, "sonnet sonnet sonnet opus opus", ""},
		{"a layer asks for too much", layers{org: "policy: {models: {allowed: [haiku, sonnet]}}", project: "preferences: {models_by_role: {explorer: opus}}"},
			"sonnet sonnet sonnet sonnet sonnet", core.CodePreferenceAdjusted},
		{"tester has no effect", layers{profile: "preferences: {models_by_role: {tester: opus}}"}, "haiku sonnet sonnet opus opus", core.CodeRoleUnused},
		{"documenter twice", layers{profile: "preferences: {models_by_role: {documenter: opus}}", project: "preferences: {models_by_role: {documenter: haiku}}"},
			"haiku sonnet sonnet opus opus", core.CodeRoleUnused + "," + core.CodeRoleUnused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eff, diags := Resolve(input(t, tt.l))
			if eff == nil || diags.HasErrors() || codes(diags) != tt.diag {
				t.Fatalf("diagnostics = %v", diags)
			}
			var got []string
			for _, role := range []string{"explorer", "implementer", "reviewer", "architect", "security_reviewer"} {
				r, _ := eff.Get("preferences.models_by_role." + role)
				m, _ := r.Value.(string)
				got = append(got, m)
			}
			if strings.Join(got, " ") != tt.want {
				t.Errorf("models = %v, want %s", got, tt.want)
			}
			for _, role := range []string{"tester", "documenter"} {
				if _, ok := eff.Get("preferences.models_by_role." + role); ok {
					t.Errorf("%s is in the effective policy", role)
				}
			}
		})
	}
}

func TestTopologyValues(t *testing.T) {
	for value, ok := range map[string]bool{"auto": true, "solo": true, "swarm": false} {
		n := parse(t, "preferences: {topology: "+value+"}")
		diags := ValidateBlock("p.yaml", Scope{Layer: LayerProject}, n.Content[0], n.Content[1])
		if diags.HasErrors() == ok || (!ok && codes(diags) != core.CodeInvalidValue) {
			t.Errorf("%s: %v", value, diags)
		}
	}
}
