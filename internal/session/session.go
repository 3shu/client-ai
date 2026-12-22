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
	"strings"
	"time"
	"unicode/utf8"

	"github.com/3shu/client-ai/internal/core"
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
	At      time.Time `json:"at"`
}

// Summary is what is kept of a session.
type Summary struct {
	Meta
	Message string // Claude's last message
	Git     GitState
}

// SummaryFile is where the last summary of a project lives, in the memory
// folder of its scope.
func SummaryFile(paths core.Paths, scope, project string) (string, error) {
	if err := errors.Join(core.ValidateID(scope), core.ValidateID(project)); err != nil {
		return "", err
	}
	dir := filepath.Join(paths.MemoryDir(), core.PersonalScope)
	if scope != core.PersonalScope {
		dir = filepath.Join(paths.MemoryDir(), "organizations", scope)
	}
	return filepath.Join(dir, "projects", project, "last-session.md"), nil
}

const metaPrefix, metaSuffix = "<!-- client-ai ", " -->"

// Save replaces the summary of the project.
func Save(paths core.Paths, s Summary) error {
	file, err := SummaryFile(paths, s.Scope, s.Project)
	if err != nil {
		return err
	}
	meta, err := json.Marshal(s.Meta)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s%s\n\n", metaPrefix, meta, metaSuffix)
	if s.Git.Branch != "" {
		fmt.Fprintf(&b, "Rama: %s\n\n", clean(s.Git.Branch))
	}
	section(&b, "Commits de la sesión", s.Git.Commits)
	section(&b, "Archivos sin confirmar", s.Git.Files)
	if m := strings.TrimSpace(s.Message); m != "" {
		// Redact first: cutting could leave half a secret, unrecognizable.
		fmt.Fprintf(&b, "Último mensaje de Claude:\n\n%s\n", Truncate(security.Redact(m), maxMessage))
	}
	if err := mkdirPrivate(paths.Root, filepath.Dir(file)); err != nil {
		return err
	}
	return writeAtomic(file, []byte(b.String()))
}

func section(b *strings.Builder, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(b, "%s:\n", title)
	for i, l := range lines {
		if i == maxLines {
			fmt.Fprintln(b, "- … y más")
			break
		}
		fmt.Fprintf(b, "- %s\n", clean(l))
	}
	b.WriteString("\n")
}

func clean(s string) string { return Truncate(security.Redact(s), 200) }

// Load returns the text of the last summary, or "" if there is none. A
// summary of another project or scope is an error, never shown.
func Load(paths core.Paths, scope, project string) (string, error) {
	file, err := SummaryFile(paths, scope, project)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("no se puede leer el resumen anterior: %w", err)
	}
	first, body, _ := strings.Cut(string(data), "\n")
	raw, ok := strings.CutPrefix(strings.TrimSpace(first), metaPrefix)
	raw, ok2 := strings.CutSuffix(raw, metaSuffix)
	var m Meta
	if !ok || !ok2 || json.Unmarshal([]byte(raw), &m) != nil {
		return "", fmt.Errorf("el resumen %s no tiene una cabecera válida; bórralo para empezar de nuevo", file)
	}
	if m.Project != project || m.Scope != scope {
		return "", fmt.Errorf("el resumen %s es de otro proyecto o ámbito (%s, %s); no se carga", file, m.Project, m.Scope)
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
		return fmt.Errorf("%s está fuera de %s", dir, root)
	}
	p := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		p = filepath.Join(p, part)
		if err := platform.MkdirPrivate(p); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("no se pudo crear %s: %w", p, err)
		}
	}
	return nil
}

// writeAtomic leaves the old file or the new one, never half of it.
func writeAtomic(file string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(file), ".tmp-*") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), file)
	}
	if err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("no se pudo escribir %s: %w", file, err)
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

// ReadGit returns the state of root. start is the Head when the session
// began. What Git cannot answer is left empty: a summary is never worth an
// error.
func ReadGit(ctx context.Context, root, start string) GitState {
	var g GitState
	g.Branch, _ = git(ctx, root, "symbolic-ref", "--short", "--quiet", "HEAD")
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

func lines(out string, err error) []string {
	if err != nil || out == "" {
		return nil
	}
	l := strings.Split(out, "\n")
	return l[:min(len(l), maxLines+1)]
}

func git(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-C", root}, args...)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return strings.TrimRight(out.String(), "\r\n"), err
}
