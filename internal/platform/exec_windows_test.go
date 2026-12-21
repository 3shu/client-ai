//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsExecutableWindows(t *testing.T) {
	t.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD")
	dir := t.TempDir()
	tests := []struct {
		name string
		dir  bool
		want bool
	}{
		{name: "claude.exe", want: true},
		{name: "claude.CMD", want: true},
		{name: "claude", want: false},
		{name: "claude.txt", want: false},
		{name: "folder.exe", dir: true, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(dir, tt.name)
			if tt.dir {
				if err := os.Mkdir(p, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(p, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if got := IsExecutable(p, info); got != tt.want {
				t.Errorf("IsExecutable(%s) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}
