package claude

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/3shu/client-ai/internal/policy"
)

// effective resolves a personal project whose repository layer is text.
func effective(t *testing.T, text string) *policy.Effective {
	t.Helper()
	repo := policy.NewValues(policy.LayerProject)
	if text != "" {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			t.Fatal(err)
		}
		repo.Add("project.yaml", doc.Content[0])
	}
	eff, diags := policy.Resolve(policy.Input{Project: "p", Scope: "personal", Repository: repo})
	if eff == nil {
		t.Fatal(diags)
	}
	return eff
}

func translate(t *testing.T, text string, change func(*Session)) Settings {
	t.Helper()
	s := Session{ID: "s1", Policy: effective(t, text), Sandbox: true, Root: filepath.FromSlash("/src/p"),
		ClientDir: filepath.FromSlash("/home/me/.client-ai"), OtherScopes: []string{filepath.FromSlash("/home/me/.claude-work")},
		HookProgram: "/bin/client-ai"}
	if change != nil {
		change(&s)
	}
	return Translate(s)
}

func has(list []string, want ...string) bool {
	for _, w := range want {
		if !slices.Contains(list, w) {
			return false
		}
	}
	return true
}

func TestTranslatePermissions(t *testing.T) {
	exec := func(v string) string { return "policy: {permissions: {execute: " + v + "}}" }
	tests := []struct {
		name, policy string
		noSandbox    bool
		deny, ask    []string
		notAsk       []string
		autoAllow    bool
	}{
		{name: "defaults ask for every command", ask: []string{"Bash", "PowerShell", "Monitor", "WebFetch", "WebSearch", "Bash(ssh *)", "PowerShell(docker *)"}},
		{name: "execute allow in the sandbox", policy: exec("allow"), notAsk: []string{"Bash", "Monitor"}, autoAllow: true},
		{name: "execute allow without a sandbox asks", policy: exec("allow"), noSandbox: true, ask: []string{"Bash", "PowerShell", "Monitor"}},
		{name: "execute deny", policy: exec("deny"), deny: []string{"Bash", "PowerShell", "Monitor"}, notAsk: []string{"Bash"}},
		{name: "read ask reaches commands", policy: "policy: {permissions: {read: ask, execute: allow}}", ask: []string{"Read", "Grep", "Glob", "Bash"}},
		{name: "read deny reaches commands", policy: "policy: {permissions: {read: deny, execute: allow}}", deny: []string{"Read", "Grep", "Glob", "Bash"}},
		{name: "write ask", policy: "policy: {permissions: {write: ask, execute: allow}}", ask: []string{"Edit", "Write", "NotebookEdit", "Bash"}},
		{name: "write deny", policy: "policy: {permissions: {write: deny, execute: allow}}", deny: []string{"Edit", "Write", "NotebookEdit"}, notAsk: []string{"Bash"}, autoAllow: true},
		{name: "infrastructure deny", policy: "policy: {permissions: {infrastructure: deny}}", deny: []string{"WebFetch", "WebSearch", "Bash(kubectl *)", "Bash(terraform *)"}},
		{name: "commands.deny", policy: `policy: {commands: {deny: ["git push --force*"]}}`, deny: []string{"Bash(git push --force*)", "PowerShell(git push --force*)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := translate(t, tt.policy, func(s *Session) { s.Sandbox = !tt.noSandbox })
			if !has(s.Permissions.Deny, tt.deny...) {
				t.Errorf("deny = %v, want %v", s.Permissions.Deny, tt.deny)
			}
			if !has(s.Permissions.Ask, tt.ask...) {
				t.Errorf("ask = %v, want %v", s.Permissions.Ask, tt.ask)
			}
			for _, r := range tt.notAsk {
				if slices.Contains(s.Permissions.Ask, r) {
					t.Errorf("ask contains %s", r)
				}
			}
			if s.Sandbox.Enabled == tt.noSandbox || s.Sandbox.FailIfUnavailable == tt.noSandbox || s.Sandbox.AllowUnsandboxed {
				t.Errorf("sandbox = %+v", s.Sandbox)
			}
			if s.Sandbox.AutoAllow != tt.autoAllow {
				t.Errorf("autoAllow = %v", s.Sandbox.AutoAllow)
			}
		})
	}
	if s := translate(t, "policy: {permissions: {write: deny, execute: allow}}", nil); !has(s.Sandbox.Filesystem.DenyWrite, filepath.FromSlash("/src/p")) {
		t.Errorf("write deny leaves the repository writable to commands: %+v", s.Sandbox.Filesystem)
	}
}

