package command

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/kleister/kleister-api/pkg/command/common"
	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"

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
		common.Fail(err, "Failed to request health check")
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != 200 {
		slog.Error(
			"Health seems to be in bad state",
			slog.Int("code", resp.StatusCode),
		)

		os.Exit(1)
	}

	slog.Debug(
		"Health check seems to be fine",
		slog.Int("code", resp.StatusCode),
	)
}
