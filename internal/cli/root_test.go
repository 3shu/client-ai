package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestRoot(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{name: "help", args: []string{"--help"}, wantCode: 0, wantOut: "client-ai prepares, limits and records"},
		{name: "no args shows help", args: nil, wantCode: 0, wantOut: "Usage:"},
		{name: "version", args: []string{"--version"}, wantCode: 0, wantOut: "client-ai version "},
		{name: "unknown command", args: []string{"nope"}, wantCode: 1, wantErr: "unknown command"},
		{name: "unknown flag", args: []string{"--nope"}, wantCode: 1, wantErr: "unknown flag"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(Deps{Out: &out, Err: &errOut}, tt.args)
			if code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d (stderr: %q)", code, tt.wantCode, errOut.String())
			}
			if !strings.Contains(out.String(), tt.wantOut) {
				t.Errorf("stdout = %q, want it to contain %q", out.String(), tt.wantOut)
			}
			if !strings.Contains(errOut.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", errOut.String(), tt.wantErr)
			}
		})
	}
}

func TestVersionDefault(t *testing.T) {
	if got := Version(); got == "" {
		t.Fatal("Version() is empty")
	}
}
