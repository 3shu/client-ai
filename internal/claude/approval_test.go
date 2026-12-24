package claude

import (
	"encoding/json"
	"testing"
)

func TestApproval(t *testing.T) {
	of := func(tool, input string) string {
		return (&Request{Tool: tool, Input: json.RawMessage(input)}).Approval()
	}
	base := of("Bash", `{"command":"go test ./...","description":"Run the tests","timeout":1000}`)
	if ApprovedCommand(base) != "go test ./..." {
		t.Fatalf("approval = %q", base)
	}
	if of("Bash", `{"description":"Tests","command":"go test ./..."}`) != base {
		t.Error("the description makes it another command")
	}
	for _, x := range [][2]string{
		{"PowerShell", `{"command":"go test ./..."}`},
		{"Bash", `{"command":"go test ./... "}`},
		{"Bash", `{"command":"go test ./...; rm -rf x"}`},
		{"Bash", `{"command":"go test ./...","dangerouslyDisableSandbox":true}`},
	} {
		if got := of(x[0], x[1]); got == base || got == "" {
			t.Errorf("%v: %q", x, got)
		}
	}
	for _, x := range [][2]string{
		{"Write", `{"file_path":"a","command":"x"}`},
		{"Bash", `{"command":""}`},
		{"Bash", `null`},
		{"Bash", `{"command":"API_KEY=abcdef123456 ./deploy"}`},
	} {
		if got := of(x[0], x[1]); got != "" {
			t.Errorf("%v is remembered: %q", x, got)
		}
	}
}
