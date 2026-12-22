package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/organization"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/storage"
	"github.com/3shu/client-ai/internal/testenv"
)

// The hooks of a session run client-ai, which here is the test binary.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "hook" {
		os.Exit(run(Deps{Out: os.Stdout, Err: os.Stderr, In: os.Stdin}, os.Args[1:]))
	}
	testenv.Main(m)
}

// caseHome gives the test its own home directory inside the isolated one,
// with the two Claude configuration directories already present.
func caseHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp(testenv.Home(), "case-")
	if err != nil {
		t.Fatal(err)
	}
	home, _ = filepath.EvalSymlinks(home)
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, d := range []string{".claude", ".claude-work"} {
		if err := os.Mkdir(filepath.Join(home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	testenv.AssertIsolated(t, home)
	return home
}

type result struct {
	code     int
	out, err string
}

func runCLI(t *testing.T, d Deps, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	d.Out, d.Err = &out, &errOut
	code := run(d, args)
	return result{code, out.String(), errOut.String()}
}

func orgArgs(home string) []string {
	return []string{"init", "--org", "acme", "--org-name", "Acme", "--org-remote", "github.com/acme/*",
		"--work-config-dir", filepath.Join(home, ".claude-work")}
}

func TestInitPersonal(t *testing.T) {
	home := caseHome(t)
	res := runCLI(t, Deps{}, "init")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.err)
	}
	root := filepath.Join(home, ".client-ai")
	for _, f := range []string{"config.yaml", "profiles/personal.yaml", "data/client-ai.db"} {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "organizations")); err != nil {
		t.Errorf("organizations/: %v", err)
	}

	cfg, diags := core.LoadConfig(filepath.Join(root, "config.yaml"))
	if len(diags) > 0 {
		t.Fatalf("generated config.yaml has diagnostics:\n%v", diags)
	}
	want := map[string]core.ClaudeInstance{
		"personal": {Name: "personal", Executable: testenv.FakeClaude(), ConfigDir: filepath.Join(home, ".claude")},
	}
	if !reflect.DeepEqual(cfg.Instances, want) {
		t.Errorf("instances = %+v, want %+v", cfg.Instances, want)
	}
	if !reflect.DeepEqual(cfg.Scopes, map[string]string{"personal": "personal"}) {
		t.Errorf("scopes = %v", cfg.Scopes)
	}
	if _, diags := core.LoadYAML(filepath.Join(root, "profiles", "personal.yaml")); len(diags) > 0 {
		t.Errorf("personal profile has diagnostics:\n%v", diags)
	}

	s, err := storage.Open(filepath.Join(root, "data", "client-ai.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, _ := s.Version(context.Background()); v != storage.LatestVersion() {
		t.Errorf("database version = %d, want %d", v, storage.LatestVersion())
	}
	if !strings.Contains(res.out, "client-ai doctor") {
		t.Errorf("output does not point to the next step:\n%s", res.out)
	}
}

func TestInitWithOrganization(t *testing.T) {
	home := caseHome(t)
	res := runCLI(t, Deps{}, orgArgs(home)...)
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.err)
	}
	paths, _ := core.NewPaths(filepath.Join(home, ".client-ai"))

	cfg, diags := core.LoadConfig(paths.ConfigFile())
	if len(diags) > 0 {
		t.Fatalf("config.yaml diagnostics:\n%v", diags)
	}
	work, ok := cfg.InstanceFor("acme")
	if !ok || work.Name != "work" || work.ConfigDir != filepath.Join(home, ".claude-work") || work.Executable != testenv.FakeClaude() {
		t.Errorf("instance for acme = %+v, %v", work, ok)
	}
	if d := cfg.CheckOrganizations([]string{"acme"}); len(d) > 0 {
		t.Errorf("CheckOrganizations:\n%v", d)
	}

	org, diags := organization.Load(paths, "acme")
	if len(diags) > 0 || org == nil {
		t.Fatalf("organization diagnostics:\n%v", diags)
	}
	if org.Name != "Acme" || !reflect.DeepEqual(org.Remotes, []string{"github.com/acme/*"}) {
		t.Errorf("organization = %+v", org)
	}
	if _, err := os.Stat(filepath.Join(paths.ProfilesDir(), "acme.yaml")); err != nil {
		t.Errorf("acme profile: %v", err)
	}

	s, err := storage.Open(paths.Database())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	orgs, err := s.ListOrganizations(context.Background())
	if err != nil || !reflect.DeepEqual(orgs, []storage.Organization{{ID: "acme", Name: "Acme"}}) {
		t.Errorf("organizations in SQLite = %+v, %v", orgs, err)
	}
}

type fileState struct {
	mode    fs.FileMode
	modTime int64
	sum     [32]byte
}

