package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

// All registers every group, for the tests and for a command that serves
// everything. Commands usually compose the groups they need instead.
func All(cmd *cobra.Command, d *config.Config) {
	Server(cmd, d)
	Metrics(cmd, d)
	Tracing(cmd, d)
	Log(cmd, d)
	Database(cmd, d)
	Auth(cmd, d)
	Authz(cmd, d)
	Queue(cmd, d)
	Upload(cmd, d)
	RateLimit(cmd, d)
	Scim(cmd, d)
	Encrypt(cmd, d)
	Admin(cmd, d)
	I18n(cmd, d)
}
