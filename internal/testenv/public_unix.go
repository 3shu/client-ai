//go:build !windows

package testenv

import (
	"os"
	"testing"
)

// MakePublic gives other users access to path, so tests can check that
// doctor reports it: 0755 for a directory, 0644 for a file.
func MakePublic(t testing.TB, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	mode := os.FileMode(0o644)
	if info.IsDir() {
		mode = 0o755
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}
