package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func skill(name string) string {
	return "---\nname: " + name + "\ndescription: Rules of " + name + "\n---\nText of " + name + "\n"
}

// A session receives the skills of the catalog and of its scope, in a folder
// that lasts as long as it does.
func TestSessionSkills(t *testing.T) {
	_, paths := startHome(t)
	writeFile(t, filepath.Join(paths.SkillsDir(), "acme", "billing", "SKILL.md"), skill("billing"))
	writeFile(t, filepath.Join(paths.SkillsDir(), "acme", "broken", "SKILL.md"), "nothing")
	writeFile(t, filepath.Join(paths.SkillsDir(), "personal", "diary", "SKILL.md"), skill("diary"))
	for _, tt := range []struct{ project, own, other string }{{"api", "billing", "diary"}, {"mine", "diary", "billing"}} {
		repo := repoDir(t, paths, tt.project)
		before := snapshot(t, repo)
		t.Setenv("FAKE_CLAUDE_KEEP_PLUGIN", filepath.Join(t.TempDir(), "copy"))
		res, inv := startIn(t, terminal(""), repo)
		s := sessionsOf(inv)
		if res.code != 0 || len(s) != 1 {
			t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
		}
		i := slices.Index(s[0].Args, "--plugin-dir")
		if i < 0 {
			t.Fatalf("args = %q", s[0].Args)
		}
		if _, err := os.Stat(s[0].Args[i+1]); err == nil {
			t.Error("the plugin was not deleted")
		}
		entries, err := os.ReadDir(filepath.Join(os.Getenv("FAKE_CLAUDE_KEEP_PLUGIN"), "skills"))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		if len(names) != 8 || !slices.Contains(names, "testing") || !slices.Contains(names, tt.own) || slices.Contains(names, tt.other) {
			t.Errorf("%s gets %v", tt.project, names)
		}
		has(t, res.out, "Skills     1 de este ámbito")
		if strings.Contains(res.out, "broken") != (tt.project == "api") {
			t.Errorf("output:\n%s", res.out)
		}
		if d := diffSnapshots(before, snapshot(t, repo)); len(d) > 0 {
			t.Errorf("the repository changed: %v", d)
		}
	}

	writeFile(t, filepath.Join(paths.SkillsDir(), "acmee", "x", "SKILL.md"), skill("x"))
	res := runCLI(t, terminal(""), "doctor")
	has(t, res.out, "7 de client-ai y 2 añadidas", "broken", "acmee: no es un ámbito")
}

// The panel says how the review of the task is.
func TestStatusReview(t *testing.T) {
	paths, repo := changed(t, "Añadir un filtro")
	t.Chdir(repo)
	d := terminal("")
	var out strings.Builder
	s, err := prepareSession(t.Context(), d, &out, &out, startOptions{resume: 1})
	if err != nil {
		t.Fatal(err, out.String())
	}
	defer s.close()
	for _, r := range s.status(t.Context()) {
		if r.Label == "Revisión" {
			if r.Value != "falta la revisión" {
				t.Errorf("review = %q", r.Value)
			}
			return
		}
	}
	t.Error("no row", paths.Root)
}
