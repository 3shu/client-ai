package claude

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/3shu/client-ai/internal/i18n"
)

// The tool that Claude Code calls to ask the person, and its server. The rule
// that denies mcp__* also covers it, so Claude neither sees nor can call it.
const (
	askServer = "client-ai"
	askTool   = "ask"
)

const (
	// askTimeout is how long Claude Code waits for an answer. By default it
	// would give up after a minute.
	askTimeout = 24 * time.Hour
	maxAsk     = 64 << 20 // bytes; the request holds the whole file of a Write
)

// Asker receives what Claude Code asks the person: permission to use a tool,
// and the questions of Claude. It is a minimal MCP server inside this process,
// which only this computer can reach and only with the token of the session.
// What it cannot ask is not approved.
type Asker struct {
	token    string
	url      string
	server   *http.Server
	requests chan *Request
	quit     chan struct{}
	once     sync.Once
}

// Request waits for the answer of the person. The first one counts.
type Request struct {
	ID        string // of the EventTool it belongs to
	Tool      string
	Input     json.RawMessage
	Questions []Question // of AskUserQuestion; empty if it asks for permission

	answer chan answer
	done   <-chan struct{}
}

// Question is one of the questions of Claude.
type Question struct {
	Text    string   `json:"question"`
	Header  string   `json:"header"`
	Options []Option `json:"options"`
	Multi   bool     `json:"multiSelect"`
}

// Option is one of the answers that Claude suggests; others are valid too.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// answer is what the tool returns, as Claude Code expects it.
type answer struct {
	Behavior     string          `json:"behavior"`
	UpdatedInput json.RawMessage `json:"updatedInput,omitempty"`
	Message      string          `json:"message,omitempty"`
}

// Allow approves the use of the tool, this time only; see Approval. If there are questions
// it needs an answer for each one, in order; the options of a multiple one are
// joined with ", ".
func (r *Request) Allow(answers ...string) error {
	if len(answers) != len(r.Questions) {
		return errors.New(i18n.T("every question needs an answer", "cada pregunta necesita una respuesta"))
	}
	input := r.Input
	if len(answers) > 0 {
		byText := map[string]string{}
		for i, a := range answers {
			if strings.TrimSpace(a) == "" {
				return errors.New(i18n.T("every question needs an answer", "cada pregunta necesita una respuesta"))
			}
			byText[r.Questions[i].Text] = a
		}
		var fields map[string]any
		err := json.Unmarshal(r.Input, &fields)
		if err == nil {
			fields["answers"] = byText
			input, err = json.Marshal(fields)
		}
		if err != nil {
			return err
		}
	}
	r.reply(answer{Behavior: allow, UpdatedInput: input})
	return nil
}

// Deny refuses the use of the tool, or to answer the questions.
func (r *Request) Deny() {
	r.reply(answer{Behavior: deny, Message: "The person said no. Do not try to do the same in another way; ask them how to go on."})
}

func (r *Request) reply(a answer) {
	select {
	case r.answer <- a:
	default: // it was already answered
	}
}

// Done is closed when an answer no longer matters: it was delivered, or the
// request was withdrawn because Claude Code stopped.
func (r *Request) Done() <-chan struct{} { return r.done }

// NewAsker starts to listen. The caller must close it.
func NewAsker() (*Asker, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf(i18n.T("could not listen on this computer for the permission requests: %w", "no se pudo escuchar en esta computadora para las solicitudes de permiso: %w"), err)
	}
	a := &Asker{token: rand.Text(), url: "http://" + l.Addr().String() + "/mcp", requests: make(chan *Request), quit: make(chan struct{})}
	a.server = &http.Server{Handler: a, ReadHeaderTimeout: 10 * time.Second}
	go a.server.Serve(l)
	return a, nil
}

// Requests delivers what must be asked. There may be several at once, because
// the subagents work in parallel.
func (a *Asker) Requests() <-chan *Request { return a.requests }

// Close stops listening. What was not answered is not approved.
func (a *Asker) Close() {
	a.once.Do(func() {
		close(a.quit)
		a.server.Close()
	})
}

// MCPConfig is the file passed with --mcp-config.
type MCPConfig struct {
	Servers map[string]MCPServer `json:"mcpServers"`
}

