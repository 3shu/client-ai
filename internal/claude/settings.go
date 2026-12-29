package claude

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/policy"
)

// Session is what Translate needs to know about one session.
type Session struct {
	ID          string // client-ai's own id: /clear changes the one of Claude Code
	Policy      *policy.Effective
	Sandbox     bool     // Claude Code can sandbox commands on this system
	Root        string   // working tree the session opens
	ClientDir   string   // ~/.client-ai
	OtherScopes []string // configuration directories and repositories of the other scopes
	ExtraDirs   []string // policy.workspace.additional_directories, already checked
	HooksDir    string   // the Git hooks, if they are among the files of the repository
	HookProgram string   // absolute path of client-ai
	Repo        RepoSettings
}

// Settings is the file passed with --settings. Claude Code adds up the rules
// of every file and evaluates deny, ask and allow in that order, so each
// limit is a deny or an ask: an allow of the repository cannot undo it. For
// single values this file wins over the repository's, and that is why the
// ones that matter are written even when they are false.
type Settings struct {
	Permissions     Permissions       `json:"permissions"`
	Sandbox         Sandbox           `json:"sandbox"`
	Hooks           map[string][]Hook `json:"hooks"`
	AvailableModels []string          `json:"availableModels"`

	DisableAllHooks           bool `json:"disableAllHooks"`
	DisableClaudeAiConnectors bool `json:"disableClaudeAiConnectors"`
	// Workflows start agents outside the limits and choose their models.
	DisableWorkflows bool `json:"disableWorkflows"`
	// A message from another session may come from another scope, and the
	// hooks could not tell it from one of the user.
	CrossSessionInbound string `json:"crossSessionInbound"`

	// The limits of the subagents and what cancels the repository's values.
	Env map[string]string `json:"env"`
	// Only to cancel what the repository sets; see RepoSettings.
	ModelOverrides      map[string]string `json:"modelOverrides,omitempty"`
	APIKeyHelper        *string           `json:"apiKeyHelper,omitempty"`
	AWSAuthRefresh      *string           `json:"awsAuthRefresh,omitempty"`
	AWSCredentialExport *string           `json:"awsCredentialExport,omitempty"`
	GCPAuthRefresh      *string           `json:"gcpAuthRefresh,omitempty"`
	CustomHeadersHelper *string           `json:"customHeadersHelper,omitempty"`
}

type Permissions struct {
	Deny              []string `json:"deny"`
	Ask               []string `json:"ask"`
	Allow             []string `json:"allow"`
	DefaultMode       string   `json:"defaultMode"`
	DisableBypassMode string   `json:"disableBypassPermissionsMode"`
	DisableAutoMode   string   `json:"disableAutoMode"`
	BlockReads        bool     `json:"blockReadsOutsideWorkingDirectories"`
	BlockWrites       bool     `json:"blockWritesOutsideWorkingDirectories"`
}

type Sandbox struct {
	Enabled           bool              `json:"enabled"`
	FailIfUnavailable bool              `json:"failIfUnavailable"`
	AutoAllow         bool              `json:"autoAllowBashIfSandboxed"`
	AllowUnsandboxed  bool              `json:"allowUnsandboxedCommands"`
	Filesystem        SandboxFilesystem `json:"filesystem"`
	Network           SandboxNetwork    `json:"network"`
}

type SandboxFilesystem struct {
	Disabled   bool     `json:"disabled"`
	AllowRead  []string `json:"allowRead,omitempty"`
	AllowWrite []string `json:"allowWrite,omitempty"`
	DenyWrite  []string `json:"denyWrite,omitempty"`
}

type SandboxNetwork struct {
	AllowedDomains  []string `json:"allowedDomains"`
	StrictAllowlist bool     `json:"strictAllowlist"`
}

type Hook struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []HookCommand `json:"hooks"`
}

type HookCommand struct {
	Type      string   `json:"type"`
	Command   string   `json:"command"`
	Args      []string `json:"args"`
	Timeout   int      `json:"timeout"` // seconds
	OnFailure string   `json:"onFailure,omitempty"`
}

var (
	readTools  = []string{"Read", "Grep", "Glob", "LSP"}
	writeTools = []string{"Edit", "Write", "NotebookEdit"}
	shellTools = []string{"Bash", "PowerShell", "Monitor"}
	webTools   = []string{"WebFetch", "WebSearch"}

	// infraCommands recognizes the usual ways to reach other machines. A
	// script can hide any of them: the protection is the sandbox, the lack of
	// credentials and the human approval.
	infraCommands = []string{"ssh", "scp", "sftp", "rsync", "docker", "docker-compose", "podman", "kubectl", "helm",
		"terraform", "tofu", "pulumi", "ansible", "ansible-playbook", "aws", "gcloud", "az", "doctl", "flyctl", "fly",
		"vercel", "netlify", "heroku", "wrangler", "serverless"}

	// secretFiles are never read or edited by the agent.
	secretFiles = []string{"**/.env", "**/.env.*", "**/*.pem", "**/*.key", "**/*.p12", "**/*.pfx", "**/id_rsa*", "**/id_ed25519*", "**/id_ecdsa*",
		"**/.netrc", "**/.npmrc", "**/.pypirc", "**/credentials.json",
		"~/.ssh/**", "~/.aws/**", "~/.azure/**", "~/.config/gcloud/**", "~/.config/gh/**", "~/.gnupg/**", "~/.kube/**", "~/.docker/**",
		"~/.netrc", "~/.npmrc", "~/.pypirc", "~/.git-credentials",
		"~/.cargo/credentials", "~/.cargo/credentials.toml", "~/.m2/settings.xml", "~/.m2/settings-security.xml", "~/.gradle/gradle.properties"}
)

