package policy

import (
	"fmt"

	"github.com/3shu/client-ai/internal/core"
	"github.com/3shu/client-ai/internal/i18n"
)

// SetLanguage adds preferences.language to an existing profile and keeps the
// rest byte by byte. If it cannot, the error says what to write by hand.
func SetLanguage(file, lang string) error {
	if err := core.AddToBlock(file, BlockPreferences, "language", lang); err != nil {
		return fmt.Errorf(i18n.T("the language could not be saved in %s: %w.\n  Add \"language: %s\" by hand inside preferences",
			"no se pudo guardar el idioma en %s: %w.\n  Añade a mano «language: %s» dentro de preferences"), file, err, lang)
	}
	return nil
}
