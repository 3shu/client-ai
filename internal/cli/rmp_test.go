package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRmp(t *testing.T) {
	_, paths := startHome(t)
	repo := repoDir(t, paths, "mine")
	stored := func(id string) string {
		return query(t, paths, "SELECT count(*) FROM projects WHERE id = '"+id+"'")
	}

	// Without a yes, or without a terminal, nothing changes.
	for name, d := range map[string]Deps{"no": terminal("n\n"), "enter": terminal("\n"), "end": terminal(""), "no terminal": {}} {
		res := runCLI(t, d, "rmp", "mine")
		if (res.code != 0) != (name == "no terminal") {
			t.Errorf("%s: exit %d: %s", name, res.code, res.err)
		}
		if !fileExists(projectFile(paths, "mine")) || stored("mine") != "1" {
			t.Fatalf("%s: it was removed", name)
		}
	}
	if res := runCLI(t, terminal("s\n"), "rmp", "mine"); res.code != 0 || !strings.Contains(res.out, "Quitado mine") {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	if fileExists(projectFile(paths, "mine")) || stored("mine") != "0" || stored("api") != "1" {
		t.Error("not removed, or another one was")
	}
	if !fileExists(filepath.Join(repo, ".git")) {
		t.Error("the repository was touched")
	}
	for _, id := range []string{"mine", "nope", "../config", ""} {
		if res := runCLI(t, terminal("s\n"), "rmp", id); res.code == 0 {
			t.Errorf("rmp %q: exit 0", id)
		}
	}
	if !fileExists(paths.ConfigFile()) {
		t.Error("config.yaml was removed")
	}
}

// The folder is gone, so the file has errors; or only the copy is left.
func TestRmpLeftovers(t *testing.T) {
	_, paths := startHome(t)
	if err := os.RemoveAll(repoDir(t, paths, "mine")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(projectFile(paths, "api")); err != nil {
		t.Fatal(err)
	}
	if res := runCLI(t, Deps{}, "project", "list"); !strings.Contains(res.err, "api, mine") || !strings.Contains(res.err, "client-ai rmp") {
		t.Errorf("list: %s", res.err)
	}
	for _, id := range []string{"mine", "api"} {
		if res := runCLI(t, terminal("s\n"), "rmp", id); res.code != 0 {
			t.Errorf("%s: exit %d: %s", id, res.code, res.err)
		}
	}
	if res := runCLI(t, terminal(""), "doctor"); res.code != 0 {
		t.Errorf("doctor: exit %d\n%s", res.code, res.out)
	}
}

func TestRmpNeededByAnother(t *testing.T) {
	home, paths := startHome(t)
	if res := runCLI(t, Deps{}, "project", "add", gitRepo(t, home, "web", ""), "--personal"); res.code != 0 {
		t.Fatal(res.err)
	}
	appendFile(t, projectFile(paths, "web"), "  depends_on: [mine]\n")
	if res := runCLI(t, terminal("s\n"), "rmp", "mine"); res.code == 0 || !strings.Contains(res.err, "web depende de mine") {
		t.Errorf("exit %d: %s", res.code, res.err)
	}
	if !fileExists(projectFile(paths, "mine")) {
		t.Error("it was removed")
	}
}