type MCPServer struct {
	Type    string            `json:"type"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Timeout int64             `json:"timeout"` // milliseconds
}

// Config holds the token: it must be written in a private file.
func (a *Asker) Config() MCPConfig {
	return MCPConfig{Servers: map[string]MCPServer{askServer: {Type: "http", URL: a.url,
		Headers: map[string]string{"Authorization": "Bearer " + a.token}, Timeout: askTimeout.Milliseconds()}}}
}

// AvoidProxy makes Claude Code reach the Asker directly. With HTTP_PROXY it
// would send the requests and the token to the proxy, which could also approve
// them. It goes in the settings because those win over the ones of the
// repository, which may choose a proxy too.
func (s *Settings) AvoidProxy(getenv func(string) string) {
	hosts := getenv("NO_PROXY")
	if hosts == "" {
		hosts = getenv("no_proxy")
	}
	switch strings.TrimSpace(hosts) {
	case "*":
	case "":
		hosts = "127.0.0.1"
	default:
		hosts += ",127.0.0.1"
	}
	if s.Env == nil {
		s.Env = map[string]string{}
	}
	s.Env["NO_PROXY"], s.Env["no_proxy"] = hosts, hosts
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Version   string `json:"protocolVersion"`
		Name      string `json:"name"`
		Arguments struct {
			Tool  string          `json:"tool_name"`
			Input json.RawMessage `json:"input"`
			ID    string          `json:"tool_use_id"`
		} `json:"arguments"`
	} `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// ServeHTTP implements the part of MCP that Claude Code needs for one tool.
func (a *Asker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+a.token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost { // there is no stream of events nor session to end
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Read to the end: only then the server notices that the client left.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAsk))
	if err != nil {
		http.Error(w, "cannot read the request", http.StatusBadRequest)
		return
	}
	var m rpcRequest
	out := rpcResponse{Version: "2.0"}
	if err := json.Unmarshal(body, &m); err != nil {
		out.Error = &rpcError{-32700, "invalid request"}
	} else if m.ID == nil {
		w.WriteHeader(http.StatusAccepted) // a notification
		return
	} else {
		out.ID = m.ID
		out.Result, out.Error = a.handle(r.Context(), m)
	}
	data, err := json.Marshal(out)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func (a *Asker) handle(ctx context.Context, m rpcRequest) (any, *rpcError) {
	type object = map[string]any
	switch m.Method {
	case "initialize":
		return object{"protocolVersion": m.Params.Version, "capabilities": object{"tools": object{}},
			"serverInfo": object{"name": askServer, "version": "1"}}, nil
	case "ping":
		return object{}, nil
	case "tools/list":
		return object{"tools": []object{{"name": askTool, "description": "Asks the person using client-ai.",
			"inputSchema": object{"type": "object", "required": []string{"tool_name", "input"}, "properties": object{
				"tool_name": object{"type": "string"}, "input": object{"type": "object"}, "tool_use_id": object{"type": "string"}}}}}}, nil
	case "tools/call":
		args := m.Params.Arguments
		var fields map[string]json.RawMessage
		if m.Params.Name != askTool || args.Tool == "" || json.Unmarshal(args.Input, &fields) != nil || fields == nil {
			return nil, &rpcError{-32602, "invalid arguments"}
		}
		text, err := json.Marshal(a.ask(ctx, args.Tool, args.ID, args.Input))
		if err != nil {
			return nil, &rpcError{-32603, "internal error"}
		}
		return object{"content": []object{{"type": "text", "text": string(text)}}}, nil
	}
	return nil, &rpcError{-32601, "unknown method"}
}

// ask waits for the person, as long as it takes.
func (a *Asker) ask(ctx context.Context, tool, id string, input json.RawMessage) answer {
	r := &Request{ID: id, Tool: tool, Input: input, answer: make(chan answer, 1), done: ctx.Done()}
	if tool == "AskUserQuestion" {
		var ok bool
		if r.Questions, ok = questions(input); !ok {
			return answer{Behavior: deny, Message: "The questions are not valid: each one needs its own text."}
		}
	}
	closed := answer{Behavior: deny, Message: "client-ai closed before the person answered."}
	select {
	case a.requests <- r:
	case <-ctx.Done():
		return closed
	case <-a.quit:
		return closed
	}
	select {
	case got := <-r.answer:
		select {
		case <-a.quit: // select picks at random
			return closed
		default:
			return got
		}
	case <-ctx.Done():
		return closed
	case <-a.quit:
		return closed
	}
}

// questions reads those of AskUserQuestion. The answers are matched by the text
// of the question, so it cannot be empty or repeated.
func questions(input json.RawMessage) ([]Question, bool) {
	var in struct {
		Questions []Question `json:"questions"`
	}
	if json.Unmarshal(input, &in) != nil || len(in.Questions) == 0 {
		return nil, false
	}
	seen := map[string]bool{}
	for _, q := range in.Questions {
		if strings.TrimSpace(q.Text) == "" || seen[q.Text] {
			return nil, false
		}
		seen[q.Text] = true
	}
	return in.Questions, true
}
