// Package shell is the screen of client-ai: a conversation with Claude Code,
// the box to write in, the permissions and questions, and a panel of status. It decides nothing:
// it shows what it receives and returns what the person answers.
package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/i18n"
)

// Shell is what the screen needs from a session.
type Shell struct {
	Title    string
	Model    string // until Claude Code says which one it uses
	Notice   string // shown before the conversation
	First    string // message that opens the conversation, or ""
	Events   <-chan claude.Event
	Requests <-chan *claude.Request
	// Remember approves for good what claude.Request.Approval returns.
	Remember func(string) error
	// All of these may take long, and may still be running when Run returns.
	Send      func(string) error
	Interrupt func() error
	Status    func() []Row           // what the panel shows, besides the conversation
	Tasks     func() (string, error) // the open ones
	Open      func(Next) error       // why a session cannot open with a task, or nil
}

// Next is the session to open after this one: with a new task or with the
// number of an open one. The zero value is none.
type Next struct {
	Task   string
	Resume int64
}

// Run shows the screen until the person leaves or asks for another session. If
// Claude was working, it is interrupted. in and out must be the terminal
// itself, not a wrapper.
func (s Shell) Run(ctx context.Context, in io.Reader, out io.Writer) (Next, error) {
	m := newModel(s)
	if _, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out)).Run(); err != nil {
		return Next{}, err
	}
	return m.next, nil
}

// quiet is how long the keyboard must rest before a request accepts a key, so
// that what was being written when it appeared does not answer it.
var quiet = 700 * time.Millisecond

const (
	inputLines = 3
	// Lines around the text of the conversation and of a request: the title,
	// the status and the box to write in, and the frame and two lines of the
	// request.
	fixedLines = 2 + inputLines + 2
	askLines   = 4
	// Under these a request could not be shown whole.
	minWidth  = 40
	minHeight = fixedLines + askLines + 4
)

var (
	dim     = lipgloss.NewStyle().Faint(true)
	bold    = lipgloss.NewStyle().Bold(true)
	failure = lipgloss.NewStyle().Foreground(lipgloss.Red)
	frame   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder())
	asking  = frame.BorderForeground(lipgloss.Yellow)
)

type (
	eventMsg     claude.Event
	requestMsg   *claude.Request
	withdrawnMsg struct{ r *claude.Request }
	armMsg       int // the armSeq it belongs to
	sentMsg      struct {
		text string
		err  error
	}
	stoppedMsg struct{ err error }
	tasksMsg   struct {
		text string
		err  error
	}
	openMsg struct {
		next    Next
		written string
		err     error
	}
)

type model struct {
	Shell
	width, height int
	log           viewport.Model
	entries       []*entry
	live          string // text that is arriving
	input         textarea.Model

	working  bool   // a turn is under way
	waiting  string // message whose turn has not begun
	queued   bool   // others were sent during the turn
	spoke    bool   // the turn has shown a text
	agents   bool   // a subagent was launched since the process started
	stopping bool   // Interrupt has not returned
	quitting bool   // it leaves when Interrupt returns
	leaving  bool   // the last key was ctrl+c
	next     Next   // what opens when it leaves

	// The panel.
	rows              []Row
	refreshing, stale bool // it is being read; it changed meanwhile
	tokens, window    int
	cost, earlier     float64 // of this process and of the ones before

	sending bool // one at a time, to keep their order
	outbox  []string

	// The first request is on the screen.
	requests []*claude.Request
	ask      viewport.Model
	armed    bool // it accepts keys
	armSeq   int
	seen     bool // to its end: it can be approved
	answers  []string
	draft    string // what was being written before a question
}

func newModel(s Shell) *model {
	in := textarea.New()
	in.Prompt, in.ShowLineNumbers = "", false
	in.MaxHeight = 0 // otherwise it cuts what is pasted
	in.SetHeight(inputLines)
	in.KeyMap.InsertNewline.SetKeys("ctrl+j", "alt+enter", "shift+enter")
	in.Focus()
	m := &model{Shell: s, log: viewport.New(), ask: viewport.New(), input: in}
	if s.Notice != "" {
		m.add(entry{kind: note, text: strings.TrimSpace(s.Notice)})
	}
	return m
}

func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{textarea.Blink, m.nextEvent(), m.nextRequest(), m.refresh()}
	if m.First != "" {
		cmds = append(cmds, m.say(m.First))
	}
	return tea.Batch(cmds...)
}

