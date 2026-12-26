package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var logTexts = map[string]string{
	"log.color":  "Enable colored logging",
	"log.level":  "Set logging level",
	"log.pretty": "Enable pretty logging",
}

// Log registers the flags of the log section.
func Log(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "log", logTexts)
}
