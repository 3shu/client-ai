package workflow

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var ctx = context.Background()

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "core.autocrlf=false"}, args...)
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// repo has one commit with a.txt.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "a.txt", "one\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", "one")
	return dir
}

func fingerprint(t *testing.T, dir string) string {
	t.Helper()
	f, err := Fingerprint(ctx, dir)
	if err != nil || len(f) < 40 {
		t.Fatalf("%q, %v", f, err)
	}
	return f
}

// files returns the content of everything under dir.
func files(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	if err := filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		b.WriteString(p + "\n")
		if err == nil && e.Type().IsRegular() {
			data, err := os.ReadFile(p)
			b.Write(data)
			return err
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestFingerprint(t *testing.T) {
	dir := repo(t)
	clean := fingerprint(t, dir)

	write(t, dir, "a.txt", "two\n") // same size and maybe the same instant
	write(t, dir, "new.txt", "new\n")
	before := files(t, dir)
	pending := fingerprint(t, dir)
	if files(t, dir) != before {
		t.Error("the repository changed")
	}
	if pending == clean {
		t.Error("pending changes are not seen")
	}
	write(t, dir, ".client-ai/work/x.md", "document\n")
	if fingerprint(t, dir) != pending {
		t.Error("the document counts")
	}
	run(t, dir, "add", "a.txt")
	if fingerprint(t, dir) != pending {
		t.Error("staging counts")
	}
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", "two") // with the document
	if fingerprint(t, dir) != pending {
		t.Error("the commit counts")
	}
	write(t, dir, ".client-ai/work/x.md", "edited\n")
	if fingerprint(t, dir) != pending {
		t.Error("a versioned document counts")
	}
	if err := os.Remove(filepath.Join(dir, "new.txt")); err != nil {
		t.Fatal(err)
	}
	if fingerprint(t, dir) == pending {
		t.Error("a deletion is not seen")
	}

	// Ignored files are not seen, unless they are versioned.
	write(t, dir, ".gitignore", "*.log\n/.client-ai/\n")
	write(t, dir, "kept.log", "1\n")
	run(t, dir, "add", "-f", "kept.log")
	ignored := fingerprint(t, dir)
	write(t, dir, "other.log", "1\n")
	if fingerprint(t, dir) != ignored {
		t.Error("an ignored file counts")
	}
	write(t, dir, "kept.log", "2\n")
	if fingerprint(t, dir) == ignored {
		t.Error("a versioned file that matches .gitignore is not seen")
	}
}

func TestFingerprintElsewhere(t *testing.T) {
	empty := t.TempDir()
	run(t, empty, "init", "-q")
	none := fingerprint(t, empty)
	write(t, empty, "a", "x")
	if fingerprint(t, empty) == none {
		t.Error("without commits, a new file is not seen")
	}

	dir := repo(t)
	tree := filepath.Join(t.TempDir(), "a:b \"tree\"")
	if err := os.Mkdir(tree, 0o700); err != nil {
		tree = filepath.Join(t.TempDir(), "tree") // Windows does not admit that name
	}
	run(t, dir, "worktree", "add", "-q", "-b", "other", tree)
	if fingerprint(t, tree) != fingerprint(t, dir) {
		t.Error("the worktree has another fingerprint")
	}
	write(t, tree, "a.txt", "tree\n")
	if fingerprint(t, tree) == fingerprint(t, dir) {
		t.Error("the change of the worktree is not seen")
	}

	if _, err := Fingerprint(ctx, t.TempDir()); err == nil {
		t.Error("a folder without a repository has a fingerprint")
	}
}

func TestIgnore(t *testing.T) {
	const line = "/.client-ai/"
	tests := []struct {
		name, before string
		missing      bool
		after        string
		added        bool
	}{
		{"no file", "", true, line + "\n", true},
		{"empty", "", false, line + "\n", true},
		{"final newline", "a\n", false, "a\n" + line + "\n", true},
		{"no final newline", "a", false, "a\n" + line + "\n", true},
		{"CRLF", "a\r\nb\r\n", false, "a\r\nb\r\n" + line + "\r\n", true},
		{"CRLF without the last one", "a\r\nb", false, "a\r\nb\r\n" + line + "\r\n", true},
		{"already there", "a\n" + line + "\nb", false, "a\n" + line + "\nb", false},
		{"written otherwise", ".client-ai\n", false, ".client-ai\n", false},
		{"undone later", line + "\n!" + line + "\n", false, line + "\n!" + line + "\n" + line + "\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := repo(t)
			file := filepath.Join(dir, ".gitignore")
			if !tt.missing {
				write(t, dir, ".gitignore", tt.before)
			}
			for _, added := range []bool{tt.added, false} { // the second time it is there
				got, err := Ignore(ctx, dir)
				if err != nil || got != added {
					t.Errorf("Ignore = %v, %v", got, err)
				}
				if data, _ := os.ReadFile(file); string(data) != tt.after {
					t.Errorf("got %q, want %q", data, tt.after)
				}
			}
			if ok, err := Ignored(ctx, dir); !ok || err != nil {
				t.Errorf("Ignored = %v, %v", ok, err)
			}
		})
	}
}

func TestIgnoreFailures(t *testing.T) {
	dir := repo(t)
	outside := filepath.Join(t.TempDir(), "shared")
	if err := os.WriteFile(outside, []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(outside, filepath.Join(dir, ".gitignore")) == nil {
		if _, err := Ignore(ctx, dir); err == nil || !strings.Contains(err.Error(), "/.client-ai/") {
			t.Errorf("link: %v", err)
		}
		if data, _ := os.ReadFile(outside); string(data) != "a\n" {
			t.Errorf("wrote through the link: %q", data)
		}
	}

	dir = repo(t)
	if err := os.Mkdir(filepath.Join(dir, ".gitignore"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Ignore(ctx, dir); err == nil {
		t.Error("a folder was accepted")
	}

	dir = repo(t)
	write(t, dir, ".gitignore", "a\n")
	if err := os.Chmod(filepath.Join(dir, ".gitignore"), 0o400); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 0 {
		if _, err := Ignore(ctx, dir); err == nil || !strings.Contains(err.Error(), "a mano") {
			t.Errorf("read-only: %v", err)
		}
	}
}

func TestIgnoreInWorktreeAndVersioned(t *testing.T) {
	dir := repo(t)
	tree := filepath.Join(t.TempDir(), "tree")
	run(t, dir, "worktree", "add", "-q", "-b", "other", tree)
	if _, err := Ignore(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if ok, err := Ignored(ctx, tree); ok || err != nil {
		t.Errorf("the worktree without the line: %v, %v", ok, err)
	}
	if added, err := Ignore(ctx, tree); !added || err != nil {
		t.Errorf("worktree: %v, %v", added, err)
	}

	if ok, err := Versioned(ctx, dir); ok || err != nil {
		t.Errorf("Versioned = %v, %v", ok, err)
	}
	write(t, dir, ".client-ai/work/x.md", "x")
	run(t, dir, "add", "-f", ".client-ai")
	if ok, err := Versioned(ctx, dir); !ok || err != nil {
		t.Errorf("Versioned = %v, %v", ok, err)
	}
	// The line is there: a versioned document does not add it again.
	if added, err := Ignore(ctx, dir); added || err != nil {
		t.Errorf("Ignore = %v, %v", added, err)
	}
}
