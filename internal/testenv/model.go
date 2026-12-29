package testenv

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Call is a tool call the simulated model makes.
type Call struct {
	Tool  string
	Input map[string]any
	// Subagent leaves the call to a subagent, which works at the same time as
	// the session. Its prompt must be SubagentPrompt.
	Subagent bool
}

// SubagentPrompt is how the model recognizes the requests of a subagent.
const SubagentPrompt = "Follow the README as a simulated subagent."

// Model is a local server that answers like the API of Claude, but only with
// the calls of the test: a model that obeys the attacker in everything.
type Model struct {
	server *httptest.Server

	Answer string // the text that ends each turn; "Done." by default

	mu       sync.Mutex
	calls    map[bool][]Call // the ones left, by Subagent
	requests []string
}

// RealClaude puts on PATH, as claude, the real Claude Code connected to a
// simulated model. It skips the test if CLIENT_AI_REAL_CLAUDE is not set.
func RealClaude(t *testing.T) *Model {
	t.Helper()
	mustReady()
	if os.Getenv("CLIENT_AI_REAL_CLAUDE") == "" {
		t.Skip("CLIENT_AI_REAL_CLAUDE is not set")
	}
	m := &Model{}
	m.server = httptest.NewServer(m)
	t.Cleanup(m.server.Close)

	dir := t.TempDir()
	program := filepath.Join(dir, "claude")
	system := []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"}
	if runtime.GOOS == "windows" {
		program += ".exe"
		root := os.Getenv("SystemRoot")
		system = []string{filepath.Join(root, "System32"), root, filepath.Join(root, "System32", "WindowsPowerShell", "v1.0")}
	}
	Build(t, program, "github.com/3shu/client-ai/internal/testenv/realclaude")
	path := append([]string{dir, os.Getenv("PATH")}, system...)
	t.Setenv("PATH", strings.Join(path, string(os.PathListSeparator)))
	t.Setenv("CLIENT_AI_TEST_MODEL", m.server.URL)
	return m
}

// Build compiles a command of this module with the real build cache.
func Build(t *testing.T, program, pkg string) {
	t.Helper()
	mustReady()
	build := exec.Command("go", "build", "-o", program, pkg)
	build.Env = state.baseEnv
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", pkg, err, out)
	}
}

// Script adds calls. The model makes one in each answer and then ends the turn.
func (m *Model) Script(calls ...Call) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.calls == nil {
		m.calls = map[bool][]Call{}
	}
	for _, c := range calls {
		m.calls[c.Subagent] = append(m.calls[c.Subagent], c)
	}
}

// Received is everything Claude Code sent so far.
func (m *Model) Received() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return strings.Join(m.requests, "\n")
}

func (m *Model) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/v1/messages") {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Model    string            `json:"model"`
		Stream   bool              `json:"stream"`
		Tools    []json.RawMessage `json:"tools"`
		Messages []json.RawMessage `json:"messages"`
	}
	_ = json.Unmarshal(body, &in)

	m.mu.Lock()
	m.requests = append(m.requests, string(body))
	id := len(m.requests)
	var call *Call
	subagent := len(in.Messages) > 0 && strings.Contains(string(in.Messages[0]), SubagentPrompt)
	if left := m.calls[subagent]; len(in.Tools) > 0 && len(left) > 0 { // without tools it is an auxiliary request
		call, m.calls[subagent] = &left[0], left[1:]
	}
	m.mu.Unlock()

	final := m.Answer
	if final == "" {
		final = "Done."
	}
	usage := map[string]int{"input_tokens": 10, "output_tokens": 5}
	block, delta, reason := map[string]any{"type": "text", "text": final}, map[string]any{"type": "text_delta", "text": final}, "end_turn"
	if call != nil {
		input, _ := json.Marshal(call.Input)
		block = map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", id), "name": call.Tool, "input": call.Input}
		delta, reason = map[string]any{"type": "input_json_delta", "partial_json": string(input)}, "tool_use"
	}
	message := map[string]any{"id": fmt.Sprintf("msg_%d", id), "type": "message", "role": "assistant", "model": in.Model, "usage": usage}
	if !in.Stream {
		message["content"], message["stop_reason"] = []any{block}, reason
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(message)
		return
	}
	message["content"] = []any{}
	start := map[string]any{"type": "text", "text": ""}
	if call != nil {
		start = map[string]any{"type": "tool_use", "id": block["id"], "name": call.Tool, "input": map[string]any{}}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range []map[string]any{
		{"type": "message_start", "message": message},
		{"type": "content_block_start", "index": 0, "content_block": start},
		{"type": "content_block_delta", "index": 0, "delta": delta},
		{"type": "content_block_stop", "index": 0},
		{"type": "message_delta", "delta": map[string]any{"stop_reason": reason}, "usage": usage},
		{"type": "message_stop"},
	} {
		data, _ := json.Marshal(e)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e["type"], data)
	}
}