func snapshot(t *testing.T, root string) map[string]fileState {
	t.Helper()
	m := map[string]fileState{}
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		st := fileState{mode: info.Mode()}
		// A directory's own time is not compared: on Windows the time
		// that WalkDir reads lags behind and changes without any write.
		// Added or removed entries show up as paths anyway.
		if info.Mode().IsRegular() {
			st.modTime = info.ModTime().UnixNano()
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			st.sum = sha256.Sum256(data)
		}
		m[p] = st
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func diffSnapshots(before, after map[string]fileState) []string {
	var d []string
	for p, a := range after {
		if b, ok := before[p]; !ok {
			d = append(d, "added "+p)
		} else if a != b {
			d = append(d, "changed "+p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			d = append(d, "removed "+p)
		}
	}
	return d
}

func TestInitTwiceChangesNothing(t *testing.T) {
	home := caseHome(t)
	if res := runCLI(t, Deps{}, orgArgs(home)...); res.code != 0 {
		t.Fatalf("first init: exit %d: %s", res.code, res.err)
	}
	before := snapshot(t, home)
	res := runCLI(t, Deps{}, orgArgs(home)...)
	if res.code != 0 {
		t.Fatalf("second init: exit %d: %s", res.code, res.err)
	}
	if d := diffSnapshots(before, snapshot(t, home)); len(d) > 0 {
		t.Fatalf("second init changed files:\n%s", strings.Join(d, "\n"))
	}
	if strings.Contains(res.out, "Creado") || !strings.Contains(res.out, "Sin cambios") {
		t.Errorf("second run output:\n%s", res.out)
	}
}

func TestInitWritesOnlyInsideHome(t *testing.T) {
	home := caseHome(t)
	outer := testenv.Home() // contains every case home and nothing of the real one
	claudeDirs := map[string]map[string]fileState{}
	for _, d := range []string{".claude", ".claude-work"} {
		claudeDirs[d] = snapshot(t, filepath.Join(home, d))
	}
	before := snapshot(t, outer)
	if res := runCLI(t, Deps{}, orgArgs(home)...); res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.err)
	}
	clientAI := filepath.Join(home, ".client-ai")
	for _, p := range diffSnapshots(before, snapshot(t, outer)) {
		path := p[strings.Index(p, " ")+1:]
		if p == "changed "+home {
			continue // its modification time: .client-ai was added to it
		}
		if path != clientAI && !strings.HasPrefix(path, clientAI+string(filepath.Separator)) {
			t.Errorf("init touched %s", p)
		}
	}
	for d, snap := range claudeDirs {
		if diff := diffSnapshots(snap, snapshot(t, filepath.Join(home, d))); len(diff) > 0 {
			t.Errorf("init modified %s: %v", d, diff)
		}
	}
	testenv.AssertIsolated(t, clientAI)
}

func TestInitPermissions(t *testing.T) {
	home := caseHome(t)
	if res := runCLI(t, Deps{}, orgArgs(home)...); res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.err)
	}
	root := filepath.Join(home, ".client-ai")
	found, err := platform.CheckPrivate(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 0 {
		t.Errorf("other accounts can access what init created: %v", found)
	}
	if runtime.GOOS == "windows" {
		return // the ACL check above is the Windows one
	}
	err = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, _ := e.Info()
		want := fs.FileMode(0o600)
		if e.IsDir() {
			want = 0o700
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: permissions %o, want %o", p, got, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInitInteractiveWorkDir(t *testing.T) {
	home := caseHome(t)
	work := filepath.Join(home, ".claude-work")
	d := Deps{Interactive: true, In: strings.NewReader(work + "\n")}
	res := runCLI(t, d, "init", "--org", "acme", "--org-remote", "github.com/acme/*")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.err)
	}
	if !strings.Contains(res.out, "instancia de trabajo para acme") {
		t.Errorf("no prompt in output:\n%s", res.out)
	}
	cfg, _ := core.LoadConfig(filepath.Join(home, ".client-ai", "config.yaml"))
	if inst, ok := cfg.InstanceFor("acme"); !ok || inst.ConfigDir != work {
		t.Errorf("instance for acme = %+v, %v", inst, ok)
	}
}

