package cli

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/project"
)

// setLanguage writes the choice of a scope; "" is no choice.
func setLanguage(t *testing.T, paths core.Paths, scope, lang string) {
	t.Helper()
	text := "schema_version: 1\n"
	if lang != "" {
		text += "preferences:\n  language: " + lang + "\n"
	}
	writeFile(t, filepath.Join(paths.ProfilesDir(), scope+".yaml"), text)
}

var spanish = regexp.MustCompile(`(?i)[áéíóúñ¿¡«»]|\b(una|los|las|para|sesión|subagentes|ninguno)\b`)

// Each scope speaks its own language. What Claude reads is always in English
// and says which one to use, and the rule of the repository never changes.
func TestLanguageOfTheScope(t *testing.T) {
	_, paths := startHome(t)
	const task = "drop the users table"
	const repoRule = "goes in the repository in English"
	for _, tt := range []struct {
		name, personal, acme string
	}{{"only the company", "", "es"}, {"only personal", "es", "en"}, {"no choice", "", ""}} {
		t.Run(tt.name, func(t *testing.T) {
			setLanguage(t, paths, "personal", tt.personal)
			setLanguage(t, paths, "acme", tt.acme)
			for _, x := range []struct{ repo, scope, lang string }{{"mine", "personal", tt.personal}, {"api", "acme", tt.acme}} {
				reply, risk, branch := "Reply in English", "high (data deletion); up to 4 subagents", "Branch: "
				if x.lang == "es" {
					reply, risk, branch = "Reply in Spanish", "alto (borrado de datos); hasta 4 subagentes", "Rama: "
				}
				if err := os.RemoveAll(paths.MemoryDir()); err != nil { // the summary is in the language of its session
					t.Fatal(err)
				}
				commit(t, repoDir(t, paths, x.repo))
				res, inv := startIn(t, terminal(""), repoDir(t, paths, x.repo), "--task", task)
				if res.code != 0 {
					t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
				}
				s := sessionsOf(inv)[0]
				start, first := hookText(t, s.Context), hookText(t, s.Hooks[0])
				agents := s.Args[slices.Index(s.Args, "--agents")+1]
				for _, text := range []string{start, agents} {
					if !strings.Contains(text, reply) || !strings.Contains(text, repoRule) {
						t.Errorf("%s: lacks %q or the rule of the repository:\n%s", x.scope, reply, text)
					}
				}
				if n := strings.Count(agents, repoRule); n != 5 {
					t.Errorf("%d roles know the rule", n)
				}
				for _, text := range []string{start, first, agents} {
					if found := spanish.FindString(text); found != "" {
						t.Errorf("%s: %q in what Claude reads:\n%s", x.scope, found, text)
					}
				}
				if !strings.Contains(first, "high (data deletion)") {
					t.Errorf("message context: %s", first)
				}
				if found := spanish.FindString(res.out); found != "" && x.lang != "es" {
					t.Errorf("%s: %q in an English session:\n%s", x.scope, found, res.out)
				}
				if !strings.Contains(res.out, risk) {
					t.Errorf("%s: output lacks %q:\n%s", x.scope, risk, res.out)
				}
				if summary, err := lastSummary(paths, x.scope, x.repo, 0, false); err != nil || !strings.Contains(summary, branch) {
					t.Errorf("%s: summary lacks %q: %v\n%s", x.scope, branch, err, summary)
				}
			}
		})
	}
}

// Outside a scope, or if its profile cannot be read, config.yaml decides. It
// does not reach a scope that has not chosen.
func TestLanguageOutsideAScope(t *testing.T) {
	_, paths := startHome(t)
	now := func() string { return i18n.T("en", "es") }
	writeFile(t, paths.ConfigFile(), strings.Replace(readFile(t, paths.ConfigFile()), "language: es\n", "", 1))
	runCLI(t, Deps{}, "project", "list")
	if now() != "en" {
		t.Error("without a choice it is not English")
	}
	appendFile(t, paths.ConfigFile(), "language: es\n")
	if runCLI(t, Deps{}, "project", "list"); now() != "es" {
		t.Error("config.yaml does not decide outside a scope")
	}
	t.Chdir(repoDir(t, paths, "mine"))
	setLanguage(t, paths, "personal", "")
	if runCLI(t, Deps{}, "config", "show"); now() != "en" {
		t.Error("config.yaml reached a scope")
	}
	writeFile(t, filepath.Join(paths.ProfilesDir(), "personal.yaml"), "{")
	if runCLI(t, Deps{}, "config", "show"); now() != "es" {
		t.Error("config.yaml does not decide with a broken profile")
	}
}

// The context of a session that began in Spanish keeps the rule of the
// language, even if the policy is so long that it is cut.
func TestLanguageRuleIsNotCut(t *testing.T) {
	_, paths := startHome(t)
	setLanguage(t, paths, "acme", "es")
	file := filepath.Join(paths.OrganizationsDir(), "acme", "policy.yaml")
	text := "\nconventions:\n"
	for _, id := range []string{"a", "b", "c", "d"} {
		text += "  " + id + ":\n    rule: " + strings.Repeat("word ", 400) + "\n"
	}
	appendFile(t, file, text)
	res, inv := startIn(t, terminal(""), repoDir(t, paths, "api"))
	if res.code != 0 {
		t.Fatalf("exit %d\n%s%s", res.code, res.out, res.err)
	}
	if c := hookText(t, sessionsOf(inv)[0].Context); !strings.Contains(c, "Reply in Spanish") || !strings.Contains(c, "Cut:") {
		t.Errorf("context:\n%s", c)
	}
}

// The answers are accepted in both languages, whichever the question is in.
func TestAnswersInBothLanguages(t *testing.T) {
	for _, answer := range []string{"y", "yes", "s", "sí", "n", "no"} {
		want := project.ArtifactsRepository
		if answer[0] == 'n' {
			want = project.ArtifactsLocal
		}
		if got, err := askArtifacts(strings.NewReader(answer+"\n"), io.Discard); got != want || err != nil {
			t.Errorf("%s: %s, %v", answer, got, err)
		}
	}
	for answer, want := range map[string]byte{"approve": 'a', "aprobar": 'a', "reject": 'r', "rechazar": 'r', "skip": 's', "saltar": 's'} {
		if got, ended := ask3(bufio.NewReader(strings.NewReader(answer+"\n")), io.Discard); got != want || ended {
			t.Errorf("%s: %c", answer, got)
		}
	}
}
