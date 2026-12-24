package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetLanguage(t *testing.T) {
	for _, tt := range []struct{ name, before, after string }{
		{"no preferences", "schema_version: 1\n# note\n", "schema_version: 1\n# note\npreferences:\n  language: es\n"},
		{"no final newline", "schema_version: 1", "schema_version: 1\npreferences:\n  language: es\n"},
		{"with preferences", "schema_version: 1\npreferences: # mine\n    # why\n    model: opus # x\npolicy:\n  commands:\n    deny: [a]\n",
			"schema_version: 1\npreferences: # mine\n    # why\n    language: es\n    model: opus # x\npolicy:\n  commands:\n    deny: [a]\n"},
		{"Windows", "schema_version: 1\r\npreferences:\r\n  model: opus\r\n", "schema_version: 1\r\npreferences:\r\n  language: es\r\n  model: opus\r\n"},
		{"already", "schema_version: 1\npreferences:\n  language: es\n", "schema_version: 1\npreferences:\n  language: es\n"},
		{"other value", "schema_version: 1\npreferences:\n  language: en\n", ""},
		{"one line", "schema_version: 1\npreferences: {model: opus}\n", ""},
		{"end of document", "schema_version: 1\n...\n", ""},
		{"broken", "{", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "personal.yaml")
			if err := os.WriteFile(file, []byte(tt.before), 0o600); err != nil {
				t.Fatal(err)
			}
			err := SetLanguage(file, "es")
			want := tt.after
			if want == "" {
				want = tt.before
				if err == nil || !strings.Contains(err.Error(), "language: es") {
					t.Errorf("error = %v", err)
				}
			} else if err != nil {
				t.Error(err)
			}
			if got, _ := os.ReadFile(file); string(got) != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}
