package shell

import (
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"

	"github.com/3shu/client-ai/internal/claude"
	"github.com/3shu/client-ai/internal/i18n"
)

type kind int

const (
	said kind = iota // by Claude
	person
	tool
	note // of client-ai
	problem
)

type state int

const (
	running state = iota
	done
	failed
)

// entry is a part of the conversation.
type entry struct {
	kind  kind
	text  string
	lines []string // rendered; nil if something changed

	// Of a tool.
	id     string
	inner  bool // used by a subagent
	state  state
	detail string // why it failed
}

func (e *entry) render(columns int) []string {
	if e.kind == tool {
		return []string{e.renderTool(columns)}
	}
	first, style := "", lipgloss.NewStyle()
	switch e.kind {
	case person:
		first, style = "> ", bold
	case note:
		first, style = "· ", dim
	case problem:
		first, style = "! ", failure
	}
	rest := strings.Repeat(" ", len([]rune(first)))
	lines := strings.Split(lipgloss.Wrap(clean(e.text), columns-len(rest), ""), "\n")
	for i, l := range lines {
		if i > 0 {
			first = rest
		}
		lines[i] = style.Render(first + l)
	}
	return append(lines, "")
}

func (e *entry) renderTool(columns int) string {
	text := "● "
	if e.inner {
		text = "  ↳ "
	}
	text += oneLine(e.text)
	switch e.state {
	case done:
		return cut(text, columns-2) + " ✓"
	case failed:
		text = cut(text, columns-2) + " ✗"
		return failure.Render(cut(text+" "+oneLine(e.detail), columns))
	}
	return cut(text, columns)
}

func isAgent(tool string) bool { return tool == "Agent" || tool == "Task" }

// toolLabel says in one line what a tool does. It is not what a permission
// shows, which is everything.
func toolLabel(tool string, input json.RawMessage) string {
	var fields map[string]any
	_ = json.Unmarshal(input, &fields)
	field := func(names ...string) string {
		for _, n := range names {
			if s, _ := fields[n].(string); s != "" {
				return s
			}
		}
		return ""
	}
	base := func(p string) string { return path.Base(strings.ReplaceAll(p, `\`, "/")) }
	switch file := field("file_path", "notebook_path"); {
	case tool == "Bash" && field("command") != "":
		return field("command")
	case tool == "Read" && file != "":
		return i18n.T("Reading ", "Leyendo ") + base(file)
	case file != "":
		return i18n.T("Editing ", "Editando ") + base(file)
	case isAgent(tool):
		return i18n.T("Subagent: ", "Subagente: ") + field("description", "subagent_type")
	}
	return strings.TrimSpace(tool + " " + field("pattern", "query", "url", "path", "description", "skill"))
}

// requestText is all that a request asks for, or the question q.
func requestText(r *claude.Request, q *claude.Question) string {
	var b strings.Builder
	if q != nil {
		if q.Header != "" {
			b.WriteString(Reveal(q.Header) + "\n")
		}
		b.WriteString(Reveal(q.Text) + "\n")
		for i, o := range q.Options {
			b.WriteString("\n" + strconv.Itoa(i+1) + ". " + Reveal(o.Label))
			if o.Description != "" {
				b.WriteString("\n   " + Reveal(o.Description))
			}
		}
		if q.Multi {
			b.WriteString("\n\n" + i18n.T("Several are possible: 1,3", "Pueden ser varias: 1,3"))
		}
		return b.String()
	}
	b.WriteString(Reveal(r.Tool))
	var fields map[string]json.RawMessage
	if json.Unmarshal(r.Input, &fields) != nil {
		return b.String() + "\n" + Reveal(string(r.Input))
	}
	names := slices.Sorted(maps.Keys(fields))
	if i := slices.Index(names, "command"); i > 0 { // the most important, first
		names = slices.Insert(slices.Delete(names, i, i+1), 0, "command")
	}
	for _, name := range names {
		var s string
		if json.Unmarshal(fields[name], &s) != nil {
			s = string(fields[name])
		}
		// Indented, so that a value cannot pass as another field.
		b.WriteString("\n" + Reveal(name) + ": " + strings.ReplaceAll(Reveal(s), "\n", "\n  "))
	}
	return b.String()
}

// answerOf turns the numbers of the options into their labels. Anything else is
// the answer as it is.
func answerOf(q claude.Question, text string) string {
	for _, o := range q.Options {
		if o.Label == text {
			return text
		}
	}
	numbers := []string{text}
	if q.Multi {
		numbers = strings.FieldsFunc(text, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	}
	var labels []string
	for _, n := range numbers {
		i, err := strconv.Atoi(n)
		if err != nil || i < 1 || i > len(q.Options) {
			return text
		}
		if label := q.Options[i-1].Label; !slices.Contains(labels, label) {
			labels = append(labels, label)
		}
	}
	return strings.Join(labels, ", ")
}

// clean removes what could change the terminal or the order of the text.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', unicode.IsPrint(r), r == '\u200d': // the last joins emojis
			return r
		case r != '\r' && unicode.IsSpace(r):
			return ' '
		}
		return -1
	}, strings.ReplaceAll(s, "\t", "    "))
}

// Reveal shows as an escape what clean removes, to approve only what is seen.
func Reveal(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || unicode.IsPrint(r) {
			b.WriteRune(r)
		} else {
			b.WriteString(strings.Trim(strconv.QuoteRune(r), "'"))
		}
	}
	return b.String()
}

func oneLine(s string) string { return strings.Join(strings.Fields(clean(s)), " ") }

func width(s string) int { return lipgloss.Width(s) }

// cut leaves the text that fits in a line, without styles.
func cut(s string, columns int) string {
	if width(s) <= columns {
		return s
	}
	out := hardwrap(s, max(columns-1, 1))[0]
	if columns > 1 {
		out += "…"
	}
	return out
}

// hardwrap breaks the lines at the last column and keeps every space, unlike
// lipgloss.Wrap.
func hardwrap(s string, columns int) []string {
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		start, used := 0, 0
		for i, r := range line {
			w := width(string(r))
			if used+w > columns && i > start {
				out = append(out, line[start:i])
				start, used = i, 0
			}
			used += w
		}
		out = append(out, line[start:])
	}
	return out
}
