package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/security"
)

// ReviewSettings are the ones of the session of a reviewer: it reads the
// repository and nothing else. It runs no commands, so it needs no sandbox, and
// it has no hooks because there is nothing left for them to decide.
func ReviewSettings(s Session) Settings {
	s.Repo = RepoSettings{} // they are not loaded
	out := Translate(s)
	for _, tools := range [][]string{writeTools, shellTools, webTools, {"Agent", "Task", "Skill"}} {
		out.Permissions.Deny = append(out.Permissions.Deny, tools...)
	}
	// Nobody can answer during a review. The person who starts it approves
	// the reads of the repository.
	out.Permissions.Ask, out.Permissions.Allow = []string{}, []string{}
	out.Sandbox = Sandbox{Network: SandboxNetwork{AllowedDomains: []string{}, StrictAllowlist: true}}
	out.Hooks, out.DisableAllHooks = map[string][]Hook{}, true
	return out
}

// ReviewArgs are its arguments. It loads no settings, instructions, agents or
// skills of the repository: the change under review may have edited them.
func ReviewArgs(settingsFile, model, schema string) []string {
	return []string{"-p", "--output-format", "json", "--json-schema", schema, "--setting-sources", "", "--settings", settingsFile,
		"--strict-mcp-config", "--tools", "Read,Grep,Glob", "--disable-slash-commands", "--no-session-persistence", "--model", model}
}

// SecretFiles are the patterns of the files of a repository that the agent
// never reads.
func SecretFiles() []string {
	return slices.DeleteFunc(slices.Clone(secretFiles), func(f string) bool { return strings.HasPrefix(f, "~/") })
}

// ReviewAnswer is what a reviewer returned.
type ReviewAnswer struct {
	Data   json.RawMessage // with the shape of the schema
	Models []string
	Input  int64 // tokens, also the ones of the cache
	Output int64
}

// RunReview sends request to a session opened with args and waits for its
// answer. The end of ctx ends it.
func RunReview(ctx context.Context, inst core.ClaudeInstance, dir string, args []string, request string) (ReviewAnswer, error) {
	var a ReviewAnswer
	cmd := exec.Command(inst.Executable, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, InstanceEnv(os.Environ(), inst), strings.NewReader(request)
	var out bytes.Buffer
	var errOut tail
	cmd.Stdout, cmd.Stderr = &out, &errOut
	p, err := platform.Start(cmd)
	if err != nil {
		return a, err
	}
	select {
	case <-p.Done():
	case <-ctx.Done():
		return a, errors.Join(ctx.Err(), p.Terminate(closeGrace))
	}
	var r struct {
		IsError bool            `json:"is_error"`
		Result  string          `json:"result"`
		Data    json.RawMessage `json:"structured_output"`
		Usage   map[string]struct {
			Input         int64 `json:"inputTokens"`
			Output        int64 `json:"outputTokens"`
			CacheRead     int64 `json:"cacheReadInputTokens"`
			CacheCreation int64 `json:"cacheCreationInputTokens"`
		} `json:"modelUsage"`
	}
	exit, bad := p.Wait(), json.Unmarshal(out.Bytes(), &r)
	for name, u := range r.Usage {
		a.Models = append(a.Models, name)
		a.Input += u.Input + u.CacheRead + u.CacheCreation
		a.Output += u.Output
	}
	slices.Sort(a.Models)
	if exit != nil || bad != nil || r.IsError || len(r.Data) == 0 || string(r.Data) == "null" {
		detail := strings.TrimSpace(r.Result + "\n" + string(errOut.data))
		return a, fmt.Errorf(i18n.T("Claude Code did not return a review (%v): %s", "Claude Code no devolvió una revisión (%v): %s"), errors.Join(exit, bad), security.Redact(detail))
	}
	a.Data = r.Data
	return a, nil
}
