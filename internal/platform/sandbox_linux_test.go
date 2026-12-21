package platform

import (
	"errors"
	"slices"
	"testing"
)

func TestSandboxLinux(t *testing.T) {
	tests := []struct {
		name        string
		present     []string
		wantOK      bool
		wantMissing []string
	}{
		{name: "both", present: []string{"bwrap", "socat"}, wantOK: true},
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
			got := Sandbox()
			if got.Available != tt.wantOK || !slices.Equal(got.Missing, tt.wantMissing) {
				t.Errorf("Sandbox() = %+v, want available %v, missing %v", got, tt.wantOK, tt.wantMissing)
			}
			if !got.Available && got.Hint == "" {
				t.Error("no hint when the sandbox is missing")
			}
		})
	}
}
