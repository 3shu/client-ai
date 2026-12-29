package workflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/3shu/client-ai/internal/i18n"
	"github.com/3shu/client-ai/internal/platform"
	"github.com/3shu/client-ai/internal/security"
)

const (
	clientDir  = ".client-ai"
	ignoreLine = "/" + clientDir + "/"
)

func git(ctx context.Context, root string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", slices.Concat(security.GitOptions(), []string{"--no-optional-locks", "-C", root}, args)...)
	cmd.Env = append(os.Environ(), env...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return strings.TrimRight(out.String(), "\r\n"), nil
}

// HooksDir returns the folder of the Git hooks if the repository keeps it among
// its files, or "". Git runs them outside the sandbox.
func HooksDir(ctx context.Context, root string) string {
	// Without security.GitOptions, which would hide the answer.
	out, err := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--path-format=absolute", "--git-path", "hooks", "--absolute-git-dir").Output()
	hooks, gitDir, ok := strings.Cut(strings.ReplaceAll(strings.TrimSpace(string(out)), "\r", ""), "\n")
	if err != nil || !ok {
		return ""
	}
	inside := func(path, dir string) bool {
		rel, err := filepath.Rel(platform.PathKey(dir), platform.PathKey(path))
		return err == nil && rel != "." && filepath.IsLocal(rel)
	}
	dir := filepath.FromSlash(hooks)
	if !inside(dir, root) || inside(dir, filepath.FromSlash(gitDir)) {
		return ""
	}
	// Husky points Git to .husky/_, whose scripts run the ones of .husky.
	if parent := filepath.Dir(dir); filepath.Base(dir) == "_" && inside(parent, root) {
		return parent
	}
	return dir
}

// Fingerprint identifies the code of a working tree: the Git tree it would
// have with everything pending committed, without .client-ai. It is the same
// before and after the commit. Ignored files are not seen. It works on a copy
// of the index and a folder of objects of its own, so .git does not change.
func Fingerprint(ctx context.Context, root string) (tree string, err error) {
	err = withTree(ctx, root, func(t string, _ []string) error {
		tree = t
		return nil
	})
	return tree, err
}

// withTree calls f with the fingerprint and the environment in which Git can
// read that tree, which is gone when f returns.
func withTree(ctx context.Context, root string, f func(tree string, env []string) error) error {
	fail := func(err error) error {
		return fmt.Errorf(i18n.T("the fingerprint of the code could not be calculated: %w", "no se pudo calcular la huella del código: %w"), err)
	}
	paths, err := git(ctx, root, nil, "rev-parse", "--path-format=absolute", "--git-path", "index", "--git-path", "objects")
	if err != nil {
		return fail(err)
	}
	index, objects, ok := strings.Cut(strings.ReplaceAll(paths, "\r", ""), "\n")
	if !ok {
		return fail(fmt.Errorf(i18n.T("unexpected answer from git rev-parse: %q", "respuesta inesperada de git rev-parse: %q"), paths))
	}
	tmp, err := os.MkdirTemp("", "client-ai-tree-") // 0700
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(tmp)
	own := filepath.Join(tmp, "index")
	if err := copyIndex(index, own); err != nil {
		return fail(err)
	}
	if err := os.Mkdir(filepath.Join(tmp, "objects"), 0o700); err != nil {
		return fail(err)
	}
	env := []string{"GIT_INDEX_FILE=" + own, "GIT_OBJECT_DIRECTORY=" + filepath.Join(tmp, "objects"),
		// In quotes: the path may contain the separator of the list.
		`GIT_ALTERNATE_OBJECT_DIRECTORIES="` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(objects) + `"`}
	// These would leave files in .git.
	config := []string{"-c", "core.splitIndex=false", "-c", "core.untrackedCache=false"}
	var tree string
	for _, args := range [][]string{
		{"add", "--all", "--", "."},
		// Excluding it in add fails when it is ignored.
		{"rm", "-r", "-q", "-f", "--cached", "--ignore-unmatch", "--", clientDir},
		{"write-tree"},
	} {
		if tree, err = git(ctx, root, env, append(config[:len(config):len(config)], args...)...); err != nil {
			return fail(err)
		}
	}
	return f(tree, env)
}

// copyIndex keeps the time of the index: Git compares it with the ones of the
// files to know which could have changed in the same instant.
func copyIndex(from, to string) error {
	info, err := os.Stat(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // nothing was ever added
	}
	if err != nil {
		return err
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.WriteFile(to, data, 0o600); err != nil {
		return err
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}

// Ignored reports whether Git ignores the documents in this working tree.
func Ignored(ctx context.Context, root string) (bool, error) {
	// --no-index: a document already versioned does not hide the line.
	_, err := git(ctx, root, nil, "check-ignore", "-q", "--no-index", "--", WorkDir+"/x.md")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// Versioned reports whether Git already tracks something in .client-ai:
// ignoring it is not enough then.
func Versioned(ctx context.Context, root string) (bool, error) {
	out, err := git(ctx, root, nil, "ls-files", "--", clientDir)
	return out != "", err
}

// Ignore makes Git ignore the documents. It adds one line at the end of the
// .gitignore of the root, only if it is needed, and reports whether it did.
// This is all client-ai ever writes in a repository.
func Ignore(ctx context.Context, root string) (added bool, err error) {
	if ok, err := Ignored(ctx, root); ok || err != nil {
		return false, err
	}
	file := filepath.Join(root, ".gitignore")
	fail := func(why string) (bool, error) {
		return false, fmt.Errorf(i18n.T("%s could not be added to %s: %s.\n  Add that line by hand and try again",
			"no se pudo añadir %s a %s: %s.\n  Añade esa línea a mano y vuelve a intentarlo"), ignoreLine, file, why)
	}
	info, err := os.Lstat(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fail(err.Error())
	case !info.Mode().IsRegular():
		return fail(i18n.T("it is not a regular file", "no es un archivo normal"))
	}
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail(err.Error())
	}
	eol := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		eol = "\r\n"
	}
	text := ignoreLine + eol
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		text = eol + text
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644) // a file of the repository, not a private one
	if err != nil {
		return fail(err.Error())
	}
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Close()); err != nil {
		return fail(err.Error())
	}
	if ok, err := Ignored(ctx, root); !ok {
		return true, errors.Join(fmt.Errorf(i18n.T("%s was added to %s, but Git still does not ignore %s: check that file",
			"se añadió %s a %s, pero Git sigue sin ignorar %s: revisa ese archivo"), ignoreLine, file, clientDir), err)
	}
	return true, nil
}
