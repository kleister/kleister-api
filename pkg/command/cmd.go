package command

import (
	"strings"

	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/version"
	"github.com/spf13/cobra"
)

var (
	rootCmd = &cobra.Command{
		Use:           "kleister-api",
		Short:         "Manage mod packs for Minecraft",
		SilenceErrors: false,
		SilenceUsage:  true,

		Version: strings.Join(
			[]string{
				version.String,
				version.Revision,
			},
			"@",
		),

		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			return setupLogger()
		},

		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
	}

	cfg *config.Config
)

func init() {
	cfg = config.Load()
	cobra.OnInitialize(setupConfig)

	rootCmd.PersistentFlags().BoolP("help", "h", false, "Show the help, so what you see now")
	rootCmd.PersistentFlags().BoolP("version", "v", false, "Print the current version of that tool")

	flags.ConfigFile(rootCmd)
	flags.Log(rootCmd, config.Defaults())
}

// Run parses the command line arguments and executes the program.
func Run() error {
	return rootCmd.Execute()
}
