// Package testenv isolates tests from the developer's real configuration.
//
// Call Main from TestMain in every package whose tests touch the disk or
// start processes:
//
//	func TestMain(m *testing.M) { testenv.Main(m) }
//
// Main points HOME, USERPROFILE and XDG_CONFIG_HOME at a temporary
// directory, removes CLAUDE_CONFIG_DIR, and leaves on PATH only a fake
// Claude executable and the directories of go and git. The real claude is never
// reachable by name, and ~/.claude, the claude-sdc directory and
// ~/.client-ai are never read or written.
//
// The evasion tests are the exception: RealClaude opens the real executable that
// CLIENT_AI_REAL_CLAUDE names, with the same temporary home and a simulated model.
package testenv

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/i18n"
)

const fakeClaudePkg = "github.com/3shu/client-ai/internal/testenv/fakeclaude"

// Invocation is one call recorded by the fake Claude executable.
type Invocation struct {
	Args               []string `json:"args"`
	ClaudeConfigDirSet bool     `json:"claude_config_dir_set"`
	ClaudeConfigDir    string   `json:"claude_config_dir"`
	Inherited          []string `json:"inherited"` // names of the ANTHROPIC_* and CLAUDE* variables
	Dir                string   `json:"dir"`
	Settings           string   `json:"settings"` // content of the --settings file
	Context            string   `json:"context"`  // what the SessionStart hooks printed
	Request            string   `json:"request"`  // what a review received
	Hooks              []string `json:"hooks"`    // what each later hook printed
}

var state struct {
	ready      bool
	realHome   string
	root       string
	home       string
	binDir     string
	fakeClaude string
	logFile    string
	baseEnv    []string // the original environment
}

// Main isolates the process environment, runs the tests and exits. They expect
// the texts in Spanish; a command chooses its own language, English by default.
func Main(m *testing.M) {
	if err := setup(); err != nil {
		fmt.Fprintf(os.Stderr, "testenv: %v\n", err)
		os.Exit(2)
	}
	i18n.Set(i18n.Spanish)
	code := m.Run()
	if err := os.RemoveAll(state.root); err != nil {
		fmt.Fprintf(os.Stderr, "testenv: remove %s: %v\n", state.root, err)
	}
	os.Exit(code)
}

func setup() error {
	realHome, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find real home: %w", err)
	}
	realHome, err = canonical(realHome)
	if err != nil {
		return err
	}
	baseEnv := os.Environ()
	goBin, err := exec.LookPath("go")
	if err != nil {
		return fmt.Errorf("go toolchain not found on PATH: %w", err)
	}
	gitDir := ""
	if git, err := exec.LookPath("git"); err == nil {
		gitDir = filepath.Dir(git)
	}

	root, err := os.MkdirTemp("", "client-ai-test-")
	if err != nil {
		return fmt.Errorf("create temp root: %w", err)
	}
	root, err = canonical(root)
	if err != nil {
		return err
	}
	if within(root, realHome) {
		// On Windows the default temp dir is under the profile; CI sets
		// TMP and TEMP to the runner's temp dir.
		return fmt.Errorf("temp dir %s is inside the real home %s; point TMPDIR (TMP and TEMP on Windows) elsewhere", root, realHome)
	}

	home := filepath.Join(root, "home")
	binDir := filepath.Join(root, "bin")
	for _, dir := range []string{home, binDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}

	fakeClaude := filepath.Join(binDir, "claude")
	if runtime.GOOS == "windows" {
		fakeClaude += ".exe"
	}
	// Build with the original environment so the real Go build cache is used.
	build := exec.Command(goBin, "build", "-o", fakeClaude, fakeClaudePkg)
	build.Env = baseEnv
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("build fake claude: %w\n%s", err, out)
	}

	logFile := filepath.Join(root, "fakeclaude.log")
	path := binDir + string(os.PathListSeparator) + filepath.Dir(goBin)
	if gitDir != "" {
		path += string(os.PathListSeparator) + gitDir
	}
	for k, v := range map[string]string{
		"HOME":            home,
		"USERPROFILE":     home,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"PATH":            path,
		"FAKE_CLAUDE_LOG": logFile,
	} {
		if err := os.Setenv(k, v); err != nil {
			return fmt.Errorf("set %s: %w", k, err)
		}
	}
	for _, k := range []string{"CLAUDE_CONFIG_DIR", "FAKE_CLAUDE_LOGGED_IN", "FAKE_CLAUDE_CONFIG_DIRECTORY", "FAKE_CLAUDE_EXIT"} {
		if err := os.Unsetenv(k); err != nil {
			return fmt.Errorf("unset %s: %w", k, err)
		}
	}

	resolved, err := exec.LookPath("claude")
	if err != nil {
		return fmt.Errorf("fake claude not found on PATH: %w", err)
	}
	if resolved, err = canonical(resolved); err != nil {
		return err
	}
	if resolved != fakeClaude {
		return fmt.Errorf("claude resolves to %s instead of the fake %s", resolved, fakeClaude)
	}

	state.baseEnv = baseEnv
	state.realHome = realHome
	state.root = root
	state.home = home
	state.binDir = binDir
	state.fakeClaude = fakeClaude
	state.logFile = logFile
	state.ready = true
	return nil
}

func mustReady() {
	if !state.ready {
		panic("testenv: call testenv.Main from TestMain first")
	}
}

// Home is the temporary home directory.
func Home() string { mustReady(); return state.home }

// BinDir is the only directory on PATH besides those of go and git.
func BinDir() string { mustReady(); return state.binDir }

// FakeClaude is the absolute path of the fake Claude executable.
func FakeClaude() string { mustReady(); return state.fakeClaude }

// CheckIsolated returns an error if path lies inside the real home.
func CheckIsolated(path string) error {
	mustReady()
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", path, err)
	}
	if c, err := canonical(abs); err == nil {
		abs = c
	}
	if within(abs, state.realHome) {
		return fmt.Errorf("path %s is inside the real home", abs)
	}
	return nil
}

// AssertIsolated fails the test if any path lies inside the real home.
func AssertIsolated(t testing.TB, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := CheckIsolated(p); err != nil {
			t.Fatal(err)
		}
	}
}

// Invocations returns the calls recorded by the fake Claude so far.
func Invocations(t testing.TB) []Invocation {
	t.Helper()
	mustReady()
	f, err := os.Open(state.logFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("open fake claude log: %v", err)
	}
	defer f.Close()
	var out []Invocation
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20) // a line holds the settings of a session
	for sc.Scan() {
		var inv Invocation
		if err := json.Unmarshal(sc.Bytes(), &inv); err != nil {
			t.Fatalf("decode fake claude log: %v", err)
		}
		out = append(out, inv)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read fake claude log: %v", err)
	}
	return out
}

// ResetInvocations clears the fake Claude log.
func ResetInvocations(t testing.TB) {
	t.Helper()
	mustReady()
	if err := os.Remove(state.logFile); err != nil && !os.IsNotExist(err) {
		t.Fatalf("reset fake claude log: %v", err)
	}
}

// canonical resolves symlinks so that comparisons work on macOS, where
// the temp dir lives under /var -> /private/var.
func canonical(p string) (string, error) {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", p, err)
	}
	return filepath.Clean(r), nil
}

// within reports whether p equals dir or lies below it. Windows and macOS
// ignore case, so it does too there. (testenv cannot import platform:
// platform's tests import testenv.)
func within(p, dir string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		p, dir = strings.ToLower(p), strings.ToLower(dir)
	}
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
