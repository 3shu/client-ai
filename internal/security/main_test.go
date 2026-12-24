package security

import (
	"os"
	"testing"

	"github.com/3shu/client-ai/internal/i18n"
)

// The tests expect the texts in Spanish.
func TestMain(m *testing.M) {
	i18n.Set(i18n.Spanish)
	os.Exit(m.Run())
}
