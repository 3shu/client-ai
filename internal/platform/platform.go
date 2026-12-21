// Package platform hides the differences between macOS, Linux and Windows.
// Week 1 only needs the home directory and file permissions; the rest of
// the interfaces arrive in week 2.
package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const (
	// SecureDirPerm is used for every directory client-ai creates.
	SecureDirPerm os.FileMode = 0o700
	// SecureFilePerm is used for every file client-ai writes.
	SecureFilePerm os.FileMode = 0o600
)

// HomeDir returns the user's home directory: $HOME on Unix and
// %USERPROFILE% on Windows. It must be absolute.
func HomeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot find the home directory; set HOME (or USERPROFILE on Windows): %w", err)
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("home directory %q is not an absolute path; fix HOME (or USERPROFILE on Windows)", home)
	}
	return filepath.Clean(home), nil
}

// IsExecutable reports whether info describes a file the user can run.
// On Unix it needs an execute bit; on Windows any regular file passes for
// now (week 2 checks extensions).
func IsExecutable(info os.FileInfo) bool {
	if !info.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}