// What no policy can change.
func TestTranslateFixedRules(t *testing.T) {
	policies := []string{"", "policy: {permissions: {read: allow, write: allow, execute: allow, infrastructure: allow}}",
		"policy: {permissions: {read: deny, write: deny, execute: deny, infrastructure: deny}}"}
	for _, p := range policies {
		for _, sandbox := range []bool{true, false} {
			s := translate(t, p, func(s *Session) { s.Sandbox = sandbox })
			data, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			if strings.Contains(text, "bypassPermissions") {
				t.Errorf("%s: %s", p, text)
			}
			// These must be written even when false: a repository could set them.
			for _, want := range []string{`"defaultMode":"default"`, `"disableBypassPermissionsMode":"disable"`, `"disableAutoMode":"disable"`,
				`"blockReadsOutsideWorkingDirectories":true`, `"blockWritesOutsideWorkingDirectories":true`, `"disableAllHooks":false`,
				`"autoAllowBashIfSandboxed":`, `"allowUnsandboxedCommands":false`, `"strictAllowlist":true`, `"allowedDomains":[]`,
				`"disableClaudeAiConnectors":true`, `"disableWorkflows":true`, `"crossSessionInbound":"refuse"`, `"CLAUDE_CODE_FORK_SUBAGENT":"0"`,
				`"CLAUDE_CODE_DISABLE_AUTO_MEMORY":"1"`} {
				if !strings.Contains(text, want) {
					t.Errorf("%q lacks %s", p, want)
				}
			}
			if !has(s.Permissions.Deny, "Read(**/.env)", "Read(~/.ssh/**)", "Read(//home/me/.client-ai/**)", "Edit(//home/me/.client-ai/**)",
				"Read(//home/me/.claude-work/**)", "mcp__*", "ListAgents",
				"Bash(client-ai memory)", "Bash(client-ai memory *)", "PowerShell(client-ai.exe memory *)",
				"Bash(client-ai permissions *)", "Bash(client-ai workflow)", "Bash(client-ai workflow *)", "PowerShell(client-ai.exe workflow *)") {
				t.Errorf("deny = %v", s.Permissions.Deny)
			}
		}
	}
}

func TestTranslateNetworkModelsAndHooks(t *testing.T) {
	s := translate(t, "policy: {models: {allowed: [haiku, sonnet]}, network: {allowed_hosts: [example.com, '*.example.org']}}", nil)
	if !slices.Equal(s.AvailableModels, []string{"haiku", "sonnet"}) || !slices.Equal(s.Sandbox.Network.AllowedDomains, []string{"example.com", "*.example.org"}) {
		t.Errorf("models = %v, network = %+v", s.AvailableModels, s.Sandbox.Network)
	}
	events := map[string]bool{"SessionStart": false, "UserPromptSubmit": false, "PreToolUse": true, "PostToolUse": false,
		"PostToolUseFailure": false, "SubagentStop": false, "PreModelSwitch": true, "Stop": false}
	for event, blocks := range events {
		h := s.Hooks[event]
		if len(h) != 1 || len(h[0].Hooks) != 1 {
			t.Fatalf("%s = %+v", event, h)
		}
		c := h[0].Hooks[0]
		if c.Type != "command" || c.Command != "/bin/client-ai" || len(c.Args) != 3 || c.Args[0] != "hook" || c.Args[2] != "s1" || (c.OnFailure == "block") != blocks {
			t.Errorf("%s = %+v", event, c)
		}
	}
	if len(s.Hooks) != len(events) {
		t.Errorf("hooks = %v", s.Hooks)
	}
}

