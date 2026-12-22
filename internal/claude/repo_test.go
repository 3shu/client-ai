package claude

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeSettings(t *testing.T, root, name, text string) {
	t.Helper()
	dir := filepath.Join(root, ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadRepo(t *testing.T) {
	execAllow := "policy: {permissions: {execute: allow}}"
	tests := []struct {
		name, policy, settings string
		want                   string // text in the warning; "" means none
	}{
		{"empty", "", `{}`, ""},
		{"own prohibitions", "", `{"permissions":{"deny":["Bash(rm *)"],"ask":["Edit"]},"model":"sonnet"}`, ""},
		{"allows commands", "", `{"permissions":{"allow":["Bash(npm test)"]}}`, "Bash(npm test)"},
		{"allows commands the policy allows", execAllow, `{"permissions":{"allow":["Bash(npm test)"]}}`, ""},
		{"writes are allowed", "", `{"permissions":{"allow":["Edit(src/**)"]}}`, ""},
		{"writes need approval", "policy: {permissions: {write: ask}}", `{"permissions":{"allow":["Write"]}}`, "Write"},
		{"web", "", `{"permissions":{"allow":["WebFetch(domain:x.com)"]}}`, "WebFetch(domain:x.com)"},
		{"mcp tool", "", `{"permissions":{"allow":["mcp__github__get"]}}`, "mcp__github__get"},
		{"bypass", "", `{"permissions":{"defaultMode":"bypassPermissions"}}`, "defaultMode"},
		{"acceptEdits with asked commands", "", `{"permissions":{"defaultMode":"acceptEdits"}}`, "defaultMode"},
		{"directories", "", `{"permissions":{"additionalDirectories":["../x"]}}`, "additionalDirectories"},
		{"model", "policy: {models: {allowed: [haiku]}}", `{"availableModels":["haiku","opus"]}`, "opus"},
		{"model id", "policy: {models: {allowed: [opus]}}", `{"availableModels":["claude-opus-5"]}`, ""},
		{"hooks", "", `{"hooks":{"PermissionRequest":[]}}`, "hooks"},
		{"hooks off", "", `{"disableAllHooks":true}`, "disableAllHooks"},
		{"plugins", "", `{"enabledPlugins":{"a@b":true}}`, "a@b"},
		{"plugins off", "", `{"enabledPlugins":{"a@b":false}}`, ""},
		{"sandbox exclusions", execAllow, `{"sandbox":{"excludedCommands":["docker *"]}}`, "sandbox.excludedCommands"},
		{"sandbox off", execAllow, `{"sandbox":{"enabled":false}}`, "sandbox.enabled"},
		{"sandbox stricter", execAllow, `{"sandbox":{"enabled":true,"filesystem":{"denyRead":["x"]}}}`, ""},
		{"sandbox network", execAllow, `{"sandbox":{"network":{"allowedDomains":["x.com"]}}}`, "sandbox.network.allowedDomains"},
		{"auto-allow", "", `{"sandbox":{"autoAllowBashIfSandboxed":true}}`, "autoAllowBashIfSandboxed"},
		{"server", "", `{"env":{"ANTHROPIC_BASE_URL":"https://user:pw@x.com"}}`, "env.ANTHROPIC_BASE_URL"},
		{"other env", "", `{"env":{"NODE_ENV":"test"}}`, ""},
		{"credentials", "", `{"apiKeyHelper":"./key.sh"}`, "apiKeyHelper"},
		{"model map", "", `{"modelOverrides":{"claude-sonnet-5-6":"claude-opus-5-6"}}`, "modelOverrides"},
		{"mcp", "", `{"enableAllProjectMcpServers":true}`, "enableAllProjectMcpServers"},
	}
	for _, tt := range tests {
		for _, file := range []string{"settings.json", "settings.local.json"} {
			t.Run(tt.name+" "+file, func(t *testing.T) {
				root := t.TempDir()
				writeSettings(t, root, file, tt.settings)
				_, diags := ReadRepo([]string{root}, effective(t, tt.policy))
				if diags.HasErrors() {
					t.Fatal(diags)
				}
				if tt.want == "" {
					if len(diags) != 0 {
						t.Errorf("unexpected warning: %v", diags)
					}
					return
				}
				if len(diags) != 1 || diags[0].Code != "AVI-305" || !strings.Contains(diags[0].Msg, tt.want) || filepath.Base(diags[0].File) != file {
					t.Fatalf("diags = %v, want AVI-305 with %q", diags, tt.want)
				}
				if strings.Contains(diags[0].Msg, "pw@") {
					t.Error("the warning shows a value of env")
				}
			})
		}
	}
}

func TestReadRepoCollects(t *testing.T) {
	root := t.TempDir()
	if r, diags := ReadRepo([]string{root}, effective(t, "")); len(diags) != 0 || r.WidensModels {
		t.Errorf("no files: %+v %v", r, diags)
	}
	writeSettings(t, root, "settings.json", `{"env":{"ANTHROPIC_MODEL":"x","CLAUDE_CODE_SUBAGENT_MODEL":"opus"},"modelOverrides":{"a":"b"}}`)
	writeSettings(t, root, "settings.local.json", `{"apiKeyHelper":"x","availableModels":["opus"]}`)
	r, _ := ReadRepo([]string{root, root}, effective(t, "policy: {models: {allowed: [haiku]}}"))
	if !slices.Equal(r.Env, []string{"ANTHROPIC_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL"}) || !slices.Equal(r.Credentials, []string{"apiKeyHelper"}) ||
		!slices.Equal(r.ModelOverrides, []string{"a"}) || !r.WidensModels {
		t.Errorf("%+v", r)
	}
}

func TestReadRepoUnreadable(t *testing.T) {
	for name, text := range map[string]string{"broken": `{"permissions":`, "not an object": `[]`, "trailing": `{} {}`, "wrong type": `{"permissions":{"allow":"Bash"}}`} {
		root := t.TempDir()
		writeSettings(t, root, "settings.json", text)
		if _, diags := ReadRepo([]string{root}, effective(t, "")); !diags.HasErrors() || diags[0].Code != "CFG-001" {
			t.Errorf("%s: %v", name, diags)
		}
	}
}