func (m *model) nextEvent() tea.Cmd {
	return func() tea.Msg {
		if e, ok := <-m.Events; ok {
			return eventMsg(e)
		}
		return nil
	}
}

func (m *model) nextRequest() tea.Cmd {
	return func() tea.Msg {
		if r, ok := <-m.Requests; ok {
			return requestMsg(r)
		}
		return nil
	}
}

func (m *model) busy() bool { return m.working || m.waiting != "" }

// small says that a request would not fit.
func (m *model) small() bool { return m.width < minWidth || m.height < minHeight }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		for _, e := range m.entries {
			e.lines = nil
		}
		m.showRequest()
	case eventMsg:
		m.event(claude.Event(msg))
		cmd = m.nextEvent()
		switch msg.Kind {
		case claude.EventResult, claude.EventInterrupted, claude.EventExit:
			cmd = tea.Batch(cmd, m.refresh())
		case claude.EventToolResult:
			if m.agents { // how many there are may have changed
				cmd = tea.Batch(cmd, m.refresh())
			}
		}
	case statusMsg:
		m.rows, m.refreshing = msg, false
		if m.stale {
			cmd = m.refresh()
		}
	case tasksMsg:
		if msg.err != nil {
			m.add(entry{kind: problem, text: msg.err.Error()})
		} else {
			m.add(entry{kind: note, text: strings.TrimSpace(msg.text)})
		}
	case openMsg:
		cmd = m.open(msg)
	case requestMsg:
		r := (*claude.Request)(msg)
		m.requests = append(m.requests, r)
		cmd = tea.Batch(m.nextRequest(), func() tea.Msg { <-r.Done(); return withdrawnMsg{r} })
		if len(m.requests) == 1 {
			cmd = tea.Batch(cmd, m.begin())
		}
	case withdrawnMsg:
		if i := slices.Index(m.requests, msg.r); i >= 0 {
			cmd = m.drop(i)
		}
	case armMsg:
		if int(msg) == m.armSeq && len(m.requests) > 0 {
			m.armed = true
			if m.question() != nil {
				m.draft = m.input.Value()
				m.input.Reset()
			}
		}
	case sentMsg:
		m.sending = false
		if msg.err != nil {
			m.add(entry{kind: problem, text: msg.err.Error()})
			m.waiting = ""
			m.giveBack(msg.text)
		}
		cmd = m.flush()
	case stoppedMsg:
		m.stopping = false
		if msg.err != nil {
			m.add(entry{kind: problem, text: msg.err.Error()})
		}
		if m.quitting {
			cmd = tea.Quit
		}
	case tea.KeyPressMsg:
		cmd = m.key(msg)
	default: // what is pasted, the cursor
		if m.question() != nil || !m.armed {
			m.input, cmd = m.input.Update(msg)
		}
	}
	m.layout()
	return m, cmd
}

func (m *model) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	again := m.leaving
	m.leaving = k == "ctrl+c"
	switch {
	case m.leaving && again || m.leaving && m.busy():
		return m.leave()
	case m.leaving:
		return nil
	case k == "esc":
		return m.interrupt()
	case len(m.requests) > 0 && m.armed:
		return m.answer(msg)
	}
	var cmd, rearm tea.Cmd
	if len(m.requests) > 0 {
		rearm = m.arm()
	}
	switch k {
	case "pgup":
		m.log.PageUp()
	case "pgdown":
		m.log.PageDown()
	case "enter":
		cmd = m.submit()
	default:
		m.input, cmd = m.input.Update(msg)
	}
	return tea.Batch(cmd, rearm)
}

