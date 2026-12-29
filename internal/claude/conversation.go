package claude

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
)

// EventKind says what an Event is about.
type EventKind string

const (
	EventTurn        EventKind = "turn"        // Claude starts to work, also without a message from the person
	EventDelta       EventKind = "delta"       // a piece of a text, live
	EventText        EventKind = "text"        // that text, complete
	EventTool        EventKind = "tool"        // a tool is going to be used
	EventToolResult  EventKind = "tool result" // and how it ended
	EventResult      EventKind = "result"      // the turn ended
	EventInterrupted EventKind = "interrupted" // Interrupt stopped the process
	EventExit        EventKind = "exit"        // the process ended without being asked to
)

// Event is something that happened in a conversation.
type Event struct {
	Kind   EventKind
	Parent string // the call that started the subagent it comes from; "" is the main conversation
	Text   string // of a delta, a text or a result
	Failed bool   // of a tool result or a result
	Err    error  // of an exit

	ID    string // of a tool and its result
	Tool  string
	Input json.RawMessage

	Model  string  // of a turn
	Tokens int     // of a result: context in use
	Window int     // of a result: size of the context, 0 if unknown
	Cost   float64 // of a result: estimated total in dollars
}

const interruptGrace = 5 * time.Second

var closeGrace = 5 * time.Second // the tests shorten it

// StreamArgs are the arguments of a session without the interface of Claude
// Code, held through its input and output. mcpFile holds the Config of an Asker.
func StreamArgs(settingsFile, mcpFile, model, plugin, agents string) []string {
	return append([]string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--mcp-config", mcpFile, "--permission-prompt-tool", "mcp__" + askServer + "__" + askTool},
		Args(settingsFile, model, plugin, agents, "")...)
}

// Conversation is one conversation with Claude Code. Its process starts with
// the first message, and after an interruption or a failure the next message
// starts another that resumes it.
//
// Someone must read Events until Close is called. Send and Interrupt may wait
// for the events, so they are not for the goroutine that reads them.
type Conversation struct {
	ctx    context.Context
	inst   core.ClaudeInstance
	dir    string
	args   []string
	events chan Event
	quit   chan struct{} // closed when the events no longer matter

	sending sync.Mutex // one message at a time; never held by Interrupt

	mu     sync.Mutex // the rest
	id     string
	exists bool // Claude Code said init: it can be resumed and has the context
	run    *run
	closed bool

	// Only the goroutine of the current process uses these.
	model  string
	tokens int
}

// run is one process of the conversation.
type run struct {
	proc     *platform.Process
	stdin    io.WriteCloser
	stopping bool          // by Interrupt or already ended; guarded by Conversation.mu
	done     chan struct{} // its last event was delivered
}

// NewConversation prepares a conversation with args, from StreamArgs. It
// starts nothing.
func NewConversation(ctx context.Context, inst core.ClaudeInstance, dir string, args []string) *Conversation {
	return &Conversation{ctx: ctx, inst: inst, dir: dir, args: args, id: newUUID(),
		events: make(chan Event), quit: make(chan struct{})}
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:]) // it never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Events is closed by Close.
func (c *Conversation) Events() <-chan Event { return c.events }

// Send gives Claude a message. During a turn, Claude Code queues it.
func (c *Conversation) Send(text string) error {
	line, err := json.Marshal(map[string]any{"type": "user", "message": map[string]string{"role": "user", "content": text}})
	if err != nil {
		return err
	}
	c.sending.Lock()
	defer c.sending.Unlock()
	r, err := c.running()
	if err != nil {
		return err
	}
	if _, err := r.stdin.Write(append(line, '\n')); err != nil {
		return fmt.Errorf(i18n.T("Claude Code did not receive the message; send it again: %w", "Claude Code no recibió el mensaje; envíalo otra vez: %w"), err)
	}
	return nil
}

// running returns the current process, or starts one.
func (c *Conversation) running() (*run, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.run != nil && c.run.stopping {
		r := c.run
		c.mu.Unlock()
		<-r.done
		c.mu.Lock()
	}
	if c.closed {
		return nil, errors.New(i18n.T("the conversation is closed", "la conversación está cerrada"))
	}
	if c.run != nil {
		return c.run, nil
	}
	flag := "--session-id"
	if c.exists {
		flag = "--resume"
	}
	cmd := exec.CommandContext(c.ctx, c.inst.Executable, append(append([]string{}, c.args...), flag, c.id)...)
	cmd.Dir, cmd.Env = c.dir, InstanceEnv(os.Environ(), c.inst)
	stderr := &tail{}
	cmd.Stderr = stderr
	// Not StdoutPipe: platform.Start waits for the process from the beginning,
	// and that would close the pipe with lines still to be read.
	out, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = w
	stdin, err := cmd.StdinPipe()
	if err == nil {
		r := &run{stdin: stdin, done: make(chan struct{})}
		if r.proc, err = platform.Start(cmd); err == nil {
			w.Close()
			c.run = r
			go c.read(r, out, stderr)
			return r, nil
		}
		stdin.Close()
	}
	w.Close()
	out.Close()
	return nil, fmt.Errorf(i18n.T("could not run Claude Code (%s): %w", "no se pudo ejecutar Claude Code (%s): %w"), c.inst.Executable, err)
}

// Interrupt stops what Claude is doing, its commands and its subagents. The
// conversation goes on with the next message.
func (c *Conversation) Interrupt() error {
	c.mu.Lock()
	r := c.run
	if r != nil {
		r.stopping = true
	}
	c.mu.Unlock()
	if r == nil {
		return nil
	}
	return r.proc.Terminate(interruptGrace)
}

