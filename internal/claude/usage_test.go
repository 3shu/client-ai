package claude

import (
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/storage"
)

func TestReadUsage(t *testing.T) {
	const (
		user  = `{"type":"user","message":{"role":"user","content":"x"}}` + "\n"
		first = `{"type":"assistant","message":{"id":"m1","model":"claude-haiku-5-5","usage":{"input_tokens":100,"cache_creation_input_tokens":5,"cache_read_input_tokens":10,"output_tokens":1}}}` + "\n"
		again = `{"type":"assistant","message":{"id":"m1","model":"claude-haiku-5-5","usage":{"input_tokens":100,"cache_creation_input_tokens":5,"cache_read_input_tokens":10,"output_tokens":20}}}` + "\n"
		other = `{"type":"assistant","message":{"id":"m2","model":"claude-sonnet-5-6","usage":{"input_tokens":200,"output_tokens":30}}}` + "\n"
		fake  = `{"type":"assistant","message":{"id":"x","model":"<synthetic>","usage":{"input_tokens":0,"output_tokens":0}}}` + "\n"
	)
	tests := []struct {
		name, text string
		want       *storage.Usage
		model      string
	}{
		{"complete", user + first + `{"type":"api-request"}` + "\n" + other, &storage.Usage{Input: 315, Output: 50 - 19}, "claude-sonnet-5-6"},
		{"one response in several lines", first + again, &storage.Usage{Input: 115, Output: 20}, "claude-haiku-5-5"},
		{"messages of Claude Code itself", first + fake, &storage.Usage{Input: 115, Output: 1}, "claude-haiku-5-5"},
		{"without a last line break", strings.TrimSpace(first), &storage.Usage{Input: 115, Output: 1}, "claude-haiku-5-5"},
		{"cut", first + other[:60], nil, ""},
		{"empty", "", nil, ""},
		{"no answers", user, nil, ""},
		{"another format", `{"kind":"reply","tokens":4}` + "\n", nil, ""},
		{"an answer without usage", first + `{"type":"assistant","message":{"id":"m3","model":"m"}}` + "\n", nil, ""},
		{"negative", `{"type":"assistant","message":{"id":"m1","model":"m","usage":{"input_tokens":-1,"output_tokens":1}}}`, nil, ""},
		{"renamed fields", `{"type":"assistant","message":{"id":"m1","model":"m","usage":{"in":1,"out":1}}}`, nil, ""},
		{"not text", "\x00\x01", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, model, err := ReadUsage(strings.NewReader(tt.text))
			if (err != nil) != (tt.want == nil) || model != tt.model {
				t.Fatalf("model = %q, err = %v", model, err)
			}
			if tt.want != nil && *u != *tt.want {
				t.Errorf("usage = %+v, want %+v", *u, *tt.want)
			}
			if tt.want == nil && u != nil {
				t.Errorf("a partial count: %+v", *u)
			}
		})
	}
}