// submit takes what is written: a command of client-ai or a message. The rest
// of the commands are of Claude Code or of the repository.
func (m *model) submit() tea.Cmd {
	text := strings.TrimSpace(m.input.Value())
	if text == "" {
		return nil
	}
	m.input.Reset()
	name, rest := text, ""
	if i := strings.IndexFunc(text, unicode.IsSpace); i > 0 {
		name, rest = text[:i], strings.TrimSpace(text[i:])
	}
	refuse := func(why string) tea.Cmd {
		m.add(entry{kind: problem, text: why})
		m.giveBack(text)
		return nil
	}
	switch name {
	case "/task", "/tarea":
		if rest == "" {
			return refuse(i18n.T("Describe the task: /task <text>", "Describe la tarea: /tarea <texto>"))
		}
		return m.check(Next{Task: rest}, text)
	case "/resume", "/retomar":
		id, err := strconv.ParseInt(strings.TrimPrefix(rest, "#"), 10, 64)
		if err != nil || id < 1 {
			return refuse(i18n.T("Give the number of a task: /resume <n>. /tasks lists them.", "Indica el número de una tarea: /retomar <n>. /tareas las muestra."))
		}
		return m.check(Next{Resume: id}, text)
	}
	switch text {
	case "/exit", "/salir":
		return m.leave()
	case "/tasks", "/tareas":
		return func() tea.Msg {
			list, err := m.Tasks()
			return tasksMsg{list, err}
		}
	case "/help", "/ayuda":
		m.add(entry{kind: note, text: i18n.T(
			"Enter sends; Ctrl+J starts a new line.\nEsc interrupts Claude; the conversation goes on.\nPgUp and PgDn move through the conversation.\n/task <text> creates a task, /tasks lists the open ones and /resume <n> resumes one. Creating or resuming one opens another conversation.\n/exit closes client-ai.\nThe other commands that start with / go to Claude Code.",
			"Enter envía; Ctrl+J empieza otra línea.\nEsc interrumpe a Claude; la conversación sigue.\nRePág y AvPág recorren la conversación.\n/tarea <texto> crea una tarea, /tareas muestra las abiertas y /retomar <n> retoma una. Crear o retomar una abre otra conversación.\n/salir cierra client-ai.\nLos demás comandos que empiezan por / van a Claude Code.")})
		return nil
	}
	return m.say(text)
}

func (m *model) check(n Next, written string) tea.Cmd {
	return func() tea.Msg { return openMsg{n, written, m.Open(n)} }
}

// open leaves this session for another, unless there is a reason not to.
func (m *model) open(msg openMsg) tea.Cmd {
	if msg.err == nil && m.busy() {
		msg.err = errors.New(i18n.T("Claude is working. Wait, or press Esc to interrupt it, and try again.", "Claude está trabajando. Espera, o pulsa Esc para interrumpirlo, y vuelve a intentarlo."))
	}
	if msg.err != nil {
		m.add(entry{kind: problem, text: msg.err.Error()})
		m.giveBack(msg.written)
		return nil
	}
	cmd := m.leave()
	m.next = msg.next
	return cmd
}

func (m *model) say(text string) tea.Cmd {
	m.add(entry{kind: person, text: text})
	m.log.GotoBottom()
	if m.busy() {
		m.queued = true
	} else {
		m.waiting = text
	}
	m.outbox = append(m.outbox, text)
	return m.flush()
}

func (m *model) flush() tea.Cmd {
	if m.sending || len(m.outbox) == 0 {
		return nil
	}
	text := m.outbox[0]
	m.outbox, m.sending = m.outbox[1:], true
	return func() tea.Msg { return sentMsg{text, m.Send(text)} }
}

// giveBack returns to the box a message that Claude did not receive.
func (m *model) giveBack(text string) {
	if m.question() != nil && m.armed { // the box holds an answer
		if m.draft == "" {
			m.draft = text
		}
	} else if m.input.Value() == "" {
		m.input.SetValue(text)
	}
}

// interrupt also stops the subagents, which may go on after the turn.
func (m *model) interrupt() tea.Cmd {
	if m.stopping || !m.busy() && !m.agents {
		return nil
	}
	m.stopping = true
	return func() tea.Msg { return stoppedMsg{m.Interrupt()} }
}

func (m *model) leave() tea.Cmd {
	m.quitting, m.next = true, Next{}
	if m.stopping {
		return nil
	}
	if cmd := m.interrupt(); cmd != nil {
		return cmd
	}
	return tea.Quit
}

func (m *model) event(e claude.Event) {
	m.usage(e)
	switch e.Kind {
	case claude.EventTurn:
		m.working, m.waiting, m.queued, m.spoke = true, "", false, false
	case claude.EventDelta:
		if e.Parent == "" {
			m.live += e.Text
		}
	case claude.EventText:
		if e.Parent == "" {
			m.live, m.spoke = "", true
			m.add(entry{kind: said, text: e.Text})
		}
	case claude.EventTool:
		m.agents = m.agents || isAgent(e.Tool)
		m.add(entry{kind: tool, id: e.ID, inner: e.Parent != "", text: toolLabel(e.Tool, e.Input)})
	case claude.EventToolResult:
		for _, t := range slices.Backward(m.entries) {
			if t.kind == tool && t.id == e.ID {
				t.lines, t.state = nil, done
				if e.Failed {
					t.state = failed
					t.detail, _, _ = strings.Cut(strings.TrimSpace(e.Text), "\n")
				}
				break
			}
		}
	case claude.EventResult:
		m.working = false
		if e.Failed {
			m.add(entry{kind: problem, text: e.Text})
		} else if !m.spoke && e.Text != "" { // a command of Claude Code
			m.add(entry{kind: said, text: e.Text})
		}
		m.live = ""
	case claude.EventInterrupted, claude.EventExit:
		m.ended(e)
	}
}

