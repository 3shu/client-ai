package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestInstanceEnv(t *testing.T) {
	base := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/inherited/work", "HOME=/home/me",
		// Any of these would change the account, the server or the model.
		"ANTHROPIC_API_KEY=k", "ANTHROPIC_AUTH_TOKEN=t", "ANTHROPIC_BASE_URL=u", "ANTHROPIC_MODEL=opus",
		"CLAUDE_CODE_OAUTH_TOKEN=t", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDECODE=1",
		"SSH_AUTH_SOCK=/tmp/agent", "GITHUB_TOKEN=t"}
	tests := []struct {
		name string
		inst core.ClaudeInstance
		want []string
	}{
		{"no config_dir drops the inherited value", core.ClaudeInstance{Name: "personal"},
			[]string{"PATH=/bin", "HOME=/home/me"}},
		{"config_dir replaces the inherited value", core.ClaudeInstance{Name: "work", ConfigDir: "/home/me/.claude-work"},
			[]string{"PATH=/bin", "HOME=/home/me", "CLAUDE_CONFIG_DIR=/home/me/.claude-work"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := InstanceEnv(base, tt.inst); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("InstanceEnv = %v, want %v", got, tt.want)
			}
		})
	}
	if base[1] != "CLAUDE_CONFIG_DIR=/inherited/work" {
		t.Fatal("InstanceEnv modified its input")
	}
	if got := HeldCredentials(base); !reflect.DeepEqual(got, []string{"GITHUB_TOKEN", "SSH_AUTH_SOCK"}) {
		t.Errorf("HeldCredentials = %v", got)
	}
}

func TestExecProber(t *testing.T) {
	home := testenv.Home()
	work := filepath.Join(home, ".claude-work")
	tests := []struct {
		name    string
		env     map[string]string
		inst    core.ClaudeInstance
		want    AuthStatus
		wantErr string
		// wantDirSet and wantDir describe the CLAUDE_CONFIG_DIR the fake saw.
		wantDirSet bool
		wantDir    string
	}{
		{name: "personal ignores an inherited CLAUDE_CONFIG_DIR",
			env:  map[string]string{"CLAUDE_CONFIG_DIR": work},
			inst: core.ClaudeInstance{Name: "personal", Executable: testenv.FakeClaude()},
			want: AuthStatus{LoggedIn: true, ConfigDirectory: filepath.Join(home, ".claude")}},
		{name: "work sets its directory",
			inst: core.ClaudeInstance{Name: "work", Executable: testenv.FakeClaude(), ConfigDir: work},
			want: AuthStatus{LoggedIn: true, ConfigDirectory: work}, wantDirSet: true, wantDir: work},
		{name: "session closed",
			env:  map[string]string{"FAKE_CLAUDE_LOGGED_IN": "false"},
			inst: core.ClaudeInstance{Name: "work", Executable: testenv.FakeClaude(), ConfigDir: work},
			want: AuthStatus{LoggedIn: false, ConfigDirectory: work}, wantDirSet: true, wantDir: work},
		{name: "failure",
			env:     map[string]string{"FAKE_CLAUDE_EXIT": "1"},
			inst:    core.ClaudeInstance{Name: "work", Executable: testenv.FakeClaude(), ConfigDir: work},
			wantErr: "auth status falló", wantDirSet: true, wantDir: work},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			testenv.ResetInvocations(t)
			got, err := ExecProber{}.AuthStatus(context.Background(), tt.inst)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
			} else if err != nil || got != tt.want {
				t.Fatalf("AuthStatus = %+v, %v; want %+v", got, err, tt.want)
			}
			inv := testenv.Invocations(t)
			if len(inv) != 1 || !reflect.DeepEqual(inv[0].Args, []string{"auth", "status"}) {
				t.Fatalf("invocations = %+v", inv)
			}
			if inv[0].ClaudeConfigDirSet != tt.wantDirSet || inv[0].ClaudeConfigDir != tt.wantDir {
				t.Fatalf("fake saw CLAUDE_CONFIG_DIR set=%v %q, want set=%v %q",
					inv[0].ClaudeConfigDirSet, inv[0].ClaudeConfigDir, tt.wantDirSet, tt.wantDir)
			}
		})
	}
}

func TestExecProberMissingExecutable(t *testing.T) {
	inst := core.ClaudeInstance{Name: "work", Executable: filepath.Join(testenv.Home(), "nope", "claude")}
	_, err := ExecProber{}.AuthStatus(context.Background(), inst)
	if !errors.Is(err, ErrExecutableMissing) {
		t.Fatalf("error = %v, want ErrExecutableMissing", err)
	}
	if _, statErr := os.Stat(filepath.Dir(inst.Executable)); statErr == nil {
		t.Fatal("the probe created a directory")
	}
}

func TestParseStatus(t *testing.T) {
	tests := []struct {
		name, out string
		want      AuthStatus
		ok        bool
	}{
		{"plain", `{"loggedIn":true,"configDirectory":"/h/.claude"}`, AuthStatus{true, "/h/.claude"}, true},
		{"extra fields and text before", "note\n{\"loggedIn\":false,\"authMethod\":\"x\",\"configDirectory\":\"/d\"}\n", AuthStatus{false, "/d"}, true},
		{"no json", "Logged in", AuthStatus{}, false},
		{"no loggedIn", `{"configDirectory":"/d"}`, AuthStatus{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseStatus([]byte(tt.out))
			if (err == nil) != tt.ok || got != tt.want {
				t.Fatalf("parseStatus = %+v, %v", got, err)
			}
		})
	}
}
