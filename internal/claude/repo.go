package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/policy"
)

// RepoSettings is what the repository's own Claude Code settings define and
// the session has to cancel.
type RepoSettings struct {
	Env            []string // variables that choose the account, the server or the model
	Credentials    []string // keys of credentialKeys
	ModelOverrides []string // models mapped to others
	// WidensModels means availableModels adds models that the policy does not
	// allow. Claude Code joins the lists, so the hooks have to stop them.
	WidensModels bool
}

var credentialKeys = []string{"apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "customHeadersHelper", "gcpAuthRefresh"}

type repoFile struct {
	Permissions struct {
		Allow                 []string `json:"allow"`
		AdditionalDirectories []string `json:"additionalDirectories"`
		DefaultMode           string   `json:"defaultMode"`
	} `json:"permissions"`
	Sandbox                    map[string]any    `json:"sandbox"`
	AvailableModels            []string          `json:"availableModels"`
	ModelOverrides             map[string]any    `json:"modelOverrides"`
	Env                        map[string]any    `json:"env"`
	Hooks                      map[string]any    `json:"hooks"`
	EnabledPlugins             map[string]any    `json:"enabledPlugins"`
	DisableAllHooks            bool              `json:"disableAllHooks"`
	EnableAllProjectMcpServers bool              `json:"enableAllProjectMcpServers"`
	EnabledMcpjsonServers      []json.RawMessage `json:"enabledMcpjsonServers"`
}

// ReadRepo compares .claude/settings.json and settings.local.json of each
// root with the policy. Each file that is wider gives one AVI-305: the
// policy prevails, but the user should know. A file that cannot be read is
// an error, because what it allows is unknown.
func ReadRepo(roots []string, e *policy.Effective) (RepoSettings, core.Diagnostics) {
	var out RepoSettings
	var diags core.Diagnostics
	seen := map[string]bool{}
	for _, root := range roots {
		for _, name := range []string{"settings.json", "settings.local.json"} {
			file := filepath.Join(root, ".claude", name)
			if seen[file] {
				continue
			}
			seen[file] = true
			data, err := os.ReadFile(file)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			var f repoFile
			var keys map[string]json.RawMessage
			if err == nil {
				err = errors.Join(decodeOne(data, &f), decodeOne(data, &keys))
			}
			if err != nil {
				diags = append(diags, core.Diagnostic{Code: core.CodeUnreadable, File: file,
					Msg: i18n.T("The Claude Code configuration of the repository cannot be read: ",
						"No se puede leer la configuración de Claude Code del repositorio: ") + err.Error(),
					Hint: i18n.T("Fix the JSON; without reading it there is no way to know what it allows.",
						"Corrige el JSON; sin leerlo no se sabe qué permite.")})
				continue
			}
			if wider := out.compare(f, keys, e); len(wider) > 0 {
				diags = append(diags, core.Diagnostic{Code: core.CodeRepoSettingsWider, Severity: core.SeverityWarning, File: file,
					Msg:  i18n.T("It is wider than the policy: ", "Es más amplia que la política: ") + strings.Join(wider, "; ") + ".",
					Hint: hint(f)})
			}
		}
	}
	slices.Sort(out.Env)
	slices.Sort(out.Credentials)
	slices.Sort(out.ModelOverrides)
	return out, diags
}

func hint(f repoFile) string {
	if len(f.Hooks) > 0 || len(f.EnabledPlugins) > 0 {
		return i18n.T("The policy prevails, but the hooks and plugins of the repository run with your permissions, outside the sandbox, and can approve actions for you. Review them.",
			"Prevalece la política, pero los hooks y plugins del repositorio se ejecutan con tus permisos, fuera del sandbox, y pueden aprobar acciones por ti. Revísalos.")
	}
	return i18n.T("The policy prevails.", "Prevalece la política.")
}

// decodeOne accepts exactly one JSON object.
func decodeOne(data []byte, v any) error {
	if t := bytes.TrimSpace(data); len(t) == 0 || t[0] != '{' {
		return errors.New(i18n.T("a JSON object was expected", "se esperaba un objeto JSON"))
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New(i18n.T("there is content after the JSON object", "hay contenido después del objeto JSON"))
	}
	return nil
}

// compare lists what f widens and records what must be cancelled. It names
// keys and rules, never the values of env, which may hold a secret.
func (r *RepoSettings) compare(f repoFile, keys map[string]json.RawMessage, e *policy.Effective) []string {
	var wider []string
	add := func(format string, args ...any) { wider = append(wider, fmt.Sprintf(format, args...)) }

	write, execute := text(e, "permissions.write"), text(e, "permissions.execute")
	var rules []string
	for _, rule := range f.Permissions.Allow {
		if !ruleAllowed(rule, e) {
			rules = append(rules, rule)
		}
	}
	if len(rules) > 0 {
		add("permissions.allow (%s)", strings.Join(rules, ", "))
	}
	if len(f.Permissions.AdditionalDirectories) > 0 {
		add("permissions.additionalDirectories (%s)", strings.Join(f.Permissions.AdditionalDirectories, ", "))
	}
	switch m := f.Permissions.DefaultMode; {
	case m == "auto", m == "bypassPermissions", m == "acceptEdits" && (write != allow || execute != allow):
		add("permissions.defaultMode (%s)", m)
	}

	var models []string
	for _, m := range f.AvailableModels {
		if !ModelAllowed(m, list(e, "models.allowed")) {
			models = append(models, m)
		}
	}
	if len(models) > 0 {
		r.WidensModels = true
		add("availableModels (%s)", strings.Join(models, ", "))
	}
	if len(f.ModelOverrides) > 0 {
		names := slices.Sorted(maps.Keys(f.ModelOverrides))
		r.ModelOverrides = append(r.ModelOverrides, names...)
		add("modelOverrides (%s)", strings.Join(names, ", "))
	}
	for _, k := range slices.Sorted(maps.Keys(f.Env)) {
		if inheritedVariable(k) {
			r.Env = append(r.Env, k)
			add("env.%s", k)
		}
	}
	for _, k := range credentialKeys {
		if _, ok := keys[k]; ok {
			r.Credentials = append(r.Credentials, k)
			add("%s", k)
		}
	}

	if len(f.Hooks) > 0 {
		add("hooks (%s)", strings.Join(slices.Sorted(maps.Keys(f.Hooks)), ", "))
	}
	if f.DisableAllHooks {
		add("disableAllHooks")
	}
	var plugins []string
	for _, name := range slices.Sorted(maps.Keys(f.EnabledPlugins)) {
		if f.EnabledPlugins[name] != false {
			plugins = append(plugins, name)
		}
	}
	if len(plugins) > 0 {
		add("enabledPlugins (%s)", strings.Join(plugins, ", "))
	}
	if f.EnableAllProjectMcpServers {
		add("enableAllProjectMcpServers")
	}
	if len(f.EnabledMcpjsonServers) > 0 {
		add("enabledMcpjsonServers")
	}
	wider = append(wider, sandboxWider("sandbox", f.Sandbox, execute)...)
	return wider
}

// ruleAllowed reports whether the policy grants what an allow rule grants.
func ruleAllowed(rule string, e *policy.Effective) bool {
	tool, _, _ := strings.Cut(rule, "(")
	switch tool = strings.TrimSpace(tool); {
	case slices.Contains(shellTools, tool):
		return text(e, "permissions.execute") == allow
	case slices.Contains(writeTools, tool):
		return text(e, "permissions.write") == allow
	case slices.Contains(readTools, tool):
		return text(e, "permissions.read") == allow
	case slices.Contains(webTools, tool):
		return text(e, "permissions.infrastructure") == allow
	}
	return !strings.HasPrefix(tool, "mcp__") // no server is loaded in week 4
}

// sandboxWider lists the sandbox keys that loosen it. A key it does not know
// is reported too, unless it only denies.
func sandboxWider(prefix string, m map[string]any, execute string) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		name, v := prefix+"."+k, m[k]
		if sub, ok := v.(map[string]any); ok && k != "ripgrep" {
			out = append(out, sandboxWider(name, sub, execute)...)
			continue
		}
		l, isList := v.([]any)
		switch {
		case isList && len(l) == 0, strings.HasPrefix(k, "deny"), k == "deniedDomains":
		case k == "enabled", k == "failIfUnavailable", k == "strictAllowlist":
			if v != true {
				out = append(out, name)
			}
		case k == "autoAllowBashIfSandboxed":
			if v != false && execute != allow {
				out = append(out, name)
			}
		case v == false, prefix == "sandbox.credentials" && k != "preset":
		default:
			out = append(out, name)
		}
	}
	return out
}
