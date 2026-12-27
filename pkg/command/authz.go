package command

import (
	"fmt"
	"log/slog"

	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/command/common"
	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var (
	authzCmd = &cobra.Command{
		Use:   "authz",
		Short: "Authorization maintenance",
		Args:  cobra.NoArgs,
	}

	authzMigrateCmd = &cobra.Command{
		Use:   "migrate",
		Short: "Copy authorization tuples from one backend to another",
		Long: `Copies every relationship tuple from a source authorization backend to a
destination backend, e.g. moving from the embedded sqlite3 datastore to an
external OpenFGA service, or back again. The --from-* and --to-* flags each
describe a full backend, following the same shape as the server's own
--authz-* flags (driver/address/port/username/password/name/options for an
embedded engine, or api/store/token/tls for an external service, which is
selected by the API URL).

CAUTION: this is a one-shot copy, not a live sync. Any tuple written to the
source after this command finishes reading — e.g. a permission change made
through the running API — will not be copied. Stop the server (or otherwise
pause writes) before running this command, then point the server's own
--authz-* flags at the destination backend and restart it once the copy has
finished. The copy is idempotent, so it's safe to re-run if interrupted.`,
		Run:  authzMigrateAction,
		Args: cobra.NoArgs,
	}
)

func init() {
	rootCmd.AddCommand(authzCmd)

	authzCmd.AddCommand(authzMigrateCmd)

	bindAuthzFlags(authzMigrateCmd, "from", "Source")
	bindAuthzFlags(authzMigrateCmd, "to", "Destination")
}

func bindAuthzFlags(cmd *cobra.Command, prefix, label string) {
	flags.AuthzMigrate(cmd, config.Defaults(), prefix, label)
}

func authzConfigFromFlags(cmd *cobra.Command, prefix string) (config.Authz, error) {
	str := func(name string) string {
		value, _ := cmd.Flags().GetString(prefix + "-" + name)
		return value
	}

	boolean := func(name string) bool {
		value, _ := cmd.Flags().GetBool(prefix + "-" + name)
		return value
	}

	options, _ := cmd.Flags().GetStringToString(prefix + "-options")

	backend := config.Authz{
		Mode:     config.AuthzModeEmbedded,
		Driver:   str("driver"),
		Address:  str("address"),
		Port:     str("port"),
		Username: str("username"),
		Password: str("password"),
		Name:     str("name"),
		Options:  options,
		API:      str("api"),
		Store:    str("store"),
		Token:    str("token"),
		TLS: config.TLS{
			Enabled:    boolean("tls-enabled"),
			CA:         str("tls-ca"),
			Cert:       str("tls-cert"),
			Key:        str("tls-key"),
			SkipVerify: boolean("tls-skip-verify"),
		},
	}

	if backend.API != "" {
		backend.Mode = config.AuthzModeExternal
	}

	// Passwords and tokens accept file:// and base64:// like everywhere else.
	resolved := &config.Config{Authz: backend}

	if _, err := config.ResolveSecrets(resolved); err != nil {
		return config.Authz{}, err
	}

	return resolved.Authz, nil
}

func openAuthz(cmd *cobra.Command, prefix, label string) authz.Checker {
	backend, err := authzConfigFromFlags(cmd, prefix)

	if err != nil {
		common.Fail(err, fmt.Sprintf("Failed to read the %s authz backend", label))
	}

	checker, err := authz.New(backend)

	if err != nil {
		common.Fail(err, "Failed to open the "+label+" authz backend")
	}

	return checker
}

func authzMigrateAction(ccmd *cobra.Command, _ []string) {
	from := openAuthz(ccmd, "from", "source")
	defer func() { _ = from.Close() }()

	to := openAuthz(ccmd, "to", "destination")
	defer func() { _ = to.Close() }()

	count, err := authz.Migrate(ccmd.Context(), from, to)

	if err != nil {
		common.Fail(err, "Failed to migrate authz tuples")
	}

	slog.Info(
		"Successfully migrated authz tuples",
		slog.Int("tuples", count),
	)
}
