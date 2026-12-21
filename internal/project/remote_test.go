package project

import "testing"

func TestNormalizeRemote(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "git@github.com:acme/x.git", want: "github.com/acme/x"},
		{in: "https://github.com/acme/x", want: "github.com/acme/x"},
		{in: "https://github.com/acme/x.git", want: "github.com/acme/x"},
		{in: "https://github.com/acme/x/", want: "github.com/acme/x"},
		{in: "ssh://git@github.com/acme/x.git", want: "github.com/acme/x"},
		{in: "ssh://git@github.com:22/acme/x.git", want: "github.com/acme/x"},
		{in: "https://user:pass@GitHub.com/acme/x.git", want: "github.com/acme/x"},
		{in: "git@gitlab.com:acme/group/sub/x.git", want: "gitlab.com/acme/group/sub/x"},
		{in: "  git@github.com:acme/x.git\n", want: "github.com/acme/x"},
		{in: "github.com:acme/x", want: "github.com/acme/x"},
		{in: "", wantErr: true},
		{in: "/srv/git/x.git", wantErr: true},
		{in: "../x", wantErr: true},
		{in: "file:///srv/git/x.git", wantErr: true},
		{in: `C:\repos\x`, wantErr: true},
		{in: "https://github.com", wantErr: true},
		{in: "git@github.com:", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := NormalizeRemote(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("NormalizeRemote(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("NormalizeRemote(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestMatchRemote(t *testing.T) {
	tests := []struct {
		pattern, remote string
		want            bool
	}{
		{"github.com/acme/*", "github.com/acme/x", true},
		{"github.com/acme/*", "github.com/acme/group/x", true},
		{"github.com/acme/*", "GitHub.com/acme/x", true},
		{"github.com/Acme/*", "github.com/ACME/x", true},
		{"github.com/acme/*", "github.com/acme-labs/x", false},
		{"github.com/acme/*", "github.com/other/x", false},
		{"github.com/acme/x", "github.com/acme/x", true},
		{"github.com/acme/x", "github.com/acme/y", false},
		{"github.com/acme/app-*", "github.com/acme/app-web", true},
		{"github.com/acme/app-*", "github.com/acme/lib", false},
	}
	for _, tt := range tests {
		if got := MatchRemote(tt.pattern, tt.remote); got != tt.want {
			t.Errorf("MatchRemote(%q, %q) = %v, want %v", tt.pattern, tt.remote, got, tt.want)
		}
	}
}

func TestStripCredentials(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://user:abc123-not-real@github.com/acme/x.git", "https://github.com/acme/x.git"},
		{"https://github.com/acme/x.git", "https://github.com/acme/x.git"},
		{"git@github.com:acme/x.git", "git@github.com:acme/x.git"},
	}
	for _, tt := range tests {
		if got := StripCredentials(tt.in); got != tt.want {
			t.Errorf("StripCredentials(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
