package i18n

import (
	"sync"

	"github.com/kleister/kleister-api/locales"
)

var defaultBundle = sync.OnceValues(func() (*Bundle, error) {
	return Load(locales.FS, ".")
})

// Default returns the bundle of the catalogs embedded in the binary
// (locales/*.po). It is loaded once.
func Default() (*Bundle, error) { return defaultBundle() }
