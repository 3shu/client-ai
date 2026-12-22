package memory

import (
	"slices"
	"strings"
	"testing"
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
