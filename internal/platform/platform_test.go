package platform

import (
	"testing"

	"github.com/3shu/client-ai/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestHomeDir(t *testing.T) {
	tests := []struct {
		name    string
		home    string // "" keeps the testenv home
		want    string
		wantErr bool
	}{
		{name: "testenv home", want: testenv.Home()},
		{name: "relative", home: "relative/home", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.home != "" {
				t.Setenv("HOME", tt.home)
				t.Setenv("USERPROFILE", tt.home)
			}
			got, err := HomeDir()
			if (err != nil) != tt.wantErr {
				t.Fatalf("HomeDir() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil {
				if got != tt.want {
					t.Errorf("HomeDir() = %s, want %s", got, tt.want)
				}
				testenv.AssertIsolated(t, got)
			}
		})
	}
}
