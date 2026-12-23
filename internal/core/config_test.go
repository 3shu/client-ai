package core

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/testenv"
)

// configFixture prepares two Claude config dirs and an executable inside
// the temp home. Nothing points at the real ~/.claude or claude-sdc.
type configFixture struct {
	exe, personalDir, workDir, plainFile, noExec string
}

func newConfigFixture(t *testing.T) configFixture {
	t.Helper()
	base := t.TempDir()
	f := configFixture{
		exe:         testenv.FakeClaude(),
		personalDir: filepath.Join(base, "claude-personal"),
		workDir:     filepath.Join(base, "claude-work"),
		plainFile:   filepath.Join(base, "plain.txt"),
		noExec:      filepath.Join(base, "not-executable"),
	}
	for _, d := range []string{f.personalDir, f.workDir} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{f.plainFile, f.noExec} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	testenv.AssertIsolated(t, f.exe, f.personalDir, f.workDir)
	return f
}

// q quotes a path for YAML; double-quoted YAML accepts Go escapes.
func q(s string) string { return fmt.Sprintf("%q", s) }

func (f configFixture) valid() string {
	return "schema_version: 1\n" +
		"claude:\n" +
		"  instances:\n" +
		"    personal:\n" +
		"      executable: " + q(f.exe) + "\n" +
		"      config_dir: " + q(f.personalDir) + "\n" +
		"    work:\n" +
		"      executable: " + q(f.exe) + "\n" +
		"      config_dir: " + q(f.workDir) + "\n" +
		"  scopes:\n" +
		"    personal: personal\n" +
		"    acme: work\n" +
		"logs:\n" +
		"  retention_days: 30\n"
}

func TestLoadConfigValid(t *testing.T) {
	f := newConfigFixture(t)
	c, diags := LoadConfig(writeFile(t, "config.yaml", f.valid()))
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics:\n%s", diags.Format(""))
	}
	want := map[string]ClaudeInstance{
		"personal": {Name: "personal", Executable: f.exe, ConfigDir: f.personalDir},
		"work":     {Name: "work", Executable: f.exe, ConfigDir: f.workDir},
	}
	for name, w := range want {
		if got := c.Instances[name]; got != w {
			t.Errorf("instance %s = %+v, want %+v", name, got, w)
		}
	}
	if inst, ok := c.InstanceFor("acme"); !ok || inst.Name != "work" {
		t.Errorf("InstanceFor(acme) = %+v, %v", inst, ok)
	}
	if inst, ok := c.InstanceFor(PersonalScope); !ok || inst.Name != "personal" {
		t.Errorf("InstanceFor(personal) = %+v, %v", inst, ok)
	}
	if _, ok := c.InstanceFor("other"); ok {
		t.Error("InstanceFor found an instance for an unknown scope")
	}
	if c.LogRetentionDays != 30 {
		t.Errorf("LogRetentionDays = %d", c.LogRetentionDays)
	}
	if d := c.CheckOrganizations([]string{"acme"}); len(d) != 0 {
		t.Errorf("CheckOrganizations:\n%s", d.Format(""))
	}
}

