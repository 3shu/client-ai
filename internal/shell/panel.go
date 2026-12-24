package shell

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/i18n"
)

const (
	panelWidth = 32
	// panelFrom is the narrowest terminal with a panel: the conversation keeps
	// 60 columns.
	panelFrom = 60 + panelWidth
)

// Row is a line of the panel, in the language of the person.
type Row struct{ Label, Value string }

// columns are the ones of the conversation.
func (m *model) columns() int {
	if m.width >= panelFrom {
		return m.width - panelWidth
	}
	return m.width
}

type statusMsg []Row

// refresh reads the status, one at a time. What changes while it is being read
// is read afterwards.
func (m *model) refresh() tea.Cmd {
	if m.refreshing {
		m.stale = true
		return nil
	}
	m.refreshing, m.stale = true, false
	return func() tea.Msg { return statusMsg(m.Status()) }
}

// usage takes what an event says of the model, the context and the cost.
func (m *model) usage(e claude.Event) {
	if e.Model != "" {
		m.Model = strings.TrimPrefix(e.Model, "claude-")
	}
	if e.Kind != claude.EventResult {
		return
	}
	if e.Tokens > 0 {
		m.tokens, m.window = e.Tokens, e.Window
	}
	// The cost is a running total. If it goes down, the process that resumed
	// the conversation started from zero; a turn that fails may bring none.
	if e.Cost > 0 {
		if e.Cost < m.cost {
			m.earlier += m.cost
		}
		m.cost = e.Cost
	}
}

func (m *model) panel() string {
	rows := append(slices.Clone(m.rows), Row{i18n.T("Model", "Modelo"), m.Model})
	if m.window > 0 {
		percent := min(m.tokens*100/m.window, 100)
		full := (percent + 10) / 20
		rows = append(rows, Row{i18n.T("Context", "Contexto"),
			strings.Repeat("▰", full) + strings.Repeat("▱", 5-full) + fmt.Sprintf(i18n.T(" %d%%", " %d %%"), percent)})
	}
	if m.cost > 0 {
		rows = append(rows, Row{i18n.T("Cost", "Costo"), fmt.Sprintf(i18n.T("~$%.2f (estimate)", "~$%.2f (estimado)"), m.earlier+m.cost)})
	}
	label := 0
	for _, r := range rows {
		label = max(label, width(r.Label)+1)
	}
	lines := []string{bold.Render(i18n.T("Status", "Estado"))}
	for _, r := range rows {
		name := r.Label
		for _, part := range hardwrap(oneLine(r.Value), panelWidth-2-label) {
			lines = append(lines, dim.Render(name+strings.Repeat(" ", label-width(name)))+part)
			name = ""
		}
	}
	return frame.Width(panelWidth).Render(strings.Join(lines[:min(len(lines), m.height-2)], "\n"))
}
