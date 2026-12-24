package claude

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/3shu/client-ai/internal/security"
)

// approval is a command as it is remembered.
type approval struct {
	Tool  string         `json:"tool"`
	Input map[string]any `json:"input"`
}

// Approval identifies the command a request asks to run, to remember it. Any
// difference in what runs makes it another one. It is "" if it cannot be
// remembered: it is not a command, or it seems to contain a secret.
func (r *Request) Approval() string {
	if !slices.Contains(shellTools, r.Tool) {
		return ""
	}
	a := approval{Tool: r.Tool}
	dec := json.NewDecoder(bytes.NewReader(r.Input))
	dec.UseNumber()
	if dec.Decode(&a.Input) != nil {
		return ""
	}
	if c, _ := a.Input["command"].(string); c == "" || security.Redact(c) != c {
		return ""
	}
	// Claude words these differently each time, and they do not change what runs.
	delete(a.Input, "description")
	delete(a.Input, "timeout")
	data, err := json.Marshal(a)
	if err != nil || security.Redact(string(data)) != string(data) {
		return ""
	}
	return string(data)
}

// ApprovedCommand is the text of a remembered command.
func ApprovedCommand(s string) string {
	var a approval
	_ = json.Unmarshal([]byte(s), &a)
	c, _ := a.Input["command"].(string)
	return c
}
