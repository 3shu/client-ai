package memory

import (
	"slices"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/i18n"
)

func TestParse(t *testing.T) {
	long := strings.Repeat("á", MaxText)
	secret := "ghp_" + strings.Repeat("a1", 20)
	tests := []struct {
		name, message string
		want          []Proposal
		secrets       int
	}{
		{"each type", "Hecho.\n\nMemoria (regla): uno.\nMemoria (decisión): dos.\nMemoria (Arquitectura): tres.\n",
			[]Proposal{{Rule, "uno.", 0}, {Decision, "dos.", 0}, {Architecture, "tres.", 0}}, 0},
		{"without accent, CRLF and spaces", "  memoria (decision):   a \t b  \r\nfin", []Proposal{{Decision, "a b", 0}}, 0},
		{"decomposed accent", "Memoria (decisio\u0301n): x", []Proposal{{Decision, "x", 0}}, 0},
		{"replaces", "Memoria (decisión, reemplaza 7): x\nMemoria (regla, reemplaza #8): y", []Proposal{{Decision, "x", 7}, {Rule, "y", 8}}, 0},
		{"English", "Memory (rule): one.\nmemory (decision, replaces 7): two.\nMemory (Architecture, replaces #8): three.",
			[]Proposal{{Rule, "one.", 0}, {Decision, "two.", 7}, {Architecture, "three.", 8}}, 0},
		{"both languages", "Memoria (rule): a\nMemory (regla, reemplaza 7): b", []Proposal{{Rule, "a", 0}, {Rule, "b", 7}}, 0},
		{"not a proposal in English", "The Memory (rule): x\nMemory (other): x\nMemory: x\nMemory (rule, deletes 7): x", nil, 0},
		{"not a proposal", "La Memoria (regla): x\nMemoria (otra): x\nMemoria: x\nMemoria (regla):  \nMemoria (regla, borra 7): x", nil, 0},
		{"number too large", "Memoria (regla, reemplaza 99999999999999999999): x", nil, 0},
		{"code blocks", "```\nMemoria (regla): a\n```\nMemoria (regla): b\n~~~~md\n~~~\n```\nMemoria (regla): c\n~~~~\nMemoria (regla): d\n    Memoria (regla): e\n```go\nMemoria (regla): f",
			[]Proposal{{Rule, "b", 0}, {Rule, "d", 0}}, 0},
		{"too many", strings.Repeat("Memoria (regla): x\n", maxProposals+1), slices.Repeat([]Proposal{{Rule, "x", 0}}, maxProposals), 0},
		{"secret", "Memoria (regla): usa " + secret + "\nMemoria (regla): password=hunter22\nMemoria (regla): b", []Proposal{{Rule, "b", 0}}, 2},
		{"secret beyond the cut", "Memoria (regla): " + long + " " + secret, nil, 1},
		{"hidden characters", "Memoria (regla): a\x1b[2Kb\u202ec\u200bd", []Proposal{{Rule, "a [2Kb c d", 0}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, secrets, _ := Parse(tt.message)
			if !slices.Equal(got, tt.want) || secrets != tt.secrets {
				t.Errorf("got %+v, %d", got, secrets)
			}
		})
	}
	got, _, _ := Parse("Memoria (regla): " + long)
	if len(got) != 1 || len(got[0].Text) > MaxText || !strings.HasSuffix(got[0].Text, "á…") {
		t.Errorf("long text = %+v", got)
	}
}

func TestParseRest(t *testing.T) {
	const message = "Hecho.\r\nMemoria (regla): a\nMemoria (otra): b\n```\nMemoria (regla): c\n```\nMemoria (regla): token=abcdef123456\nFin"
	const want = "Hecho.\r\nMemoria (otra): b\n```\nMemoria (regla): c\n```\nFin"
	if _, _, rest := Parse(message); rest != want {
		t.Errorf("rest = %q", rest)
	}
}

func TestKey(t *testing.T) {
	if Key("Las Fechas  van en UTC.") != Key("las féchas van en utc") {
		t.Error("the same text has two keys")
	}
	if Key("usa a < b") == Key("usa a > b") {
		t.Error("two texts share a key")
	}
}

func TestQuery(t *testing.T) {
	tests := []struct {
		text string
		want []string // words the expression must contain
		not  []string
	}{
		{"¿Cómo guardamos las FECHAS?", []string{`"fechas"`, `"fecha"`, `"guardamos"`}, []string{`"las"`, `"como"`}},
		{"el servidor", []string{`"servidor"`, `"servidores"`}, []string{`"el"`}},
		{"servidores", []string{`"servidor"`}, nil},
		{`x" OR text:* NEAR(abc) -uno AND`, []string{`"near"`, `"abc"`, `"text"`}, []string{"*", "NEAR", "-", ":", `"and"`}},
	}
	for _, tt := range tests {
		q := Query(tt.text)
		for _, w := range tt.want {
			if !strings.Contains(q, w) {
				t.Errorf("Query(%q) = %s, lacks %s", tt.text, q, w)
			}
		}
		for _, w := range tt.not {
			if strings.Contains(q, w) {
				t.Errorf("Query(%q) = %s, has %s", tt.text, q, w)
			}
		}
	}
	for _, text := range []string{"", "de la y el", "¿?", "a b"} {
		if q := Query(text); q != "" {
			t.Errorf("Query(%q) = %s", text, q)
		}
	}
	if n := strings.Count(Query(strings.Repeat("palabra ", 10)), `"palabra"`); n != 1 {
		t.Errorf("a repeated word appears %d times", n)
	}
}

// The kind is stored the same in both languages; only its name changes.
func TestKindNames(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	for lang, want := range map[string][]string{i18n.English: {"rule", "decision", "architecture"}, i18n.Spanish: {"regla", "decisión", "arquitectura"}} {
		i18n.Set(lang)
		for i, k := range Kinds {
			if k.String() != want[i] {
				t.Errorf("%s: %s, want %s", lang, k, want[i])
			}
			if got, ok := ParseKind(want[i]); !ok || got != k {
				t.Errorf("ParseKind(%s) = %q, %v", want[i], string(got), ok)
			}
		}
		if l := (Entry{ID: 1, Proposal: Proposal{Kind: Rule, Text: "x"}}).Line(); !strings.Contains(l, "#1 rule (") {
			t.Errorf("%s: Claude reads %s", lang, l)
		}
	}
}
