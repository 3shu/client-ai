package workflow

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func head(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func freeze(t *testing.T, dir, base string, limit int) Change {
	t.Helper()
	c, err := Freeze(ctx, dir, base, []string{"**/.env"}, limit)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func has(t *testing.T, diff string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(diff, w) {
			t.Errorf("the diff lacks %q:\n%s", w, diff)
		}
	}
}

func TestFreeze(t *testing.T) {
	dir := repo(t)
	write(t, dir, "gone.txt", "old\n")
	write(t, dir, ".client-ai/work/x.md", "DOCUMENT\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", "two")
	base := head(t, dir)

	write(t, dir, "a.txt", "committed\n")
	run(t, dir, "commit", "-q", "-a", "-m", "three")
	write(t, dir, "b with space.txt", "pending\ndiff --git a/fake b/fake\n")
	write(t, dir, "sub/.ENV", "API=ENVIRONMENT\n")
	write(t, dir, "image.bin", "\x00\x01BINARY")
	// Neither can hide code from the reviewer.
	write(t, dir, ".gitattributes", "*.txt binary\n")
	run(t, dir, "config", "diff.external", "false")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	before := files(t, dir)
	c := freeze(t, dir, base, 1<<20)
	if files(t, dir) != before {
		t.Error("the repository changed")
	}
	if c.Tree != fingerprint(t, dir) {
		t.Error("the tree is not the fingerprint")
	}
	has(t, c.Diff, "+committed", "+pending", "-old", "+*.txt binary")
	for _, not := range []string{"DOCUMENT", "ENVIRONMENT", "BINARY"} {
		if strings.Contains(c.Diff, not) {
			t.Errorf("the diff contains %s", not)
		}
	}
	if c.Files != 6 || !slices.Equal(c.Secret, []string{"sub/.ENV"}) || !slices.Equal(c.Binary, []string{"image.bin"}) || c.TooLarge != nil {
		t.Errorf("%+v", c)
	}
}

func TestFreezeLimit(t *testing.T) {
	dir := repo(t)
	base := head(t, dir)
	write(t, dir, "big.txt", strings.Repeat("long line\n", 500))
	write(t, dir, "small.txt", "small\n")
	c := freeze(t, dir, base, 1000)
	if !slices.Equal(c.TooLarge, []string{"big.txt"}) || len(c.Diff) > 1000 || c.Files != 2 {
		t.Errorf("%+v", c)
	}
	has(t, c.Diff, "+small")
}

func TestFreezeWithoutCommits(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "init", "-q")
	if c := freeze(t, dir, "", 1000); c.Files != 0 || c.Diff != "" {
		t.Errorf("%+v", c)
	}
	write(t, dir, "a", "first\n")
	has(t, freeze(t, dir, "", 1000).Diff, "+first")
}

func TestBase(t *testing.T) {
	dir := repo(t)
	first := head(t, dir)
	write(t, dir, "a.txt", "two\n")
	run(t, dir, "commit", "-q", "-a", "-m", "two")
	if got, err := Base(ctx, dir, "HEAD~1"); err != nil || got != first {
		t.Errorf("%q, %v", got, err)
	}
	second := head(t, dir)
	run(t, dir, "reset", "-q", "--hard", first)
	for _, ref := range []string{second, "missing", "--all", ""} {
		if got, err := Base(ctx, dir, ref); err == nil {
			t.Errorf("%q gives %q", ref, got)
		}
	}
}
