package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/testenv"
)

func appendFile(t *testing.T, file, text string) {
	t.Helper()
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func TestConfigValidateValid(t *testing.T) {
	home := caseHome(t)
	if res := runCLI(t, Deps{}, orgArgs(home)...); res.code != 0 {
		t.Fatal(res.err)
	}
	res := runCLI(t, Deps{}, "config", "validate")
	if res.code != 0 || !strings.Contains(res.out, "The configuration is valid") {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
}

func TestConfigValidateShowsEveryProblem(t *testing.T) {
	home := caseHome(t)
	if res := runCLI(t, Deps{}, orgArgs(home)...); res.code != 0 {
		t.Fatal(res.err)
	}
	paths, _ := core.NewPaths(filepath.Join(home, ".client-ai"))
	appendFile(t, paths.ConfigFile(), "logz:\n  retention_days: 30\n")
	appendFile(t, filepath.Join(paths.ProfilesDir(), "personal.yaml"), "preferences:\n  modle: opus\n")
	appendFile(t, filepath.Join(paths.OrganizationsDir(), "acme", "policy.yaml"), "preferences:\n  model: opus\n")
	repo := gitRepo(t, home, "my-app", "")
	os.WriteFile(filepath.Join(paths.ProjectsDir(), "my-app.yaml"), []byte(`schema_version: 1
project:
  id: my-app
  path: `+repo+`
  organization: null
policy:
  limits:
    max_paralel_agents: 2
`), 0o600)
	os.WriteFile(filepath.Join(paths.ProjectsDir(), "broken.yaml"), []byte("schema_version: 1\nproject: [\n"), 0o600)

	res := runCLI(t, Deps{}, "config", "validate")
	if res.code == 0 {
		t.Fatalf("exit 0 with errors:\n%s", res.out)
	}
	for _, want := range []string{
		"CFG-002  ~/.client-ai/config.yaml", "logz",
		"CFG-002  ~/.client-ai/profiles/personal.yaml", "Did you mean model?",
		"CFG-004  ~/.client-ai/organizations/acme/policy.yaml",
		"CFG-002  ~/.client-ai/projects/my-app.yaml", "Did you mean max_parallel_agents?",
		"CFG-001  ~/.client-ai/projects/broken.yaml",
		"in 5 files",
	} {
		if !strings.Contains(res.out, filepath.FromSlash(want)) {
			t.Errorf("output does not contain %q", want)
		}
	}
	if t.Failed() {
		t.Logf("output:\n%s", res.out)
	}
	if res.err != "" {
		t.Errorf("stderr = %q; the diagnostics are the output", res.err)
	}
}

// doctorHome prepares an initialized home with one registered project.
func doctorHome(t *testing.T) (string, core.Paths) {
	t.Helper()
	home := caseHome(t)
	if res := runCLI(t, Deps{}, orgArgs(home)...); res.code != 0 {
		t.Fatal(res.err)
	}
	if res := runCLI(t, Deps{}, "project", "add", gitRepo(t, home, "api", "git@github.com:acme/api.git"), "--org", "acme"); res.code != 0 {
		t.Fatal(res.err)
	}
	paths, _ := core.NewPaths(filepath.Join(home, ".client-ai"))
	appendFile(t, paths.ConfigFile(), "language: es\n")
	return home, paths
}

func TestDoctorAllGood(t *testing.T) {
	home, _ := doctorHome(t)
	before := snapshot(t, home)
	testenv.ResetInvocations(t)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude-work")) // inherited from a work terminal

	res := runCLI(t, Deps{}, "doctor")
	if res.code != 0 {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	for _, want := range []string{"Todo en orden", "Instancia personal (personal)", "Instancia work (acme)",
		"sesión iniciada en ~/.claude-work", "proyectos registrados: 1", "Git"} {
		if !strings.Contains(res.out, filepath.FromSlash(want)) {
			t.Errorf("output does not contain %q", want)
		}
	}
	if d := diffSnapshots(before, snapshot(t, home)); len(d) > 0 {
		t.Errorf("doctor modified files:\n%s", strings.Join(d, "\n"))
	}
	// Each instance got its own directory, whatever the terminal had.
	dirs := map[string]bool{}
	for _, inv := range testenv.Invocations(t) {
		dirs[inv.ClaudeConfigDir] = true
	}
	if !dirs[filepath.Join(home, ".claude")] || !dirs[filepath.Join(home, ".claude-work")] || len(dirs) != 2 {
		t.Errorf("CLAUDE_CONFIG_DIR seen by the instances: %v", dirs)
	}
	if t.Failed() {
		t.Logf("output:\n%s", res.out)
	}
}

func TestDoctorFailures(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, home string, paths core.Paths)
		want  []string
	}{
		{name: "session closed",
			setup: func(t *testing.T, _ string, _ core.Paths) { t.Setenv("FAKE_CLAUDE_LOGGED_IN", "false") },
			want:  []string{"ERROR  Instancia work (acme)", "sin sesión iniciada", "no se sustituye por otra"}},
		{name: "different directory",
			setup: func(t *testing.T, home string, _ core.Paths) {
				t.Setenv("FAKE_CLAUDE_CONFIG_DIRECTORY", filepath.Join(home, "elsewhere"))
			},
			want: []string{"informa el directorio", "elsewhere", "config_dir"}},
		{name: "executable missing",
			setup: func(t *testing.T, home string, paths core.Paths) {
				data, _ := os.ReadFile(paths.ConfigFile())
				gone := filepath.Join(home, "gone", "claude")
				os.WriteFile(paths.ConfigFile(), []byte(strings.ReplaceAll(string(data), testenv.FakeClaude(), gone)), 0o600)
			},
			want: []string{"el ejecutable no existe", "CFG-003"}},
		{name: "project removed from the YAML",
			setup: func(t *testing.T, _ string, paths core.Paths) {
				os.Remove(filepath.Join(paths.ProjectsDir(), "api.yaml"))
			},
			want: []string{"el proyecto api está en la base pero no en projects/"}},
		{name: "project changed in the YAML",
			setup: func(t *testing.T, _ string, paths core.Paths) {
				file := filepath.Join(paths.ProjectsDir(), "api.yaml")
				data, _ := os.ReadFile(file)
				os.WriteFile(file, []byte(strings.Replace(string(data), "git@github.com:acme/api.git", "git@github.com:acme/api-v2.git", 1)), 0o600)
			},
			want: []string{"el proyecto api difiere", "github.com/acme/api-v2"}},
		{name: "open permissions",
			setup: func(t *testing.T, _ string, paths core.Paths) {
				testenv.MakePublic(t, paths.ConfigFile())
			},
			want: []string{"ERROR  Permisos", "config.yaml (", "Restringe el acceso"}},
		{name: "database missing",
			setup: func(t *testing.T, _ string, paths core.Paths) { os.Remove(paths.Database()) },
			want:  []string{"ERROR  Base de datos", "client-ai init"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, paths := doctorHome(t)
			tt.setup(t, home, paths)
			res := runCLI(t, Deps{}, "doctor")
			if res.code == 0 {
				t.Errorf("exit 0")
			}
			for _, want := range tt.want {
				if !strings.Contains(res.out, want) {
					t.Errorf("output does not contain %q", want)
				}
			}
			if strings.Contains(res.out, "usa la instancia") || strings.Contains(res.out, "usar la otra") {
				t.Errorf("doctor suggested another instance")
			}
			if t.Failed() {
				t.Logf("output:\n%s", res.out)
			}
			if tt.name == "database missing" {
				if _, err := os.Stat(paths.Database()); err == nil {
					t.Error("doctor created the database")
				}
			}
		})
	}
}

func TestDoctorBeforeInit(t *testing.T) {
	caseHome(t)
	// Without a sandbox its warning widens the column.
	res := runCLI(t, Deps{Sandbox: func() platform.SandboxInfo { return platform.SandboxInfo{Available: true} }}, "doctor")
	if res.code == 0 || !strings.Contains(res.out, "client-ai init") || !strings.Contains(res.out, "OK     System") {
		t.Fatalf("exit %d\n%s", res.code, res.out)
	}
}

func TestDoctorSandbox(t *testing.T) {
	tests := []struct {
		name string
		info platform.SandboxInfo
		want []string
	}{
		{name: "available", info: platform.SandboxInfo{Available: true, Mechanism: "bubblewrap"},
			want: []string{"OK  Sandbox", "bubblewrap"}},
		{name: "programs missing", info: platform.SandboxInfo{Mechanism: "bubblewrap", Missing: []string{"socat"}, Hint: "Instala socat."},
			want: []string{"AVISO  Sandbox", "falta socat", "Instala socat.", "Todo en orden"}},
		{name: "not supported", info: platform.SandboxInfo{Hint: "Usa WSL2."},
			want: []string{"AVISO  Sandbox", "no disponible en este sistema", "Usa WSL2."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doctorHome(t)
			res := runCLI(t, Deps{Sandbox: func() platform.SandboxInfo { return tt.info }}, "doctor")
			if res.code != 0 {
				t.Fatalf("a missing sandbox must not fail doctor: exit %d\n%s", res.code, res.out)
			}
			for _, w := range tt.want {
				if !strings.Contains(res.out, w) {
					t.Errorf("output does not contain %q\n%s", w, res.out)
				}
			}
		})
	}
}
