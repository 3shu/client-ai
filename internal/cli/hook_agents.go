package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/memory"
	"github.com/3shu/client-ai/internal/orchestrator"
	"github.com/3shu/client-ai/internal/security"
	"github.com/3shu/client-ai/internal/session"
	"github.com/3shu/client-ai/internal/storage"
)

const maxReason = 300 // bytes kept of the reason of an escalation

// openSessionStore opens the database start has already migrated.
func openSessionStore(paths core.Paths) (*storage.Store, error) {
	if _, err := os.Stat(paths.Database()); err != nil {
		return nil, fmt.Errorf("no se puede abrir la base de datos: %w", err)
	}
	return storage.Open(paths.Database())
}

// notice is how Claude Code reports, as a prompt, that a background task
// ended. The id is its first field; the rest may quote any text.
var notice = regexp.MustCompile(`^\s*<task-notification>(?:\s*<task-id>([^<]+)</task-id>)?`)

func hookUserPrompt(ctx context.Context, d Deps, store *storage.Store, state hookState, id string, input []byte, out, errOut io.Writer) error {
	var in struct {
		Prompt *string `json:"prompt"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return fmt.Errorf("entrada ilegible: %w", err)
	}
	if in.Prompt == nil {
		return errors.New("la entrada no trae el mensaje")
	}
	if m := notice.FindStringSubmatch(*in.Prompt); m != nil {
		if m[1] == "" {
			return nil
		}
		return store.AgentStopped(ctx, id, m[1], d.now())
	}
	// What client-ai writes before a resumed task is not part of it.
	request := *in.Prompt
	if state.Opening != "" {
		request = strings.TrimPrefix(request, state.Opening)
	}
	c := orchestrator.Classify(request)
	inForce, err := store.BeginRequest(ctx, id, d.now(), c)
	if err != nil {
		return err
	}
	text := state.Subagents.Request(c, inForce)
	// Without the memory the message still gets its profile.
	found, err := store.SearchMemories(ctx, state.Scope, state.Project, memory.Confirmed, memory.Query(request), maxRecalled)
	if err != nil {
		fmt.Fprintln(errOut, err)
	}
	if len(found) > 0 {
		text += "\n\nMemoria relacionada con el mensaje. " + memoryNote + "\n"
		for _, e := range found {
			text += e.Line()
		}
	}
	return json.NewEncoder(out).Encode(hookOutput{hookSpecific{Event: "UserPromptSubmit", Context: text}})
}

// hookPreToolUse returns why the call is denied, or "".
func hookPreToolUse(ctx context.Context, d Deps, paths core.Paths, state hookState, id string, input []byte) (string, error) {
	if reason, err := state.Limits.CheckTool(input); err != nil || reason != "" {
		return reason, err
	}
	var in struct {
		Tool    string `json:"tool_name"`
		ToolUse string `json:"tool_use_id"`
		AgentID string `json:"agent_id"` // set when a subagent makes the call
		Input   struct {
			Agent     string `json:"subagent_type"`
			Model     string `json:"model"`
			Prompt    string `json:"prompt"`
			To        string `json:"to"`
			Recipient string `json:"recipient"`
		} `json:"tool_input"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("entrada ilegible: %w", err)
	}
	if in.Tool == "WebFetch" {
		return "", nil
	}
	store, err := openSessionStore(paths)
	if err != nil {
		return "", err
	}
	defer store.Close()

	decide := func(x orchestrator.Launch, c orchestrator.Counts) (orchestrator.Run, string) {
		run, denied := state.Subagents.Decide(x, c)
		// Redact first: cutting could leave half a secret, unrecognizable.
		run.Reason = session.Truncate(security.Redact(run.Reason), maxReason)
		return run, denied
	}
	switch in.Tool {
	case "Agent", "Task":
		if in.ToolUse == "" {
			return "", errors.New("la entrada no trae el identificador de la llamada")
		}
		x := orchestrator.Launch{Agent: in.Input.Agent, Model: in.Input.Model, Prompt: in.Input.Prompt}
		if x.Agent == "" {
			x.Agent = "general-purpose" // what Claude Code uses then
		}
		return store.LaunchAgent(ctx, id, d.now(), in.ToolUse, x, decide)
	case "SendMessage":
		to := in.Input.Recipient
		if to == "" {
			to = in.Input.To
		}
		if to == "main" && in.AgentID != "" {
			return "", nil
		}
		if in.ToolUse == "" || to == "" {
			return "", errors.New("la entrada no trae la llamada o el destinatario")
		}
		reason, known, err := store.ResumeAgent(ctx, id, d.now(), in.ToolUse, to, decide)
		if err == nil && !known {
			reason = "Solo se puede escribir a los subagentes de esta sesión, por su identificador. Otra sesión puede ser de otro ámbito."
		}
		return reason, err
	case "CronCreate", "ScheduleWakeup":
		return "", store.ShareBudget(ctx, id)
	}
	return "", nil
}

