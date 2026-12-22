package claude

import (
	"strings"
	"testing"
)

func TestCheckTool(t *testing.T) {
	l := Limits{Hosts: []string{"example.com", "*.example.org"}, Models: []string{"haiku", "sonnet"}}
	strict := l
	strict.ExplicitModel = true
	tests := []struct {
		name  string
		l     Limits
		input string
		want  string // "ok", "deny" or "error"
	}{
		{"allowed host", l, `{"tool_name":"WebFetch","tool_input":{"url":"https://EXAMPLE.com:8443/x"}}`, "ok"},
		{"subdomain", l, `{"tool_name":"WebFetch","tool_input":{"url":"https://a.example.org/x"}}`, "ok"},
		{"domain of a wildcard", l, `{"tool_name":"WebFetch","tool_input":{"url":"https://example.org"}}`, "deny"},
		{"other host", l, `{"tool_name":"WebFetch","tool_input":{"url":"https://example.com.evil.net"}}`, "deny"},
		{"user in the url", l, `{"tool_name":"WebFetch","tool_input":{"url":"https://example.com@evil.net/"}}`, "deny"},
		{"no hosts", Limits{}, `{"tool_name":"WebFetch","tool_input":{"url":"https://example.com"}}`, "deny"},
		{"no url", l, `{"tool_name":"WebFetch","tool_input":{}}`, "error"},
		{"allowed model", l, `{"tool_name":"Agent","tool_input":{"model":"haiku"}}`, "ok"},
		{"full id", l, `{"tool_name":"Agent","tool_input":{"model":"claude-opus-5-6"}}`, "deny"},
		{"other model", l, `{"tool_name":"Task","tool_input":{"model":"opus"}}`, "deny"},
		{"no model", l, `{"tool_name":"Agent","tool_input":{}}`, "ok"},
		{"no model, explicit", strict, `{"tool_name":"Agent","tool_input":{}}`, "deny"},
		{"explicit", strict, `{"tool_name":"Agent","tool_input":{"model":"sonnet"}}`, "ok"},
		{"broken", l, `{"tool_name":`, "error"},
		{"empty", l, ``, "error"},
		{"no input", l, `{"tool_name":"Agent"}`, "error"},
		{"wrong type", l, `{"tool_name":"Agent","tool_input":{"model":["opus"]}}`, "error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { checkDecision(t, tt.want)(tt.l.CheckTool([]byte(tt.input))) })
	}
}

func TestCheckModelSwitch(t *testing.T) {
	sonnet, opus := Limits{Models: []string{"haiku", "sonnet"}}, Limits{Models: []string{"opus"}}
	tests := []struct {
		name  string
		l     Limits
		input string
		want  string
	}{
		{"allowed", sonnet, `{"to_model":"claude-sonnet-5-6","requested_model":"sonnet"}`, "ok"},
		{"not allowed", sonnet, `{"to_model":"claude-opus-5-6","requested_model":"opus"}`, "deny"},
		{"default", sonnet, `{"to_model":"claude-opus-5-6","requested_model":null}`, "deny"},
		{"unknown family", sonnet, `{"to_model":"claude-fable-5-2"}`, "deny"},
		{"opusplan without opus", sonnet, `{"to_model":"claude-sonnet-5-6","requested_model":"opusplan"}`, "deny"},
		{"opusplan without sonnet", opus, `{"to_model":"claude-opus-5-6","requested_model":"opusplan"}`, "deny"},
		{"no model", sonnet, `{}`, "error"},
		{"broken", sonnet, `x`, "error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { checkDecision(t, tt.want)(tt.l.CheckModelSwitch([]byte(tt.input))) })
	}
}

func checkDecision(t *testing.T, want string) func(string, error) {
	return func(reason string, err error) {
		t.Helper()
		got := "ok"
		if err != nil {
			got = "error"
		} else if reason != "" {
			got = "deny"
		}
		if got != want {
			t.Errorf("%s (%s, %v), want %s", got, reason, err, want)
		}
	}
}

func TestVersion(t *testing.T) {
	for out, older := range map[string]bool{"2.1.354 (Claude Code)": false, "2.1.353": true, "2.0.999": true, "2.2.0": false, "10.0.0\n": false} {
		if v, err := ParseVersion(out); err != nil || v.Less(MinVersion) != older {
			t.Errorf("%q: %v, %v", out, v, err)
		}
	}
	if _, err := ParseVersion("Claude Code"); err == nil || !strings.Contains(err.Error(), "Claude Code") {
		t.Errorf("err = %v", err)
	}
}
