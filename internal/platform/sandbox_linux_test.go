package platform

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSandboxLinux(t *testing.T) {
	tests := []struct {
		name        string
		present     []string
		wantOK      bool
		wantMissing []string
		restricted  bool
	}{
		{name: "both", present: []string{"bwrap", "socat"}, wantOK: true},
		{name: "AppArmor", present: []string{"bwrap", "socat"}, wantOK: true, restricted: true},
		{name: "no socat", present: []string{"bwrap"}, wantMissing: []string{"socat"}},
		{name: "none", wantMissing: []string{"bwrap", "socat"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := lookPath
			t.Cleanup(func() { lookPath = old })
			lookPath = func(p string) (string, error) {
				if slices.Contains(tt.present, p) {
					return "/usr/bin/" + p, nil
				}
				return "", errors.New("not found")
			}
			oldRestriction := restriction
			t.Cleanup(func() { restriction = oldRestriction })
			restriction = filepath.Join(t.TempDir(), "restriction")
			if tt.restricted {
				if err := os.WriteFile(restriction, []byte("1\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := Sandbox()
			if got.Available != tt.wantOK || !slices.Equal(got.Missing, tt.wantMissing) {
				t.Errorf("Sandbox() = %+v, want available %v, missing %v", got, tt.wantOK, tt.wantMissing)
			}
			if (got.Hint != "") != (!tt.wantOK || tt.restricted) {
				t.Errorf("hint = %q", got.Hint)
			}
		})
	}
}