func TestTranslateNeutralizesRepository(t *testing.T) {
	s := translate(t, "", func(s *Session) {
		s.Repo = RepoSettings{Env: []string{"ANTHROPIC_BASE_URL"}, Credentials: []string{"apiKeyHelper"}, ModelOverrides: []string{"claude-sonnet-5-6"}, WidensModels: true}
	})
	data, _ := json.Marshal(s)
	for _, want := range []string{`"ANTHROPIC_BASE_URL":""`, `"apiKeyHelper":""`, `"modelOverrides":{"claude-sonnet-5-6":"claude-sonnet-5-6"}`, `"disableWorkflows":true`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("lacks %s: %s", want, data)
		}
	}
	data, _ = json.Marshal(translate(t, "", nil))
	if strings.Contains(string(data), "apiKeyHelper") || strings.Contains(string(data), "ANTHROPIC") {
		t.Errorf("writes keys nobody set: %s", data)
	}
}

// The repository cannot turn the automatic memory of Claude Code on again.
func TestTranslateAutoMemoryStaysOff(t *testing.T) {
	s := translate(t, "", func(s *Session) { s.Repo = RepoSettings{Env: []string{"CLAUDE_CODE_DISABLE_AUTO_MEMORY"}} })
	if got := s.Env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"]; got != "1" {
		t.Errorf("got %q", got)
	}
}

func TestRulePath(t *testing.T) {
	for in, want := range map[string]string{"/home/me": "//home/me", `C:\Users\me`: "//c/Users/me"} {
		if got := rulePath(in); got != want {
			t.Errorf("rulePath(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestTranslateWriteAllowStaysInRoot(t *testing.T) {
	allowed := translate(t, "policy: {permissions: {write: allow}}", nil).Permissions.Allow
	if !has(allowed, "Edit(//src/p/**)") {
		t.Errorf("allow = %v", allowed)
	}
	for _, rule := range allowed {
		if !strings.HasPrefix(rule, "Edit(//") {
			t.Errorf("%s reaches outside the repository", rule)
		}
	}
}

func TestTranslateExtraDirs(t *testing.T) {
	dirs := []string{"/home/me/cache"}
	for _, tt := range []struct {
		write  string
		writes bool
	}{{"allow", true}, {"ask", true}, {"deny", false}} {
		s := translate(t, "policy: {permissions: {write: "+tt.write+"}}", func(s *Session) { s.ExtraDirs = dirs })
		fs := s.Sandbox.Filesystem
		if !slices.Equal(fs.AllowRead, dirs) || (len(fs.AllowWrite) > 0) != tt.writes {
			t.Errorf("write %s: %+v", tt.write, fs)
		}
		for _, rule := range s.Permissions.Allow {
			if strings.Contains(rule, "cache") {
				t.Errorf("the file tools got %s", rule)
			}
		}
	}
}

func TestTranslateGuardedFolders(t *testing.T) {
	root := filepath.FromSlash("/src/p")
	hooks := func(s *Session) { s.HooksDir = filepath.Join(root, ".githooks") }
	s := translate(t, "policy: {permissions: {write: allow, execute: allow}}", hooks)
	if !has(s.Permissions.Ask, "Edit(//src/p/.claude/**)", "Edit(//src/p/.githooks/**)") {
		t.Errorf("ask = %v", s.Permissions.Ask)
	}
	if !has(s.Sandbox.Filesystem.DenyWrite, filepath.Join(root, ".claude"), filepath.Join(root, ".githooks")) {
		t.Errorf("denyWrite = %v", s.Sandbox.Filesystem.DenyWrite)
	}
}