const (
	allow = "allow"
	ask   = "ask"
	deny  = "deny"
)

// SecretPaths returns the places of the home directory that hold
// credentials.
func SecretPaths(home string) []string {
	var out []string
	for _, f := range secretFiles {
		if rest, ok := strings.CutPrefix(f, "~/"); ok {
			out = append(out, filepath.Join(home, filepath.FromSlash(strings.TrimSuffix(rest, "/**"))))
		}
	}
	return out
}

func text(e *policy.Effective, key string) string {
	r, _ := e.Get("policy." + key)
	s, _ := r.Value.(string)
	return s
}

func list(e *policy.Effective, key string) []string {
	r, _ := e.Get("policy." + key)
	s, _ := r.Value.([]string)
	return append([]string{}, s...)
}

// executePermission is permissions.execute as it can really be granted. A
// command can read and write the repository like the file tools do, so it is
// never freer than them, and without a sandbox each one needs approval.
func executePermission(e *policy.Effective, sandbox bool) string {
	execute, read := text(e, "permissions.execute"), text(e, "permissions.read")
	switch {
	case execute == allow || execute == ask:
	default:
		return deny
	}
	if read == deny {
		return deny
	}
	// write: deny does not need this: the sandbox makes the repository
	// read-only, and without one the commands already ask.
	if !sandbox || read != allow || text(e, "permissions.write") == ask {
		return ask
	}
	return execute
}

// Translate turns the effective policy into the settings of a session. It
// neither reads nor writes anything.
func Translate(s Session) Settings {
	e := s.Policy
	p := Permissions{Deny: []string{}, Ask: []string{}, Allow: []string{},
		DefaultMode: "default", DisableBypassMode: "disable", DisableAutoMode: "disable", BlockReads: true, BlockWrites: true}
	// grant expresses one permission. An unknown value is a deny.
	grant := func(permission string, rules ...string) {
		switch permission {
		case allow:
		case ask:
			p.Ask = append(p.Ask, rules...)
		default:
			p.Deny = append(p.Deny, rules...)
		}
	}

	read, write := text(e, "permissions.read"), text(e, "permissions.write")
	execute, infra := executePermission(e, s.Sandbox), text(e, "permissions.infrastructure")
	grant(read, readTools...)
	grant(write, writeTools...)
	if write == allow {
		// Edit rules cover every tool that writes files.
		for _, d := range ruleDirs(s.Root) {
			p.Allow = append(p.Allow, "Edit("+d+"/**)")
		}
	}
	// What is here can run later outside the sandbox, or change what Claude is
	// told, so a person always sees the edit.
	guarded := []string{filepath.Join(s.Root, ".claude")}
	if s.HooksDir != "" {
		guarded = append(guarded, s.HooksDir)
	}
	for _, dir := range guarded {
		for _, d := range ruleDirs(dir) {
			grant(ask, "Edit("+d+"/**)")
		}
	}
	grant(execute, shellTools...)
	grant(infra, webTools...)
	if infra == allow {
		p.Allow = append(p.Allow, webTools...) // the PreToolUse hook checks the host
	}
	for _, c := range infraCommands {
		grant(infra, commandRules(c+" *")...)
	}
	for _, c := range list(e, "commands.deny") {
		grant(deny, commandRules(c)...)
	}

	for _, f := range secretFiles {
		grant(deny, "Read("+f+")", "Edit("+f+")")
	}
	for _, dir := range append([]string{s.ClientDir}, s.OtherScopes...) {
		for _, d := range ruleDirs(dir) {
			grant(deny, "Read("+d+"/**)", "Edit("+d+"/**)")
		}
	}
	grant(deny, "mcp__*")     // the only server is the one of the shell, which is not for Claude
	grant(deny, "ListAgents") // the other sessions may be of another scope
	// Only a person approves a memory or a command, or verifies or reviews a task. A script can hide the
	// command: these rules come with the sandbox and with the terminal the
	// commands require.
	for _, c := range []string{"client-ai memory", "client-ai.exe memory", "client-ai workflow", "client-ai.exe workflow", "client-ai review", "client-ai.exe review",
		"client-ai permissions", "client-ai.exe permissions"} {
		grant(deny, commandRules(c)...)
		grant(deny, commandRules(c+" *")...)
	}

	out := Settings{
		Permissions: p,
		Sandbox: Sandbox{Enabled: s.Sandbox, FailIfUnavailable: s.Sandbox, AutoAllow: execute == allow,
			Network: SandboxNetwork{AllowedDomains: list(e, "network.allowed_hosts"), StrictAllowlist: true}},
		AvailableModels:           list(e, "models.allowed"),
		DisableClaudeAiConnectors: true,
		DisableWorkflows:          true,
		CrossSessionInbound:       "refuse",
		Hooks: map[string][]Hook{
			"SessionStart":       s.hook("session-start", "", false),
			"UserPromptSubmit":   s.hook("user-prompt-submit", "", false),
			"PreToolUse":         s.hook("pre-tool-use", "WebFetch|Agent|Task|SendMessage|CronCreate|ScheduleWakeup", true),
			"PostToolUse":        s.hook("post-tool-use", "Agent|Task", false),
			"PostToolUseFailure": s.hook("post-tool-use-failure", "Agent|Task", false),
			"SubagentStop":       s.hook("subagent-stop", "", false),
			"PreModelSwitch":     s.hook("pre-model-switch", "", true),
			"Stop":               s.hook("stop", "", false),
		},
	}
	// Only for commands, which need the caches of their tools. The file tools
	// stay inside the repository.
	out.Sandbox.Filesystem.AllowRead = s.ExtraDirs
	if write != deny {
		out.Sandbox.Filesystem.AllowWrite = s.ExtraDirs
	}
	out.Sandbox.Filesystem.DenyWrite = guarded
	if write == deny {
		out.Sandbox.Filesystem.DenyWrite = []string{s.Root}
	}
	out.neutralize(s.Repo)
	out.limitSubagents(e)
	// Claude Code would write notes that nobody approves.
	out.Env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
	return out
}

