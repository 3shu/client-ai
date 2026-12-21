//go:build !windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsExecutableUnix(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name string
		mode os.FileMode // 0 means a directory
		want bool
	}{
		{name: "claude", mode: 0o700, want: true},
		{name: "claude-readonly", mode: 0o600, want: false},
		{name: "claude.exe", mode: 0o600, want: false},
		{name: "folder", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(dir, tt.name)
			if tt.mode == 0 {
				if err := os.Mkdir(p, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(p, nil, tt.mode); err != nil {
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