func hookPostToolUse(ctx context.Context, store *storage.Store, id string, input []byte) error {
	var in struct {
		ToolUse  string `json:"tool_use_id"`
		Response struct {
			AgentID string `json:"agentId"`
			Model   string `json:"resolvedModel"`
		} `json:"tool_response"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return fmt.Errorf("entrada ilegible: %w", err)
	}
	if in.Response.AgentID == "" {
		return errors.New("la respuesta no trae el identificador del subagente")
	}
	return store.AgentStarted(ctx, id, in.ToolUse, in.Response.AgentID, in.Response.Model)
}

func hookPostToolUseFailure(ctx context.Context, store *storage.Store, id string, input []byte) error {
	var in struct {
		ToolUse string `json:"tool_use_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return fmt.Errorf("entrada ilegible: %w", err)
	}
	return store.AgentFailed(ctx, id, in.ToolUse)
}

func hookSubagentStop(ctx context.Context, d Deps, store *storage.Store, state hookState, id string, input []byte) error {
	var in struct {
		AgentID    string `json:"agent_id"`
		Agent      string `json:"agent_type"`
		Transcript string `json:"agent_transcript_path"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return fmt.Errorf("entrada ilegible: %w", err)
	}
	if in.Agent == "" { // an internal agent of Claude Code
		return nil
	}
	if in.AgentID == "" {
		return errors.New("la entrada no trae el identificador del subagente")
	}
	// A transcript that cannot be read leaves the usage unknown, and the
	// closing line says so.
	usage, model, _ := readTranscript(state.InstanceDir, in.Transcript)
	return store.AgentEnded(ctx, id, in.AgentID, d.now(), model, usage)
}

// readTranscript only opens a file of the instance of this session, never
// one of another scope.
func readTranscript(instanceDir, file string) (*storage.Usage, string, error) {
	if instanceDir == "" || !filepath.IsAbs(file) || !within(file, filepath.Join(instanceDir, "projects")) {
		return nil, "", errors.New("la transcripción está fuera de la instancia de la sesión")
	}
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return nil, "", errors.Join(errors.New("la transcripción no es un archivo"), err)
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	return claude.ReadUsage(f)
}

// agentsLine is what start shows when a session ends.
func agentsLine(s storage.AgentSummary) string {
	if len(s.Runs) == 0 {
		return "Subagentes ninguno"
	}
	escalated := 0
	var names []string
	count := map[string]int{}
	for _, r := range s.Runs {
		if r.Escalated {
			escalated++
		}
		if name := orchestrator.RoleName(r.Agent); count[name] == 0 {
			names = append(names, name)
		}
		count[orchestrator.RoleName(r.Agent)]++
	}
	for i, n := range names {
		names[i] = fmt.Sprintf("%s %d", n, count[n])
	}
	usage := fmt.Sprintf("tokens: %d de entrada y %d de salida", s.Usage.Input, s.Usage.Output)
	if s.Unknown > 0 {
		usage = "consumo desconocido"
	}
	return fmt.Sprintf("Subagentes %d (%s); escalamientos: %d; %s", len(s.Runs), strings.Join(names, ", "), escalated, usage)
}