// Close ends the conversation. Claude Code gets a moment to finish by itself.
func (c *Conversation) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	r := c.run
	c.mu.Unlock()
	close(c.quit)
	var err error
	if r != nil {
		r.stdin.Close()
		select {
		case <-r.proc.Done():
		case <-time.After(closeGrace):
			err = r.proc.Terminate(interruptGrace)
		}
		if err == nil {
			<-r.done
		}
	}
	if err == nil {
		close(c.events)
	}
	return err
}

func (c *Conversation) emit(e Event) {
	select {
	case <-c.quit: // first, because select picks at random
		return
	default:
	}
	select {
	case c.events <- e:
	case <-c.quit:
	}
}

// read delivers the events of a process until it ends.
func (c *Conversation) read(r *run, out *os.File, stderr *tail) {
	defer close(r.done)
	defer out.Close()
	lines := bufio.NewReader(out) // not a Scanner: a line has no maximum length
	for {
		line, err := lines.ReadBytes('\n')
		for _, e := range c.parse(line) {
			c.emit(e)
		}
		if err != nil {
			break
		}
	}
	err := r.proc.Wait()
	c.mu.Lock()
	stopped := r.stopping
	r.stopping = true // the next message waits for the last event
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.run = nil
		c.mu.Unlock()
	}()
	if stopped {
		c.emit(Event{Kind: EventInterrupted})
		return
	}
	msg := i18n.T("Claude Code ended unexpectedly", "Claude Code terminó de forma inesperada")
	if err != nil {
		msg += " (" + err.Error() + ")"
	}
	if s := strings.TrimSpace(string(stderr.data)); s != "" {
		msg += ": " + s
	}
	c.emit(Event{Kind: EventExit, Err: errors.New(msg)})
}

type usage struct {
	Input         int `json:"input_tokens"`
	CacheCreation int `json:"cache_creation_input_tokens"`
	CacheRead     int `json:"cache_read_input_tokens"`
	Output        int `json:"output_tokens"`
}

// streamLine has the fields used of all the kinds of line.
type streamLine struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Session string `json:"session_id"`
	Parent  string `json:"parent_tool_use_id"`
	Model   string `json:"model"`
	Message struct {
		Content []struct {
			Type    string          `json:"type"`
			Text    string          `json:"text"`
			ID      string          `json:"id"`
			Name    string          `json:"name"`
			Input   json.RawMessage `json:"input"`
			ToolID  string          `json:"tool_use_id"`
			IsError bool            `json:"is_error"`
			Content json.RawMessage `json:"content"`
		} `json:"content"`
	} `json:"message"`
	Event struct {
		Type    string `json:"type"`
		Message struct {
			Usage usage `json:"usage"`
		} `json:"message"`
		Usage usage `json:"usage"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	IsError    bool     `json:"is_error"`
	Result     string   `json:"result"`
	Errors     []string `json:"errors"`
	Cost       float64  `json:"total_cost_usd"`
	ModelUsage map[string]struct {
		Window int `json:"contextWindow"`
	} `json:"modelUsage"`
}

// parse returns the events of a line. The format may grow, so what it does not
// know is ignored.
func (c *Conversation) parse(line []byte) []Event {
	var l streamLine
	var other *json.UnmarshalTypeError // a field with another type; the rest is still read
	if err := json.Unmarshal(line, &l); err != nil && !errors.As(err, &other) {
		return nil
	}
	switch l.Type {
	case "system":
		if l.Subtype != "init" {
			return nil
		}
		c.mu.Lock()
		c.exists = true
		if l.Session != "" {
			c.id = l.Session // /clear changes it
		}
		c.mu.Unlock()
		c.model = l.Model
		return []Event{{Kind: EventTurn, Model: l.Model}}
	case "stream_event":
		return c.parsePartial(l)
	case "assistant", "user":
		var events []Event
		for _, b := range l.Message.Content {
			switch {
			case b.Type == "text" && l.Type == "assistant":
				events = append(events, Event{Kind: EventText, Parent: l.Parent, Text: b.Text})
			case b.Type == "tool_use":
				events = append(events, Event{Kind: EventTool, Parent: l.Parent, ID: b.ID, Tool: b.Name, Input: b.Input})
			case b.Type == "tool_result":
				events = append(events, Event{Kind: EventToolResult, Parent: l.Parent, ID: b.ToolID, Failed: b.IsError, Text: resultText(b.Content)})
			}
		}
		return events
	case "result":
		e := Event{Kind: EventResult, Text: l.Result, Failed: l.IsError, Tokens: c.tokens, Window: l.ModelUsage[c.model].Window, Cost: l.Cost}
		if len(l.Errors) > 0 {
			e.Text = strings.Join(l.Errors, "\n")
		}
		return []Event{e}
	}
	return nil
}

func (c *Conversation) parsePartial(l streamLine) []Event {
	switch l.Event.Type {
	case "message_start":
		if u := l.Event.Message.Usage; l.Parent == "" {
			c.tokens = u.Input + u.CacheCreation + u.CacheRead
		}
	case "message_delta":
		if l.Parent == "" {
			c.tokens += l.Event.Usage.Output
		}
	case "content_block_delta":
		if l.Event.Delta.Type == "text_delta" {
			return []Event{{Kind: EventDelta, Parent: l.Parent, Text: l.Event.Delta.Text}}
		}
	}
	return nil
}

// resultText returns the text of a tool result: a string or a list of blocks.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &blocks)
	var texts []string
	for _, b := range blocks {
		if b.Text != "" {
			texts = append(texts, b.Text)
		}
	}
	return strings.Join(texts, "\n")
}

const maxStderr = 2000

// tail keeps the end of what is written to it.
type tail struct{ data []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if n := len(t.data) - maxStderr; n > 0 {
		t.data = t.data[n:]
	}
	return len(p), nil
}
