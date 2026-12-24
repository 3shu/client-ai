// Package i18n chooses the language of what the user reads: English, or
// Spanish if they chose it. What Claude reads, the codes, the YAML keys and the
// commands do not go through it: they do not change. The audit log keeps the
// code of each warning and its message as the person saw it.
package i18n

import "sync/atomic"

// The values of language in config.yaml and of preferences.language.
const (
	English = "en"
	Spanish = "es"
)

// Languages are the valid ones; the first is the default.
var Languages = []string{English, Spanish}

// spanish belongs to the process because a command works in one scope.
var spanish atomic.Bool

// Set changes the language. Anything but Spanish is English.
func Set(lang string) { spanish.Store(lang == Spanish) }

// Error is a fixed error for a package variable: its text is chosen when it is
// shown, and errors.Is still recognizes it.
type Error struct{ En, Es string }

func (e Error) Error() string { return T(e.En, e.Es) }

// T returns the text in the current language. Call it when the text is shown,
// not in a package variable, which is set before the language is known.
func T(en, es string) string {
	if spanish.Load() {
		return es
	}
	return en
}
