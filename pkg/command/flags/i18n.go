package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var i18nTexts = map[string]string{
	"i18n.default": "Default locale",
	"i18n.locales": "Enabled locales",
}

// I18n registers the flags of the i18n section.
func I18n(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "i18n", i18nTexts)
}
