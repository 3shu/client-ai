package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func layout(t *testing.T) core.Paths {
	t.Helper()
	paths, err := core.NewPaths(filepath.Join(t.TempDir(), ".client-ai"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := paths.CreateLayout(); err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestSaveAndLoad(t *testing.T) {
	paths := layout(t)
	for _, msg := range []string{"first", "Listo.\nDB_PASSWORD=hunter2hunter2 " + strings.Repeat("ñ", 9000)} {
		s := Summary{Meta: Meta{Project: "api", Scope: "acme", Session: "s1", At: time.Now()}, Message: msg,
			Git: GitState{Branch: "main", Commits: []string{"abc fix"}, Files: strings.Split(strings.Repeat(" M a.go\n", 30), "\n")}}
		if err := Save(paths, s); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Load(paths, "acme", "api", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Branch: main", "- abc fix", "a.go", "… and more", "Listo."} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "hunter2") || strings.Contains(got, "first") || len(got) > maxMessage+2000 || !utf8.ValidString(got) {
		t.Errorf("secret, old text or size (%d)", len(got))
	}
	if found, err := platform.CheckPrivate(paths.Root); err != nil || len(found) > 0 {
		t.Errorf("not private: %v %v", found, err)
	}
}

// Nothing of a scope or project reaches another, even with the file moved.
func TestLoadIsolation(t *testing.T) {
	paths := layout(t)
	if err := Save(paths, Summary{Meta: Meta{Project: "api", Scope: "acme"}, Message: "private"}); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][2]string{{"personal", "api"}, {"acme", "web"}, {"other", "api"}} {
		if got, err := Load(paths, x[0], x[1], 0); got != "" || err != nil {
			t.Errorf("%v: %q, %v", x, got, err)
		}
	}
	from, _ := SummaryFile(paths, "acme", "api", 0)
	to, _ := SummaryFile(paths, "personal", "api", 0)
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(paths, "personal", "api", 0); got != "" || err == nil {
		t.Errorf("moved summary: %q, %v", got, err)
	}
	if _, err := Load(paths, "../x", "api", 0); err == nil {
		t.Error("accepted a scope with a path")
	}
}

// Each task keeps its own summary, and the project the last of all.
func TestSummaryOfTask(t *testing.T) {
	paths := layout(t)
	for _, x := range []struct {
		task int64
		text string
	}{{1, "uno"}, {2, "dos"}, {0, "suelta"}} {
		if err := Save(paths, Summary{Meta: Meta{Project: "api", Scope: "acme", Task: x.task}, Message: x.text}); err != nil {
			t.Fatal(err)
		}
	}
	for task, want := range map[int64]string{0: "suelta", 1: "uno", 2: "dos", 3: ""} {
		got, err := Load(paths, "acme", "api", task)
		if err != nil || (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("task %d: %q, %v", task, got, err)
		}
	}
	one, _ := SummaryFile(paths, "acme", "api", 1)
	two, _ := SummaryFile(paths, "acme", "api", 2)
	if err := os.Rename(one, two); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(paths, "acme", "api", 2); got != "" || err == nil {
		t.Errorf("the summary of another task: %q, %v", got, err)
	}
}

func TestReadGit(t *testing.T) {
	repo, ctx := t.TempDir(), context.Background()
	run := func(args ...string) {
		t.Helper()
		args = append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if h := Head(ctx, repo); h != "" {
		t.Errorf("Head without commits = %q", h)
	}
	run("commit", "-q", "--allow-empty", "-m", "one")
	if g := ReadGit(ctx, repo, ""); g.Branch != "main" || len(g.Commits) != 1 {
		t.Errorf("first commit: %+v", g)
	}
	start := Head(ctx, repo)
	if g := ReadGit(ctx, repo, start); len(g.Commits) != 0 || len(g.Files) != 0 {
		t.Errorf("nothing new: %+v", g)
	}
	run("commit", "-q", "--allow-empty", "-m", "two")
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if g := ReadGit(ctx, repo, start); len(g.Commits) != 1 || !strings.HasSuffix(g.Commits[0], "two") || len(g.Files) != 1 || g.Files[0] != "?? new.txt" {
		t.Errorf("one commit and one file: %+v", g)
	}
}

func TestNewID(t *testing.T) {
	a, b := NewID(time.Now()), NewID(time.Now())
	if a == b || core.ValidateID(a) != nil {
		t.Errorf("%s %s", a, b)
	}
}
