// Package locales embeds the translation catalogs of the server: de.po and the
// other target languages, and messages.pot, the template for the translation
// services, which also tells the runtime which messages exist.
package locales

import "embed"

// FS holds the *.po files and the template.
//
//go:embed *.po messages.pot
var FS embed.FS