func commandRules(pattern string) []string {
	return []string{"Bash(" + pattern + ")", "PowerShell(" + pattern + ")"}
}

func (s Session) hook(event, matcher string, protects bool) []Hook {
	c := HookCommand{Type: "command", Command: s.HookProgram, Args: []string{"hook", event, s.ID}, Timeout: 30}
	if protects {
		c.OnFailure = "block"
	}
	return []Hook{{Matcher: matcher, Hooks: []HookCommand{c}}}
}

// neutralize cancels the repository settings that would change the account,
// the server or the model of the session, which no permission rule covers.
func (s *Settings) neutralize(r RepoSettings) {
	for _, k := range r.Env {
		if s.Env == nil {
			s.Env = map[string]string{}
		}
		s.Env[k] = "" // Claude Code takes an empty variable as unset
	}
	for _, m := range r.ModelOverrides {
		if s.ModelOverrides == nil {
			s.ModelOverrides = map[string]string{}
		}
		s.ModelOverrides[m] = m // maps are merged, so the entry is replaced
	}
	empty := ""
	for _, k := range r.Credentials {
		*s.credential(k) = &empty
	}
}

func (s *Settings) credential(key string) **string {
	switch key {
	case "apiKeyHelper":
		return &s.APIKeyHelper
	case "awsAuthRefresh":
		return &s.AWSAuthRefresh
	case "awsCredentialExport":
		return &s.AWSCredentialExport
	case "gcpAuthRefresh":
		return &s.GCPAuthRefresh
	case "customHeadersHelper":
		return &s.CustomHeadersHelper
	}
	panic("claude: unknown credential setting " + key) // credentialKeys and this switch go together
}

// ruleDirs returns a directory as rules expect it, also with its symbolic
// links resolved.
func ruleDirs(dir string) []string {
	return slices.Compact([]string{rulePath(dir), rulePath(platform.CanonicalPath(dir))})
}

// rulePath writes an absolute path as permission rules expect it: //home/me,
// or //c/Users/me on Windows.
func rulePath(p string) string {
	p = strings.TrimSuffix(strings.ReplaceAll(filepath.ToSlash(p), `\`, "/"), "/")
	if len(p) >= 2 && p[1] == ':' {
		p = "/" + strings.ToLower(p[:1]) + p[2:]
	}
	return "/" + p
}

// ModelAllowed reports whether a model, by alias or full id, belongs to one
// of the allowed families.
func ModelAllowed(model string, allowed []string) bool {
	return slices.ContainsFunc(allowed, func(family string) bool { return strings.Contains(strings.ToLower(model), family) })
}

// Args are the arguments of a session. Personal settings are left out; the
// ones of the repository stay. plugin is the folder with the skills, agents the
// value of --agents and task the first message; the three may be empty.
func Args(settingsFile, model, plugin, agents, task string) []string {
	args := []string{"--setting-sources", "project,local", "--settings", settingsFile, "--model", model, "--strict-mcp-config"}
	if plugin != "" {
		args = append(args, "--plugin-dir", plugin)
	}
	if agents != "" {
		args = append(args, "--agents", agents)
	}
	if task != "" {
		args = append(args, "--", task)
	}
	return args
}
