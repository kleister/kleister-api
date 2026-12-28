package command

import (
	"os"
	"strings"

	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/version"
	"github.com/spf13/cobra"
)

// annotationLogs marks a command whose logs must not mix with its output.
const annotationLogs = "logs"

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

		PersistentPreRunE: func(ccmd *cobra.Command, _ []string) error {
			// A command that prints a result on stdout logs to stderr.
			for c := ccmd; c != nil; c = c.Parent() {
				if c.Annotations[annotationLogs] == "stderr" {
					logOut = os.Stderr
				}
			}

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