func TestInitErrorsWriteNothing(t *testing.T) {
	tests := []struct {
		name    string
		args    func(home string) []string
		setup   func(t *testing.T, home string)
		wantErr string
	}{
		{name: "work dir without org",
			args: func(h string) []string {
				return []string{"init", "--work-config-dir", filepath.Join(h, ".claude-work")}
			},
			wantErr: "solo se usan con --org"},
		{name: "org remote without org",
			args:    func(string) []string { return []string{"init", "--org-remote", "github.com/acme/*"} },
			wantErr: "solo se usan con --org"},
		{name: "org without remote",
			args: func(h string) []string {
				return []string{"init", "--org", "acme", "--work-config-dir", filepath.Join(h, ".claude-work")}
			},
			wantErr: "falta --org-remote"},
		{name: "org personal",
			args:    func(string) []string { return []string{"init", "--org", "personal", "--org-remote", "github.com/me/*"} },
			wantErr: "reservado"},
		{name: "invalid org id",
			args:    func(string) []string { return []string{"init", "--org", "Acme", "--org-remote", "github.com/acme/*"} },
			wantErr: "invalid identifier"},
		{name: "remote with protocol",
			args: func(h string) []string {
				return []string{"init", "--org", "acme", "--org-remote", "https://github.com/acme/*", "--work-config-dir", filepath.Join(h, ".claude-work")}
			},
			wantErr: "no está normalizado"},
		{name: "org without work dir, not interactive",
			args:    func(string) []string { return []string{"init", "--org", "acme", "--org-remote", "github.com/acme/*"} },
			wantErr: "falta --work-config-dir"},
		{name: "work dir equals personal dir",
			args: func(h string) []string {
				return []string{"init", "--org", "acme", "--org-remote", "github.com/acme/*", "--work-config-dir", filepath.Join(h, ".claude")}
			},
			wantErr: "CFG-005"},
		{name: "work dir with tilde",
			args: func(string) []string {
				return []string{"init", "--org", "acme", "--org-remote", "github.com/acme/*", "--work-config-dir", "~/.claude-work"}
			},
			wantErr: "sin ~"},
		{name: "work dir missing",
			args: func(h string) []string {
				return []string{"init", "--org", "acme", "--org-remote", "github.com/acme/*", "--work-config-dir", filepath.Join(h, ".claude-nope")}
			},
			wantErr: "no existe"},
		{name: "personal dir missing",
			args:    func(string) []string { return []string{"init"} },
			setup:   func(t *testing.T, h string) { os.RemoveAll(filepath.Join(h, ".claude")) },
			wantErr: "--personal-config-dir"},
		{name: "claude relative",
			args:    func(string) []string { return []string{"init", "--claude", "bin/claude"} },
			wantErr: "ruta absoluta"},
		{name: "claude missing",
			args:    func(h string) []string { return []string{"init", "--claude", filepath.Join(h, "nope", "claude")} },
			wantErr: "no se puede usar el ejecutable"},
		{name: "claude not on PATH",
			args:    func(string) []string { return []string{"init"} },
			setup:   func(t *testing.T, h string) { t.Setenv("PATH", h) },
			wantErr: "--claude"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := caseHome(t)
			if tt.setup != nil {
				tt.setup(t, home)
			}
			res := runCLI(t, Deps{}, tt.args(home)...)
			if res.code == 0 {
				t.Fatalf("exit 0, want an error containing %q", tt.wantErr)
			}
			if !strings.Contains(res.err, tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", res.err, tt.wantErr)
			}
			if _, err := os.Stat(filepath.Join(home, ".client-ai")); err == nil {
				t.Errorf("init failed but created ~/.client-ai")
			}
		})
	}
}

func TestInitKeepsExistingConfig(t *testing.T) {
	home := caseHome(t)
	if res := runCLI(t, Deps{}, "init"); res.code != 0 {
		t.Fatalf("first init: exit %d: %s", res.code, res.err)
	}
	file := filepath.Join(home, ".client-ai", "config.yaml")
	before, _ := os.ReadFile(file)

	res := runCLI(t, Deps{}, orgArgs(home)...)
	if res.code != 0 {
		t.Fatalf("init --org: exit %d: %s", res.code, res.err)
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(before, after) {
		t.Fatal("init --org overwrote config.yaml")
	}
	for _, want := range []string{"no se aplicaron", "acme: work"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output does not contain %q:\n%s", want, res.out)
		}
	}
	// The organization itself is still created.
	if _, err := os.Stat(filepath.Join(home, ".client-ai", "organizations", "acme", "policy.yaml")); err != nil {
		t.Errorf("organization not created: %v", err)
	}
}

func TestInitDoesNotOverwriteOrganization(t *testing.T) {
	home := caseHome(t)
	if res := runCLI(t, Deps{}, orgArgs(home)...); res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.err)
	}
	policy := filepath.Join(home, ".client-ai", "organizations", "acme", "policy.yaml")
	before, _ := os.ReadFile(policy)
	res := runCLI(t, Deps{}, "init", "--org", "acme", "--org-remote", "gitlab.com/other/*")
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.err)
	}
	after, _ := os.ReadFile(policy)
	if !bytes.Equal(before, after) {
		t.Fatal("init overwrote policy.yaml")
	}
	if !strings.Contains(res.out, "no se aplicaron") {
		t.Errorf("output does not warn about ignored flags:\n%s", res.out)
	}
}

func TestInitConfigContent(t *testing.T) {
	home := caseHome(t)
	if res := runCLI(t, Deps{}, orgArgs(home)...); res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.err)
	}
	data, _ := os.ReadFile(filepath.Join(home, ".client-ai", "config.yaml"))
	want := fmt.Sprintf(`schema_version: 1
claude:
  instances:
    personal:
      executable: %[1]s
      config_dir: %[2]s/.claude
    work:
      executable: %[1]s
      config_dir: %[2]s/.claude-work
  scopes:
    personal: personal
    acme: work
logs:
  retention_days: 90
`, testenv.FakeClaude(), home)
	if runtime.GOOS != "windows" && string(data) != want {
		t.Errorf("config.yaml =\n%s\nwant\n%s", data, want)
	}
}
