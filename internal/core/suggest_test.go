package core

import "testing"

func TestSuggest(t *testing.T) {
	candidates := []string{"max_parallel_agents", "max_delegation_depth", "max_escalations"}
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"one letter missing", "max_paralel_agents", "max_parallel_agents"},
		{"swapped letters", "max_escalatoins", "max_escalations"},
		{"exact", "max_escalations", "max_escalations"},
		{"too far", "rocket", ""},
		{"short and far", "ab", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Suggest(tt.in, candidates); got != tt.want {
				t.Errorf("Suggest(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
	if got := Suggest("x", nil); got != "" {
		t.Errorf("Suggest with no candidates = %q", got)
	}
}

func TestEditDistance(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"", "", 0},
		{"abc", "", 3},
		{"kitten", "sitting", 3},
		{"política", "politica", 1},
	}
	for _, tt := range tests {
		if got := editDistance(tt.a, tt.b); got != tt.want {
			t.Errorf("editDistance(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}
