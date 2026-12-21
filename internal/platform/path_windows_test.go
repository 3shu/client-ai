//go:build windows

package platform

import "testing"

func TestSamePathWindows(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{`C:\Repos\App`, `c:\repos\app`, true},
		{`C:/Repos/App`, `C:\Repos\App`, true},
		{`\\server\share\App`, `\\SERVER\Share\app`, true},
		{`\\server\share\App`, `\\server\other\App`, false},
		{`C:\Repos\App`, `D:\Repos\App`, false},
	}
	for _, tt := range tests {
		if got := SamePath(tt.a, tt.b); got != tt.want {
			t.Errorf("SamePath(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}
