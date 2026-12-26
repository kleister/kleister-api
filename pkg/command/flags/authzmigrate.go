package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

// AuthzMigrate registers the flags that describe one backend of the
// authorization migration, with the prefix from or to. The backend has the
// shape of the authz section, its defaults are the resolved ones.
func AuthzMigrate(cmd *cobra.Command, d *config.Config, prefix, label string) {
	a := d.Authz.Resolve(d.Database)
	flags := cmd.Flags()

	flags.String(prefix+"-driver", a.Driver, label+" driver for the authorization engine (sqlite3, mysql, mariadb, postgres, postgresql or external)")
	flags.String(prefix+"-address", a.Address, label+" address for the embedded authorization datastore")
	flags.String(prefix+"-port", a.Port, label+" port for the embedded authorization datastore")
	flags.String(prefix+"-username", a.Username, label+" username for the embedded authorization datastore")
	flags.String(prefix+"-password", a.Password, label+" password for the embedded authorization datastore")
	flags.String(prefix+"-name", a.Name, label+" name of the authorization database or path for local databases")
	flags.StringToString(prefix+"-options", a.Options, label+" options for the embedded authorization datastore connection")
	flags.String(prefix+"-api", d.Authz.API, label+" API URL for an external authorization service")
	flags.String(prefix+"-store", d.Authz.Store, label+" store ID for an external authorization service")
	flags.String(prefix+"-token", d.Authz.Token, label+" token for an external authorization service")
}
