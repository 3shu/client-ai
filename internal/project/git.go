package project

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
)

// Git is what client-ai asks Git about a repository.
type Git interface {
	// TopLevel returns the root of the working tree that contains dir.
	TopLevel(ctx context.Context, dir string) (string, error)
	// RemoteURL returns the URL of origin, or "" if there is no origin.
	RemoteURL(ctx context.Context, dir string) (string, error)
	// MainWorktree returns the main working tree of the repository that
	// contains dir; it is the same directory unless dir is a linked worktree.
	MainWorktree(ctx context.Context, dir string) (string, error)
	// Version returns the output of git --version.
	Version(ctx context.Context) (string, error)
}

// ErrNotRepository means the directory is not inside a Git working tree.
var ErrNotRepository error = i18n.Error{En: "not a Git repository", Es: "no es un repositorio Git"}

// ExecGit runs the git executable found on PATH.
type ExecGit struct{}

func (ExecGit) run(ctx context.Context, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	return strings.TrimSpace(out.String()), strings.TrimSpace(errOut.String()), err
}

// TopLevel implements Git.
func (g ExecGit) TopLevel(ctx context.Context, dir string) (string, error) {
	out, stderr, err := g.run(ctx, "-C", dir, "rev-parse", "--show-toplevel")
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && strings.Contains(stderr, "not a git repository") {
			return "", ErrNotRepository
		}
		return "", fmt.Errorf(i18n.T("git rev-parse in %s: %w: %s", "git rev-parse en %s: %w: %s"), dir, err, stderr)
	}
	return filepath.Clean(filepath.FromSlash(out)), nil
}

// RemoteURL implements Git.
func (g ExecGit) RemoteURL(ctx context.Context, dir string) (string, error) {
	out, stderr, err := g.run(ctx, "-C", dir, "remote", "get-url", "origin")
	if err != nil {
		var exitErr *exec.ExitError
		// Exit status 2: no such remote.
		if errors.As(err, &exitErr) && (exitErr.ExitCode() == 2 || strings.Contains(stderr, "No such remote")) {
			return "", nil
		}
		return "", fmt.Errorf(i18n.T("git remote get-url in %s: %w: %s", "git remote get-url en %s: %w: %s"), dir, err, stderr)
	}
	return out, nil
}

// MainWorktree implements Git. Git always lists the main worktree first.
func (g ExecGit) MainWorktree(ctx context.Context, dir string) (string, error) {
	out, stderr, err := g.run(ctx, "-C", dir, "worktree", "list", "--porcelain")
	if err != nil {
		return "", fmt.Errorf(i18n.T("git worktree list in %s: %w: %s", "git worktree list en %s: %w: %s"), dir, err, stderr)
	}
	first, _, _ := strings.Cut(out, "\n")
	path, ok := strings.CutPrefix(strings.TrimSpace(first), "worktree ")
	if !ok {
		return "", fmt.Errorf(i18n.T("git worktree list in %s: unexpected answer: %q", "git worktree list en %s: respuesta inesperada: %q"), dir, first)
	}
	return filepath.Clean(filepath.FromSlash(path)), nil
}

// Version implements Git.
func (g ExecGit) Version(ctx context.Context) (string, error) {
	out, stderr, err := g.run(ctx, "--version")
	if err != nil {
		return "", fmt.Errorf("git --version: %w: %s", err, stderr)
	}
	return out, nil
}

// SuggestID turns a folder name into a project id: lowercase, with every
// run of other characters replaced by one hyphen. It returns "" when
// nothing usable remains.
func SuggestID(dir string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(filepath.Base(dir)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			hyphen = false
		} else if !hyphen && b.Len() > 0 {
			b.WriteByte('-')
			hyphen = true
		}
	}
	id := strings.TrimSuffix(b.String(), "-")
	if core.ValidateID(id) != nil {
		return ""
	}
	return id
}