// ended is for a process that stopped, whoever stopped it.
func (m *model) ended(e claude.Event) {
	if m.live != "" {
		m.add(entry{kind: said, text: m.live})
		m.live = ""
	}
	for _, t := range m.entries {
		if t.kind == tool && t.state == running {
			t.lines, t.state = nil, failed
		}
	}
	if e.Kind == claude.EventExit {
		m.add(entry{kind: problem, text: e.Err.Error()})
	} else {
		m.add(entry{kind: note, text: i18n.T("Interrupted. Write to go on.", "Interrumpido. Escribe para seguir.")})
	}
	if m.agents {
		m.add(entry{kind: note, text: i18n.T("Any subagent that was still working stopped too.", "Si algún subagente seguía trabajando, también se detuvo.")})
	}
	if m.queued {
		m.add(entry{kind: note, text: i18n.T("Claude may not have received what you sent during the turn.", "Es posible que Claude no haya recibido lo que enviaste durante el turno.")})
	}
	if m.waiting != "" {
		m.giveBack(m.waiting)
	}
	m.working, m.waiting, m.queued, m.agents = false, "", false, false
}

func (m *model) add(e entry) { m.entries = append(m.entries, &e) }

// question is the one on the screen, or nil if it asks for permission or
// nothing.
func (m *model) question() *claude.Question {
	if len(m.requests) == 0 || len(m.answers) >= len(m.requests[0].Questions) {
		return nil
	}
	return &m.requests[0].Questions[len(m.answers)]
}

// begin shows the first request.
func (m *model) begin() tea.Cmd {
	m.armed, m.answers = false, nil
	m.showRequest()
	return m.arm()
}

// arm waits, again, for the keyboard to rest.
func (m *model) arm() tea.Cmd {
	m.armSeq++
	seq := m.armSeq
	return tea.Tick(quiet, func(time.Time) tea.Msg { return armMsg(seq) })
}

// showRequest shows the first request, or its next question, from its start.
func (m *model) showRequest() {
	m.seen = false
	if len(m.requests) == 0 || m.small() {
		return
	}
	text := requestText(m.requests[0], m.question())
	lines := hardwrap(text, m.columns()-2)
	m.ask.SetWidth(m.columns() - 2)
	m.ask.SetHeight(min(len(lines), max(1, (m.height-fixedLines-askLines)*2/3)))
	m.ask.SetContentLines(lines)
	m.ask.GotoTop()
}

// drop removes a request that was answered or withdrawn.
func (m *model) drop(i int) tea.Cmd {
	restore := i == 0 && m.armed && len(m.requests[0].Questions) > 0
	m.requests = slices.Delete(m.requests, i, i+1)
	if restore {
		m.input.SetValue(m.draft)
		m.draft = ""
	}
	if i > 0 {
		return nil
	}
	m.armed, m.answers = false, nil
	if len(m.requests) == 0 {
		return nil
	}
	return m.begin()
}

// answer handles a key for the request on the screen.
func (m *model) answer(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	switch k {
	case "up":
		m.ask.ScrollUp(1)
		return nil
	case "down":
		m.ask.ScrollDown(1)
		return nil
	case "pgup":
		m.ask.PageUp()
		return nil
	case "pgdown":
		m.ask.PageDown()
		return nil
	}
	r := m.requests[0]
	if q := m.question(); q != nil {
		if k != "enter" {
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			return cmd
		}
		text := strings.TrimSpace(m.input.Value())
		if text == "" {
			return nil
		}
		m.input.Reset()
		m.answers = append(m.answers, answerOf(*q, text))
		if len(m.answers) < len(r.Questions) {
			m.showRequest()
			return nil
		}
		if err := r.Allow(m.answers...); err != nil {
			r.Deny()
			m.add(entry{kind: problem, text: err.Error()})
		}
		return m.drop(0)
	}
	switch {
	case strings.EqualFold(k, "n"):
		r.Deny()
	case (strings.EqualFold(k, yesKey()) || r.Approval() != "" && strings.EqualFold(k, onceKey())) && m.seen:
		// Before the answer, so that the same command does not ask again meanwhile.
		if c := r.Approval(); c != "" && strings.EqualFold(k, yesKey()) {
			if err := m.Remember(c); err != nil {
				m.add(entry{kind: problem, text: err.Error()})
			}
		}
		if err := r.Allow(); err != nil {
			r.Deny()
			m.add(entry{kind: problem, text: err.Error()})
		}
	default:
		return nil
	}
	return m.drop(0)
}

