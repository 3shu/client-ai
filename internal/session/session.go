// Package session keeps what one Claude Code session leaves for the next:
// a summary with Claude's last message and the state of Git. It is written
// without spending tokens and without asking Claude for anything.
package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/security"
)

const (
	maxMessage = 5000 // bytes of Claude's last message
	maxLines   = 20   // commits and files listed
)

// NewID returns the id of a session. It is valid as a file name.
func NewID(now time.Time) string {
	var b [6]byte
	rand.Read(b[:]) // it never fails
	return now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

// Meta says whose summary it is. It goes in the first line of the file.
type Meta struct {
	Project string    `json:"project"`
	Scope   string    `json:"scope"`
	Session string    `json:"session"`
	Task    int64     `json:"task,omitempty"`
	At      time.Time `json:"at"`
}

// Summary is what is kept of a session.
type Summary struct {
	Meta
	Message string // Claude's last message
	Git     GitState
}

// SummaryFile is where the last summary of a task lives, or the last one of
// the project if task is 0, in the memory folder of its scope.
func SummaryFile(paths core.Paths, scope, project string, task int64) (string, error) {
	if err := errors.Join(core.ValidateID(scope), core.ValidateID(project)); err != nil {
		return "", err
	}
	dir := filepath.Join(paths.MemoryDir(), core.PersonalScope)
	if scope != core.PersonalScope {
		dir = filepath.Join(paths.MemoryDir(), "organizations", scope)
	}
	dir = filepath.Join(dir, "projects", project)
	if task != 0 {
		return filepath.Join(dir, "tasks", fmt.Sprintf("%d.md", task)), nil
	}
	return filepath.Join(dir, "last-session.md"), nil
}

const metaPrefix, metaSuffix = "<!-- client-ai ", " -->"

// Save replaces the summary of the project and, if it has one, of the task. Its
// headings are in the language of the conversation it quotes.
func Save(paths core.Paths, s Summary) error {
	meta, err := json.Marshal(s.Meta)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s%s\n\n", metaPrefix, meta, metaSuffix)
	if s.Git.Branch != "" {
		fmt.Fprintf(&b, "%s: %s\n\n", i18n.T("Branch", "Rama"), clean(s.Git.Branch))
	}
	section(&b, i18n.T("Commits of the session", "Commits de la sesión"), s.Git.Commits)
	section(&b, i18n.T("Uncommitted files", "Archivos sin confirmar"), s.Git.Files)
	if m := strings.TrimSpace(s.Message); m != "" {
		// Redact first: cutting could leave half a secret, unrecognizable.
		fmt.Fprintf(&b, "%s:\n\n%s\n", i18n.T("Last message of Claude", "Último mensaje de Claude"), Truncate(security.Redact(m), maxMessage))
	}
	for _, task := range slices.Compact([]int64{0, s.Task}) {
		file, err := SummaryFile(paths, s.Scope, s.Project, task)
		if err != nil {
			return err
		}
		if err := mkdirPrivate(paths.Root, filepath.Dir(file)); err != nil {
			return err
		}
		if err := core.ReplaceFile(file, []byte(b.String())); err != nil {
			return err
		}
	}
	return nil
}

func section(b *strings.Builder, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(b, "%s:\n", title)
	for i, l := range lines {
		if i == maxLines {
			fmt.Fprintln(b, i18n.T("- … and more", "- … y más"))
			break
		}
		fmt.Fprintf(b, "- %s\n", clean(l))
	}
	b.WriteString("\n")
}

func clean(s string) string { return Truncate(security.Redact(s), 200) }

// Load returns the text of the last summary of a task, or of the project if
// task is 0, or "" if there is none. A summary of another task, project or
// scope is an error, never shown.
func Load(paths core.Paths, scope, project string, task int64) (string, error) {
	file, err := SummaryFile(paths, scope, project, task)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf(i18n.T("the previous summary cannot be read: %w", "no se puede leer el resumen anterior: %w"), err)
	}
	first, body, _ := strings.Cut(string(data), "\n")
	raw, ok := strings.CutPrefix(strings.TrimSpace(first), metaPrefix)
	raw, ok2 := strings.CutSuffix(raw, metaSuffix)
	var m Meta
	if !ok || !ok2 || json.Unmarshal([]byte(raw), &m) != nil {
		return "", fmt.Errorf(i18n.T("the summary %s has no valid header; delete it to start again", "el resumen %s no tiene una cabecera válida; bórralo para empezar de nuevo"), file)
	}
	if m.Project != project || m.Scope != scope {
		return "", fmt.Errorf(i18n.T("the summary %s is from another project or scope (%s, %s); it is not loaded",
			"el resumen %s es de otro proyecto o ámbito (%s, %s); no se carga"), file, m.Project, m.Scope)
	}
	if task != 0 && m.Task != task {
		return "", fmt.Errorf(i18n.T("the summary %s is from another task (#%d); it is not loaded", "el resumen %s es de otra tarea (#%d); no se carga"), file, m.Task)
	}
	return strings.TrimSpace(body), nil
}

// Truncate cuts s to at most n bytes, without breaking a character.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	const mark = "…"
	n = max(n-len(mark), 0)
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + mark
}

// mkdirPrivate creates the missing directories between root and dir.
func mkdirPrivate(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf(i18n.T("%s is outside %s", "%s está fuera de %s"), dir, root)
	}
	p := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		p = filepath.Join(p, part)
		if err := platform.MkdirPrivate(p); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf(i18n.T("%s could not be created: %w", "no se pudo crear %s: %w"), p, err)
		}
	}
	return nil
}

// GitState is what Git says of the working tree.
type GitState struct {
	Branch  string
	Commits []string // new since the session began, newest first
	Files   []string // changed and not committed
}

// Head returns the current commit, or "" in a repository without commits.
func Head(ctx context.Context, root string) string {
	out, _ := git(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD")
	return out
}

// Branch returns the current branch, or "" with a detached HEAD.
func Branch(ctx context.Context, root string) string {
	out, _ := git(ctx, root, "symbolic-ref", "--short", "--quiet", "HEAD")
	return out
}

// ReadGit returns the state of root. start is the Head when the session
// began. What Git cannot answer is left empty: a summary is never worth an
// error.
func ReadGit(ctx context.Context, root, start string) GitState {
	var g GitState
	g.Branch = Branch(ctx, root)
	if Head(ctx, root) != start {
		args := []string{"log", "--oneline", "--no-decorate", fmt.Sprintf("-n%d", maxLines+1), "HEAD"}
		if start != "" {
			args = append(args, "^"+start)
		}
		g.Commits = lines(git(ctx, root, args...))
	}
	g.Files = lines(git(ctx, root, "status", "--porcelain"))
	return g
}

// Changes returns how many files are changed and not committed. A new folder
// counts as one.
func Changes(ctx context.Context, root string) (int, error) {
	out, err := git(ctx, root, "status", "--porcelain")
	if err != nil || out == "" {
		return 0, err
	}
	return strings.Count(out, "\n") + 1, nil
}

func lines(out string, err error) []string {
	if err != nil || out == "" {
		return nil
	}
	l := strings.Split(out, "\n")
	return l[:min(len(l), maxLines+1)]
}

func git(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", slices.Concat(security.GitOptions(), []string{"--no-optional-locks", "-C", root}, args)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return strings.TrimRight(out.String(), "\r\n"), err
}
