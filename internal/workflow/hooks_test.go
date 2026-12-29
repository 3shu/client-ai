package workflow

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/3shu/client-ai/internal/platform"
)

func TestHooksDir(t *testing.T) {
	for _, tt := range []struct{ path, want string }{
		{"", ""}, {".githooks", ".githooks"}, {"tools/hooks", "tools/hooks"}, {".husky/_", ".husky"}, {".husky", ".husky"}, {"../elsewhere", ""}, {".git/other", ""},
	} {
		root := platform.CanonicalPath(t.TempDir())
		run := func(args ...string) {
			t.Helper()
			if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		run("init", "-q")
		if tt.path != "" {
			run("config", "core.hooksPath", tt.path)
		}
		want := ""
		if tt.want != "" {
			want = platform.PathKey(filepath.Join(root, tt.want))
		}
		got := HooksDir(context.Background(), root)
		if got != "" {
			got = platform.PathKey(got)
		}
		if got != want {
			t.Errorf("core.hooksPath %q: %q, want %q", tt.path, got, want)
		}
	}
}

// The Git of client-ai starts no program chosen by the repository.
func TestGitRunsNothingOfTheRepository(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the script needs a Unix shell")
	}
	root := t.TempDir()
	mark := filepath.Join(root, "ran")
	script := filepath.Join(root, "hooks", "post-index-change")
	if err := os.Mkdir(filepath.Dir(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho x > '"+mark+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "core.hooksPath", "hooks"}, {"config", "core.fsmonitor", script}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if _, err := Fingerprint(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("a program of the repository ran")
	}
}
