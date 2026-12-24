package review

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/orchestrator"
	"github.com/3shu/client-ai/internal/workflow"
)

func TestNeeded(t *testing.T) {
	for _, tt := range []struct {
		profile orchestrator.Profile
		minimum string
		want    Level
	}{
		{orchestrator.Low, "low", None},
		{orchestrator.Unknown, "low", One},
		{orchestrator.Medium, "low", One},
		{orchestrator.High, "low", Both},
		{orchestrator.Critical, "low", Both},
		{orchestrator.Low, "medium", One},
		{orchestrator.High, "medium", Both},
		{orchestrator.Low, "high", Both},
		{orchestrator.Low, "", Both}, // unknown values never ask for less
	} {
		if got := Needed(tt.profile, tt.minimum); got != tt.want {
			t.Errorf("%s with %q = %d, want %d", tt.profile, tt.minimum, got, tt.want)
		}
	}
	if len(None.Roles()) != 0 || len(One.Roles()) != 1 || len(Both.Roles()) != 2 {
		t.Error("roles")
	}
}

func TestParse(t *testing.T) {
	earlier := []Finding{{Role: "reviewer", Severity: High, File: "a.go", Text: "old"}, {Role: "reviewer", Severity: Low, File: "b.go", Text: "minor"}}
	const ok = `{"severity":"low","file":"a.go","line":3,"text":"t","case":""}`
	for _, tt := range []struct {
		name, in string
		earlier  []Finding
		want     int // -1 is an error
		blocks   bool
	}{
		{"clean", `{"findings":[],"earlier":[]}`, nil, 0, false},
		{"low", `{"findings":[` + ok + `],"earlier":[]}`, nil, 1, false},
		{"medium", `{"findings":[` + strings.Replace(ok, "low", "medium", 1) + `],"earlier":[]}`, nil, 1, true},
		{"resolved", `{"findings":[],"earlier":[{"number":1,"resolved":true},{"number":2,"resolved":true}]}`, earlier, 0, false},
		{"not resolved", `{"findings":[],"earlier":[{"number":1,"resolved":false},{"number":2,"resolved":true}]}`, earlier, 1, true},
		{"an earlier one is forgotten", `{"findings":[],"earlier":[{"number":1,"resolved":true}]}`, earlier, -1, false},
		{"twice the same", `{"findings":[],"earlier":[{"number":1,"resolved":true},{"number":1,"resolved":true}]}`, earlier, -1, false},
		{"not judged", `{"findings":[],"earlier":[{"number":1},{"number":2,"resolved":true}]}`, earlier, -1, false},
		{"unknown number", `{"findings":[],"earlier":[{"number":1,"resolved":true}]}`, nil, -1, false},
		{"empty", ``, nil, -1, false},
		{"null", `null`, nil, -1, false},
		{"no findings", `{}`, nil, -1, false},
		{"unknown severity", `{"findings":[` + strings.Replace(ok, "low", "none", 1) + `],"earlier":[]}`, nil, -1, false},
		{"no text", `{"findings":[` + strings.Replace(ok, `"t"`, `" "`, 1) + `],"earlier":[]}`, nil, -1, false},
		{"unknown field", `{"findings":[],"earlier":[],"verdict":"approved"}`, nil, -1, false},
		{"trailing", `{"findings":[],"earlier":[]} {}`, nil, -1, false},
	} {
		got, err := Parse([]byte(tt.in), "reviewer", tt.earlier)
		if (err != nil) != (tt.want < 0) || err == nil && len(got) != tt.want || Blocks(got) != tt.blocks {
			t.Errorf("%s: %+v, %v", tt.name, got, err)
		}
	}
	got, err := Parse([]byte(`{"findings":[{"severity":"high","file":"a.go","line":1,"text":"key sk-ant-`+strings.Repeat("a", 30)+`\u001b[2J","case":"c"}],"earlier":[]}`), "reviewer", nil)
	if err != nil || strings.Contains(got[0].Text, "sk-ant") || strings.Contains(got[0].Text, "\x1b") || got[0].Role != "reviewer" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestRequest(t *testing.T) {
	if !json.Valid([]byte(Schema)) {
		t.Error("the schema is not JSON")
	}
	c := workflow.Change{Diff: "THEDIFF", Secret: []string{".env"}, TooLarge: []string{"big.go"}}
	got := Request("security_reviewer", "THETASK", "work/x.md", "Answer in Spanish.", c, []Finding{{Severity: High, File: "a.go", Line: 2, Text: "OLD"}})
	for _, want := range []string{"cryptography", "THETASK", "THEDIFF", `".env"`, `"big.go"`, "work/x.md", "Answer in Spanish.", "1. [high] a.go:2 OLD"} {
		if !strings.Contains(got, want) {
			t.Errorf("it lacks %q", want)
		}
	}
}
