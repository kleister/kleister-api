package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

// AuthzMigrate registers the flags that describe one backend of the
// authorization migration, with the prefix from or to. The backend has the
// shape of the authz section, its defaults are the resolved ones. A backend
// with an API URL is an external OpenFGA service, any other is an embedded
// datastore.
func AuthzMigrate(cmd *cobra.Command, d *config.Config, prefix, label string) {
	a := d.Authz.Resolve(d.Database)
	flags := cmd.Flags()

	flags.String(prefix+"-driver", a.Driver, label+" datastore driver of the embedded authorization engine (sqlite3, mysql, mariadb, postgres or postgresql)")
	flags.String(prefix+"-address", a.Address, label+" datastore address of the embedded authorization engine")
	flags.String(prefix+"-port", a.Port, label+" datastore port of the embedded authorization engine")
	flags.String(prefix+"-username", a.Username, label+" datastore username of the embedded authorization engine")
	flags.String(prefix+"-password", a.Password, label+" datastore password of the embedded authorization engine")
	flags.String(prefix+"-name", a.Name, label+" datastore name of the embedded authorization engine or path for local databases")
	flags.StringToString(prefix+"-options", a.Options, label+" datastore options of the embedded authorization engine")
	flags.String(prefix+"-api", d.Authz.API, label+" API URL of an external authorization service, selects the external mode")
	flags.String(prefix+"-store", d.Authz.Store, label+" store ID of an external authorization service")
	flags.String(prefix+"-token", d.Authz.Token, label+" token of an external authorization service")
	flags.Bool(prefix+"-tls-enabled", d.Authz.TLS.Enabled, label+" enable TLS for an external authorization service")
	flags.String(prefix+"-tls-ca", d.Authz.TLS.CA, label+" CA bundle for an external authorization service")
	flags.String(prefix+"-tls-cert", d.Authz.TLS.Cert, label+" client certificate for an external authorization service")
	flags.String(prefix+"-tls-key", d.Authz.TLS.Key, label+" client key for an external authorization service")
	flags.Bool(prefix+"-tls-skip-verify", d.Authz.TLS.SkipVerify, label+" skip the TLS verification of an external authorization service")
}
