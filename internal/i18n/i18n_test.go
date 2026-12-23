package i18n

import "testing"

func TestLanguage(t *testing.T) {
	t.Cleanup(func() { Set(English) })
	if got := T("yes", "sí"); got != "yes" {
		t.Errorf("before any choice: %s", got)
	}
	for lang, want := range map[string]string{Spanish: "sí", English: "yes", "": "yes", "fr": "yes"} {
		Set(Spanish) // so that what is not Spanish has to change it
		if Set(lang); T("yes", "sí") != want {
			t.Errorf("%q: %s, want %s", lang, T("yes", "sí"), want)
		}
	}
}
