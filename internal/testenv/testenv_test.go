package testenv

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) { Main(m) }

func TestEnvironmentIsIsolated(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if home != Home() {
		t.Errorf("os.UserHomeDir() = %s, want %s", home, Home())
	}
	AssertIsolated(t, home, BinDir(), FakeClaude(), t.TempDir())
	if v, ok := os.LookupEnv("CLAUDE_CONFIG_DIR"); ok {
		t.Errorf("CLAUDE_CONFIG_DIR is set to %q", v)
	}
	got, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ = canonical(got); got != FakeClaude() {
		t.Errorf("claude resolves to %s, want %s", got, FakeClaude())
	}
}

func TestCheckIsolatedRejectsRealHome(t *testing.T) {
	for _, p := range []string{state.realHome, filepath.Join(state.realHome, ".claude")} {
		if err := CheckIsolated(p); err == nil {
			t.Errorf("CheckIsolated(%s) = nil, want error", p)
		}
	}
}

func TestWithin(t *testing.T) {
	sep := string(filepath.Separator)
	dir := sep + filepath.Join("a", "b")
	tests := []struct {
		path string
		want bool
	}{
		{dir, true},
		{filepath.Join(dir, "c"), true},
		{sep + filepath.Join("a", "bc"), false},
		{sep + "a", false},
		{filepath.Join(dir, "..b"), true},
	}
	for _, tt := range tests {
		if got := within(tt.path, dir); got != tt.want {
			t.Errorf("within(%s, %s) = %v, want %v", tt.path, dir, got, tt.want)
		}
	}
}

type authStatus struct {
	LoggedIn        bool   `json:"loggedIn"`
	ConfigDirectory string `json:"configDirectory"`
}

func runFake(t *testing.T, env []string, args ...string) (authStatus, int) {
	t.Helper()
	cmd := exec.Command(FakeClaude(), args...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.Output()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	var st authStatus
	if code == 0 {
		if err := json.Unmarshal(out, &st); err != nil {
			t.Fatalf("decode %q: %v", out, err)
		}
	}
	return st, code
}

func TestFakeClaudeAuthStatus(t *testing.T) {
	custom := filepath.Join(Home(), "work-config")
	tests := []struct {
		name     string
		env      []string
		want     authStatus
		wantCode int
		wantSet  bool
	}{
		{name: "default dir", want: authStatus{true, filepath.Join(Home(), ".claude")}},
		{name: "config dir from env", env: []string{"CLAUDE_CONFIG_DIR=" + custom}, want: authStatus{true, custom}, wantSet: true},
		{name: "logged out", env: []string{"FAKE_CLAUDE_LOGGED_IN=false"}, want: authStatus{false, filepath.Join(Home(), ".claude")}},
		{name: "reported dir differs", env: []string{"FAKE_CLAUDE_CONFIG_DIRECTORY=/elsewhere"}, want: authStatus{true, "/elsewhere"}},
		{name: "fails", env: []string{"FAKE_CLAUDE_EXIT=1"}, wantCode: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ResetInvocations(t)
			got, code := runFake(t, tt.env, "auth", "status")
			if code != tt.wantCode {
				t.Fatalf("exit code = %d, want %d", code, tt.wantCode)
			}
			if code == 0 && got != tt.want {
				t.Errorf("auth status = %+v, want %+v", got, tt.want)
			}
			inv := Invocations(t)
			if len(inv) != 1 {
				t.Fatalf("recorded %d invocations, want 1", len(inv))
			}
			if inv[0].ClaudeConfigDirSet != tt.wantSet {
				t.Errorf("CLAUDE_CONFIG_DIR set = %v, want %v", inv[0].ClaudeConfigDirSet, tt.wantSet)
			}
			if len(inv[0].Args) != 2 || inv[0].Args[0] != "auth" || inv[0].Args[1] != "status" {
				t.Errorf("recorded args = %q", inv[0].Args)
			}
		})
	}
}

func TestFakeClaudeRejectsUnknownArgs(t *testing.T) {
	if _, code := runFake(t, nil, "--dangerously-skip-permissions"); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
}
