package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var authzTexts = map[string]string{
	"authz.address":         "Datastore address for the embedded OpenFGA",
	"authz.api":             "API URL for an external authorization service",
	"authz.driver":          "Datastore driver for the embedded OpenFGA, empty uses the main database",
	"authz.mode":            "Authorization mode, embedded or external OpenFGA",
	"authz.name":            "Datastore name for the embedded OpenFGA",
	"authz.options":         "Datastore options for the embedded OpenFGA",
	"authz.password":        "Datastore password for the embedded OpenFGA",
	"authz.port":            "Datastore port for the embedded OpenFGA",
	"authz.store":           "Store ID for an external authorization service",
	"authz.tls.ca":          "CA bundle for an external authorization service",
	"authz.tls.cert":        "Client certificate for an external authorization service",
	"authz.tls.enabled":     "Enable TLS for an external authorization service",
	"authz.tls.key":         "Client key for an external authorization service",
	"authz.tls.skip_verify": "Skip TLS verification for an external authorization service",
	"authz.token":           "Token for an external authorization service",
	"authz.username":        "Datastore username for the embedded OpenFGA",
}

// Authz registers the flags of the authz section.
func Authz(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "authz", authzTexts)
}
