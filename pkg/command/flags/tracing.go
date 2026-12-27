package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var tracingTexts = map[string]string{
	"tracing.endpoint":     "OTLP/HTTP endpoint of the trace collector like http://otel-collector:4318, empty exports no traces",
	"tracing.sample_ratio": "Share of new traces that is recorded, 0 to 1",
}

// Tracing registers the flags of the tracing section.
func Tracing(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "tracing", tracingTexts)
}
