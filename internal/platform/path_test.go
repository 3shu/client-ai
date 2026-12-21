package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSamePath(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "Repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	haveLink := os.Symlink(repo, link) == nil // Windows may forbid symlinks

	caseFolds := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	tests := []struct {
		name string
		a, b string
		want bool
		skip bool
	}{
		{name: "identical", a: repo, b: repo, want: true},
		{name: "trailing separator", a: repo + string(filepath.Separator), b: repo, want: true},
		{name: "dot dot", a: filepath.Join(repo, "x", ".."), b: repo, want: true},
		{name: "symlink", a: link, b: repo, want: true, skip: !haveLink},
		{name: "other case", a: filepath.Join(dir, "repo"), b: repo, want: caseFolds},
		{name: "other case, missing path", a: filepath.Join(dir, "NEW"), b: filepath.Join(dir, "new"), want: caseFolds},
		{name: "different", a: dir, b: repo, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.skip {
				t.Skip("symlinks not available")
			}
			if got := SamePath(tt.a, tt.b); got != tt.want {
				t.Errorf("SamePath(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestCanonicalPathKeepsCase(t *testing.T) {
	p := filepath.Join(t.TempDir(), "MixedCase")
	if got := CanonicalPath(p); !strings.HasSuffix(got, "MixedCase") {
		t.Errorf("CanonicalPath(%q) = %q, want the case kept", p, got)
	}
}

func TestEnvKeyEqual(t *testing.T) {
	if !EnvKeyEqual("CLAUDE_CONFIG_DIR", "CLAUDE_CONFIG_DIR") {
		t.Error("identical names must be equal")
	}
	want := runtime.GOOS == "windows"
	if got := EnvKeyEqual("claude_config_dir", "CLAUDE_CONFIG_DIR"); got != want {
		t.Errorf("EnvKeyEqual with other case = %v, want %v", got, want)
	}
}
