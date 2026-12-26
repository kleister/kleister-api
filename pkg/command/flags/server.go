package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var serverTexts = map[string]string{
	"server.addr":            "Address to bind the server",
	"server.cert":            "Path to SSL cert",
	"server.docs":            "Enable OpenAPI docs",
	"server.frontend":        "Path to custom frontend files",
	"server.host":            "External access to server",
	"server.key":             "Path to SSL key",
	"server.replicas":        "Number of replicas, a hint set by the chart",
	"server.root":            "Path to access the server",
	"server.strict":          "Refuse unsafe combinations instead of only logging them",
	"server.templates":       "Path to custom template files",
	"server.trusted_proxies": "Proxies whose forwarding headers are trusted",
}

// Server registers the flags of the server section.
func Server(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "server", serverTexts)
}
