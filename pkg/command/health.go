package command

import (
	"fmt"
	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"
	"net/http"
	"os"

	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
)

var (
	healthCmd = &cobra.Command{
		Use:   "health",
		Short: "Perform health checks",
		Run:   healthAction,
		Args:  cobra.NoArgs,
	}
)

func init() {
	rootCmd.AddCommand(healthCmd)

	flags.Metrics(healthCmd, config.Defaults())
}

func healthAction(_ *cobra.Command, _ []string) {
	resp, err := http.Get(
		fmt.Sprintf(
			"http://%s/healthz",
			cfg.Metrics.Addr,
		),
	)

	if err != nil {
		log.Error().
			Err(err).
			Msg("Failed to request health check")

		os.Exit(1)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != 200 {
		log.Error().
			Int("code", resp.StatusCode).
			Msg("Health seems to be in bad state")

		os.Exit(1)
	}

	log.Debug().
		Int("code", resp.StatusCode).
		Msg("Health check seems to be fine")
}