func TestLoadConfigDefaultsAndOptionalConfigDir(t *testing.T) {
	f := newConfigFixture(t)
	src := "schema_version: 1\nclaude:\n  instances:\n    personal:\n      executable: " + q(f.exe) +
		"\n    work:\n      executable: " + q(f.exe) + "\n      config_dir: " + q(f.workDir) +
		"\n  scopes:\n    personal: personal\n    acme: work\n"
	c, diags := LoadConfig(writeFile(t, "config.yaml", src))
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics:\n%s", diags.Format(""))
	}
	if c.Instances["personal"].ConfigDir != "" {
		t.Errorf("personal ConfigDir = %q, want empty", c.Instances["personal"].ConfigDir)
	}
	if c.LogRetentionDays != DefaultLogRetentionDays {
		t.Errorf("LogRetentionDays = %d, want %d", c.LogRetentionDays, DefaultLogRetentionDays)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	f := newConfigFixture(t)
	defaultDir := DefaultClaudeConfigDir(testenv.Home())
	if err := os.MkdirAll(defaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	valid := f.valid()
	tests := []struct {
		name  string
		src   string
		want  []string // codes, in order
		hint  string   // substring of the first hint
		unix  bool     // depends on Unix permissions
		fold  bool     // only where paths ignore case (macOS, Windows)
		clean string   // must not appear in the output
	}{
		{name: "executable with tilde", src: strings.Replace(valid, q(f.exe), "~/.local/bin/claude", 1),
			want: []string{"CFG-003"}, hint: "sin ~"},
		{name: "relative executable", src: strings.Replace(valid, q(f.exe), "bin/claude", 1),
			want: []string{"CFG-003"}, hint: "ruta completa"},
		{name: "missing executable", src: strings.Replace(valid, q(f.exe), q(filepath.Join(filepath.Dir(f.workDir), "nope")), 1),
			want: []string{"CFG-003"}, hint: "which claude"},
		{name: "executable is a directory", src: strings.Replace(valid, q(f.exe), q(f.workDir), 1),
			want: []string{"CFG-003"}},
		{name: "file without execute bit", src: strings.Replace(valid, q(f.exe), q(f.noExec), 1),
			want: []string{"CFG-003"}, unix: true},
		{name: "config_dir with tilde", src: strings.Replace(valid, q(f.workDir), "~/.claude-work", 1),
			want: []string{"CFG-003"}, hint: "sin ~"},
		{name: "config_dir does not exist", src: strings.Replace(valid, q(f.workDir), q(f.workDir+"-missing"), 1),
			want: []string{"CFG-003"}, hint: "auth status"},
		{name: "config_dir is a file", src: strings.Replace(valid, q(f.workDir), q(f.plainFile), 1),
			want: []string{"CFG-003"}},
		{name: "two instances share config_dir", src: strings.Replace(valid, q(f.workDir), q(f.personalDir), 1),
			want: []string{"CFG-005"}, hint: "config_dir distinto"},
		{name: "two instances share config_dir with other case", src: strings.Replace(valid, q(f.workDir), q(strings.ToUpper(f.personalDir)), 1),
			want: []string{"CFG-005"}, hint: "config_dir distinto", fold: true},
		{name: "explicit dir equals the default of the other", src: strings.Replace(
			strings.Replace(valid, "      config_dir: "+q(f.personalDir)+"\n", "", 1), q(f.workDir), q(defaultDir), 1),
			want: []string{"CFG-005"}},
		{name: "two scopes share an instance", src: strings.Replace(valid, "acme: work", "acme: personal", 1),
			want: []string{"CFG-005"}, hint: "propia instancia"},
		{name: "scope names an unknown instance", src: strings.Replace(valid, "acme: work", "acme: wrok", 1),
			want: []string{"CFG-003"}, hint: "personal, work"},
		{name: "no personal scope", src: strings.Replace(valid, "    personal: personal\n", "", 1),
			want: []string{"CFG-008"}},
		{name: "missing claude block", src: "schema_version: 1\n",
			want: []string{"CFG-008"}, hint: "client-ai init"},
		{name: "empty instances", src: "schema_version: 1\nclaude:\n  instances: {}\n  scopes: {}\n",
			want: []string{"CFG-008", "CFG-008"}},
		{name: "policy is not allowed", src: valid + "policy:\n  limits:\n    max_parallel_agents: 2\n",
			want: []string{"CFG-004"}},
		{name: "unknown top-level key", src: valid + "clade: {}\n",
			want: []string{"CFG-002"}, hint: "¿Quisiste decir claude?"},
		{name: "instance typo", src: strings.Replace(valid, "      executable: "+q(f.exe)+"\n      config_dir: "+q(f.workDir),
			"      executabel: "+q(f.exe)+"\n      config_dir: "+q(f.workDir), 1),
			want: []string{"CFG-002", "CFG-008"}, hint: "¿Quisiste decir executable?"},
		{name: "invalid instance name", src: strings.Replace(valid, "    work:\n", "    Work:\n", 1),
			want: []string{"CFG-003", "CFG-003"}},
		{name: "retention zero", src: strings.Replace(valid, "retention_days: 30", "retention_days: 0", 1),
			want: []string{"CFG-003"}},
		{name: "secret pasted in config", src: valid + "  api_token: abc123-not-real\n",
			want: []string{"CFG-007", "CFG-002"}, clean: "abc123-not-real"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.fold && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
				t.Skip("paths distinguish case here")
			}
			if tt.unix && runtime.GOOS == "windows" {
				t.Skip("needs Unix permissions")
			}
			_, diags := LoadConfig(writeFile(t, "config.yaml", tt.src))
			var codes []string
			for _, d := range diags {
				codes = append(codes, d.Code)
			}
			if strings.Join(codes, ",") != strings.Join(tt.want, ",") {
				t.Fatalf("codes = %v, want %v\n%s", codes, tt.want, diags.Format(""))
			}
			if tt.hint != "" && !strings.Contains(diags[0].Hint, tt.hint) {
				t.Errorf("hint = %q, want it to contain %q", diags[0].Hint, tt.hint)
			}
			if tt.clean != "" && strings.Contains(diags.Format(""), tt.clean) {
				t.Errorf("output shows %q", tt.clean)
			}
			for _, d := range diags {
				if d.Line == 0 {
					t.Errorf("%s has no line", d.Code)
				}
			}
		})
	}
}

func TestCheckOrganizations(t *testing.T) {
	f := newConfigFixture(t)
	c, diags := LoadConfig(writeFile(t, "config.yaml", f.valid()))
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics:\n%s", diags.Format(""))
	}
	tests := []struct {
		name string
		orgs []string
		want []string
	}{
		{"matches", []string{"acme"}, nil},
		{"organization without instance", []string{"acme", "globex"}, []string{"CFG-008"}},
		{"scope for an unknown organization", nil, []string{"CFG-003"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var codes []string
			for _, d := range c.CheckOrganizations(tt.orgs) {
				codes = append(codes, d.Code)
			}
			if strings.Join(codes, ",") != strings.Join(tt.want, ",") {
				t.Errorf("codes = %v, want %v", codes, tt.want)
			}
		})
	}
}

func TestConfigLanguage(t *testing.T) {
	f := newConfigFixture(t)
	for text, want := range map[string]string{"": "en", "language: en\n": "en", "language: es\n": "es",
		"language: fr\n": "", "language: ES\n": "", "language:\n": "", "language: [es]\n": ""} {
		c, diags := LoadConfig(writeFile(t, "config.yaml", f.valid()+text))
		if want == "" { // invalid, and it stays in English
			if len(diags) != 1 || diags[0].Code != CodeInvalidValue || c.Language != "en" {
				t.Errorf("%q: %s, %v", text, c.Language, diags)
			}
		} else if len(diags) != 0 || c.Language != want {
			t.Errorf("%q: %s, %v", text, c.Language, diags)
		}
	}
}
