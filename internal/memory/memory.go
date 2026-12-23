// Package memory recognizes the memories Claude proposes and prepares the
// search of the confirmed ones. It only works on text; internal/storage keeps
// them and internal/cli delivers them.
package memory

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/security"
	"github.com/3shu/client-ai/internal/session"
)

const (
	MaxText      = 500 // bytes of one memory
	maxProposals = 5   // in one answer
	// ponytail: the words after these are not searched; a pasted log would
	// make a huge query.
	maxWords = 64
)

// Kind is what a memory is about. Its value is what the database holds, which
// does not depend on the language.
type Kind string

const (
	Rule         Kind = "regla"
	Decision     Kind = "decision"
	Architecture Kind = "arquitectura"
)

// Kinds are the valid ones.
var Kinds = []Kind{Rule, Decision, Architecture}

var english = map[Kind]string{Rule: "rule", Decision: "decision", Architecture: "architecture"}

// String is the name for the user.
func (k Kind) String() string {
	es := string(k)
	if k == Decision {
		es = "decisión"
	}
	return i18n.T(english[k], es)
}

// ParseKind accepts a kind in both languages, with or without its accent.
func ParseKind(s string) (Kind, bool) {
	name := fold(strings.TrimSpace(s))
	for _, k := range Kinds {
		if name == string(k) || name == english[k] {
			return k, true
		}
	}
	return "", false
}

// Proposal is a memory that has not been stored yet.
type Proposal struct {
	Kind     Kind
	Text     string
	Replaces int64 // id of the one it replaces, or 0
}

// State of a stored memory. Only the confirmed ones reach a session.
type State string

const (
	Candidate State = "candidate"
	Confirmed State = "confirmed"
	Rejected  State = "rejected"
	Replaced  State = "replaced"
)

// Entry is a stored memory. Replaces and ReplacedText are empty unless the
// other one is still confirmed.
type Entry struct {
	ID int64
	Proposal
	ReplacedText string
	State        State
	ByClaude     bool
	At           time.Time
}

// Date is the day it was proposed or added.
func (e Entry) Date() string { return e.At.Local().Format(time.DateOnly) }

// Line is how a session receives it: Claude reads the kind in English.
func (e Entry) Line() string {
	return fmt.Sprintf("- #%d %s (%s): %s\n", e.ID, english[e.Kind], e.Date(), e.Text)
}

// Instructions tell Claude how to propose a memory.
const Instructions = `
Memory: if you learn something that would help in another session and that cannot be deduced from the code, Git or CLAUDE.md, propose it in your final answer, on a line of its own and without formatting:
Memory (type): text in a single sentence, with its reason, in the language of the conversation.
The type is rule (how to work here), decision (what was chosen and why) or architecture (how something that was hard to find out works). To replace a memory: Memory (decision, replaces 7): text. Do not propose secrets or the progress of the task; most of the time none is needed. A person decides which ones are kept.
`

var (
	proposal = regexp.MustCompile(`(?i)^ {0,3}(?:memory|memoria) \(([^(),:]+)(?:,\s*(?:replaces|reemplaza)\s+#?(\d+)\s*)?\):(.*)$`)
	fence    = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
)

// Parse returns the memories proposed in an answer, how many were discarded
// for containing a secret, and the answer without any of them: the summary of
// the session must not deliver what nobody has approved.
func Parse(message string) (out []Proposal, secrets int, rest string) {
	var b strings.Builder
	open := "" // the fence of the current code block
	for raw := range strings.Lines(message) {
		line := strings.TrimRight(raw, "\r\n")
		if m := fence.FindStringSubmatch(line); m != nil {
			if open == "" {
				open = m[1]
			} else if strings.HasPrefix(m[1], open) && strings.TrimSpace(m[2]) == "" {
				open = ""
			}
			b.WriteString(raw)
			continue
		}
		m := proposal.FindStringSubmatch(line)
		var kind Kind
		ok := false
		if open == "" && m != nil {
			kind, ok = ParseKind(m[1])
		}
		if !ok {
			b.WriteString(raw)
			continue
		}
		text := Clean(m[3])
		if text == "" {
			continue
		}
		p := Proposal{Kind: kind}
		if m[2] != "" {
			var err error
			if p.Replaces, err = strconv.ParseInt(m[2], 10, 64); err != nil {
				continue
			}
		}
		// Before cutting: half a secret is unrecognizable.
		if HasSecret(text) {
			secrets++
			continue
		}
		p.Text = session.Truncate(text, MaxText)
		if len(out) < maxProposals {
			out = append(out, p)
		}
	}
	return out, secrets, b.String()
}

// HasSecret reports whether a text holds a known credential.
func HasSecret(text string) bool { return security.Redact(text) != text }

// Clean leaves a text in one line and without invisible characters: they
// could hide from the person who approves it what Claude would read.
func Clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, " "))
	return strings.Join(strings.Fields(s), " ")
}

// Key is the same for two texts that differ only in case, accents, spaces or
// the final period.
func Key(text string) string {
	return strings.TrimRight(fold(Clean(text)), ". ")
}

var accents = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u")

func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) { // an accent written as its own character
			return -1
		}
		return r
	}, accents.Replace(strings.ToLower(s)))
}

// common words say nothing about the topic. Those under three letters are
// discarded anyway.
var common = strings.Fields(`
	algo algun alguna ante aqui asi aun bien cada como con contra cual cuales cuando dame de del desde donde dos
	ella ellas ellos entre era eres esa esas ese eso esos esta estan estas este esto estos fue haber hace hacer hacia hay haz
	las les los mas mis muy nada nos otra otras otro otros para pero poco por porque puede puedes pues que quien quiero
	sea segun ser sera sin sobre solo son sus tal tambien tan tanto tiene tienen todo toda todas todos una unas uno unos
	usa usar vez vamos ver voy
	and are but can for from has have how into its not now that the then there this was what when where which will with you your`)

// Query turns a text into an FTS5 expression that matches any of its words,
// also in singular or plural. It is "" if no word is worth searching. The
// words hold only letters and digits and go in quotes, so no operator of FTS5
// can get through.
func Query(text string) string {
	words := strings.FieldsFunc(fold(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var terms []string
	seen := map[string]bool{}
	for _, w := range words {
		if len([]rune(w)) < 3 || seen[w] || slices.Contains(common, w) {
			continue
		}
		if len(seen) == maxWords {
			break
		}
		seen[w] = true
		forms := []string{w, w + "s", w + "es"}
		if one, ok := strings.CutSuffix(w, "s"); ok && len(one) >= 3 {
			forms = append(forms, one)
			if one, ok = strings.CutSuffix(one, "e"); ok && len(one) >= 3 {
				forms = append(forms, one)
			}
		}
		for _, f := range forms {
			terms = append(terms, `"`+f+`"`)
		}
	}
	return strings.Join(terms, " OR ")
}
