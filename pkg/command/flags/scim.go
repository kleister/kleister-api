package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var scimTexts = map[string]string{
	"scim.enabled": "Enable SCIM provisioning",
	"scim.token":   "Token for the SCIM endpoints",
}

// Scim registers the flags of the scim section.
func Scim(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "scim", scimTexts)
}
