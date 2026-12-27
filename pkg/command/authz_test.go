package command

import (
	"testing"

	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func migrateCommand(t *testing.T, args ...string) *cobra.Command {
	t.Helper()

	cmd := &cobra.Command{Use: "migrate"}
	flags.AuthzMigrate(cmd, config.Defaults(), "from", "Source")
	flags.AuthzMigrate(cmd, config.Defaults(), "to", "Destination")
	require.NoError(t, cmd.ParseFlags(args))

	return cmd
}

func TestAuthzBackendFromFlags(t *testing.T) {
	cmd := migrateCommand(t,
		"--from-driver", "sqlite3", "--from-name", "/tmp/a.sqlite3",
		"--to-api", "http://openfga:8080", "--to-store", "01ABC", "--to-token", "base64://c2VjcmV0",
		"--to-tls-enabled",
	)

	from, err := authzConfigFromFlags(cmd, "from")
	require.NoError(t, err)
	require.Equal(t, config.AuthzModeEmbedded, from.Mode)
	require.Equal(t, "sqlite3", from.Driver)
	require.Equal(t, "/tmp/a.sqlite3", from.Name)

	to, err := authzConfigFromFlags(cmd, "to")
	require.NoError(t, err)
	require.Equal(t, config.AuthzModeExternal, to.Mode, "an API URL selects the external mode")
	require.Equal(t, "01ABC", to.Store)
	require.Equal(t, "secret", to.Token, "base64:// is resolved")
	require.True(t, to.TLS.Enabled)
}