func yesKey() string { return i18n.T("y", "s") }

// onceKey approves a command without remembering it.
func onceKey() string { return i18n.T("o", "u") }

// layout gives each part its size and its text.
func (m *model) layout() {
	if m.small() {
		return
	}
	m.input.Placeholder = i18n.T("write, or /help", "escribe, o /ayuda")
	if m.question() != nil && m.armed {
		m.input.Placeholder = i18n.T("a number, or your own answer", "un número, o tu propia respuesta")
	}
	m.input.SetWidth(m.columns() - 2)
	height := m.height - fixedLines
	if len(m.requests) > 0 {
		height -= m.ask.Height() + askLines
		m.seen = m.seen || m.ask.AtBottom()
	}
	bottom := m.log.AtBottom()
	m.log.SetWidth(m.columns())
	m.log.SetHeight(height)
	// ponytail: joins every line on each event; keep only the last ones if a
	// very long conversation feels slow.
	var lines []string
	for _, e := range m.entries {
		if e.lines == nil {
			e.lines = e.render(m.columns())
		}
		lines = append(lines, e.lines...)
	}
	if m.live != "" {
		lines = append(lines, (&entry{kind: said, text: m.live}).render(m.columns())...)
	}
	m.log.SetContentLines(lines)
	if bottom {
		m.log.GotoBottom()
	}
}

func (m *model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	if m.small() {
		if m.width > 0 && m.height > 0 {
			v.Content = cut(i18n.T("Make the terminal bigger", "Agranda la terminal"), m.width)
		}
		return v
	}
	columns := m.columns()
	parts := []string{bold.Render(cut("CLIENT SHELL · "+clean(m.Title), columns)), m.log.View()}
	if len(m.requests) > 0 {
		inner := columns - 2
		title, hint := m.requestLines()
		parts = append(parts, asking.Width(columns).Render(bold.Render(cut(title, inner))+"\n"+m.ask.View()+"\n"+dim.Render(cut(hint, inner))))
	}
	parts = append(parts, dim.Render(cut(m.status(), columns)), frame.Width(columns).Render(m.input.View()))
	v.Content = strings.Join(parts, "\n")
	if columns < m.width {
		v.Content = lipgloss.JoinHorizontal(lipgloss.Top, v.Content, m.panel())
	}
	return v
}

// requestLines are the ones above and below the text of a request.
func (m *model) requestLines() (title, hint string) {
	r := m.requests[0]
	title = i18n.T("Permission", "Permiso")
	if n := len(r.Questions); n > 0 {
		title = fmt.Sprintf(i18n.T("Question %d of %d", "Pregunta %d de %d"), len(m.answers)+1, n)
	}
	if n := len(m.requests) - 1; n > 0 {
		title += fmt.Sprintf(i18n.T(" · %d more waiting", " · %d más en espera"), n)
	}
	switch {
	case !m.armed:
		hint = "…"
	case len(r.Questions) > 0:
		hint = i18n.T("Enter answers · ↑↓ scroll", "Enter responde · ↑↓ mueve el texto")
	case !m.seen:
		hint = i18n.T("[n] no · ↓ read it all to approve", "[n] no · ↓ lee todo para aprobar")
	case r.Approval() != "":
		hint = i18n.T("[y] yes, always  [o] once  [n] no", "[s] sí, siempre  [u] una vez  [n] no")
	default:
		hint = i18n.T("[y] yes  [n] no", "[s] sí  [n] no")
	}
	return title, hint
}

func (m *model) status() string {
	switch {
	case m.leaving:
		return i18n.T("Ctrl+C again to exit", "Ctrl+C otra vez para salir")
	case m.stopping:
		return i18n.T("Interrupting…", "Interrumpiendo…")
	case m.busy():
		return i18n.T("Working… · Esc interrupts", "Trabajando… · Esc interrumpe")
	}
	return ""
}
