package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var metricsTexts = map[string]string{
	"metrics.addr":  "Address to bind the metrics",
	"metrics.pprof": "Enable pprof debugging",
	"metrics.token": "Token to make metrics secure",
}

// Metrics registers the flags of the metrics section.
func Metrics(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "metrics", metricsTexts)
}
