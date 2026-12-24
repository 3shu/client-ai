// Package platform hides the differences between macOS, Linux and Windows.
// The rest of client-ai does not look at runtime.GOOS: every difference is
// a function here, implemented in the file of each system.
package platform

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/3shu/client-ai/internal/i18n"
)

const (
	// SecureDirPerm is used for every directory client-ai creates. Windows
	// ignores it; MkdirPrivate restricts the directory with an ACL there.
	SecureDirPerm os.FileMode = 0o700
	// SecureFilePerm is used for every file client-ai writes. On Windows
	// files inherit the ACL of their private directory.
	SecureFilePerm os.FileMode = 0o600
)

// HomeDir returns the user's home directory: $HOME on Unix and
// %USERPROFILE% on Windows. It must be absolute.
func HomeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf(i18n.T("cannot find the home directory; set HOME (or USERPROFILE on Windows): %w", "no se encuentra la carpeta personal; define HOME (o USERPROFILE en Windows): %w"), err)
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf(i18n.T("home directory %q is not an absolute path; fix HOME (or USERPROFILE on Windows)", "la carpeta personal %q no es una ruta absoluta; corrige HOME (o USERPROFILE en Windows)"), home)
	}
	return filepath.Clean(home), nil
}

// CanonicalPath cleans p and resolves its symbolic links when it exists.
// It keeps the case as written: use PathKey or SamePath to compare.
func CanonicalPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(r)
	}
	return filepath.Clean(p)
}

// PathKey returns a key that is equal for two paths naming the same
// location. macOS and Windows compare without case, always: a volume that
// distinguishes case is rare, and treating C:\Repo and c:\repo as one
// folder is the stricter choice against duplicates.
func PathKey(p string) string {
	c := CanonicalPath(p)
	if foldPathCase {
		c = strings.ToLower(c)
	}
	return c
}

// SamePath reports whether a and b name the same location.
func SamePath(a, b string) bool { return PathKey(a) == PathKey(b) }

// EnvKeyEqual reports whether two environment variable names are the same
// variable: Windows ignores case, Unix does not.
func EnvKeyEqual(a, b string) bool {
	if foldEnvCase {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// IsExecutable reports whether the file at path, described by info, is
// one the user can run: an execute bit on Unix, an extension listed in
// PATHEXT on Windows.
func IsExecutable(path string, info os.FileInfo) bool {
	if !info.Mode().IsRegular() {
		return false
	}
	return isExecutable(path, info)
}

// MkdirPrivate creates dir, whose parent must exist, so that only the
// current user can use it: 0700 on Unix, and on Windows an ACL that
// grants access only to the user, SYSTEM and Administrators and that the
// files created inside inherit.
func MkdirPrivate(dir string) error {
	if err := os.Mkdir(dir, SecureDirPerm); err != nil {
		return err
	}
	if err := restrict(dir); err != nil {
		os.Remove(dir)
		return fmt.Errorf(i18n.T("could not restrict access to %s: %w", "no se pudo restringir el acceso a %s: %w"), dir, err)
	}
	return nil
}

// Finding is an entry that other users can reach.
type Finding struct {
	Path   string
	Detail string // permissions on Unix, the account with access on Windows
}

// CheckPrivate walks root and returns every file or directory that an
// account other than the current user can access, sorted by path.
func CheckPrivate(root string) ([]Finding, error) {
	var out []Finding
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			out = append(out, Finding{Path: p, Detail: i18n.T("it cannot be read", "no se puede leer")})
			return nil
		}
		if detail, open, err := openTo(p, e); err != nil {
			out = append(out, Finding{Path: p, Detail: i18n.T("the permissions cannot be read: ", "no se pueden leer los permisos: ") + err.Error()})
		} else if open {
			out = append(out, Finding{Path: p, Detail: detail})
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}

// PrivateHint tells the user how to make root private again.
func PrivateHint(root string) string { return privateHint(root) }
