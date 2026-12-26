package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var uploadTexts = map[string]string{
	"upload.access":    "Access key for the uploads",
	"upload.bucket":    "Bucket for the uploads",
	"upload.driver":    "Driver for the uploads",
	"upload.endpoint":  "Endpoint for the uploads",
	"upload.path":      "Path for the uploads",
	"upload.pathstyle": "Use path style for the uploads",
	"upload.perms":     "Permissions for the uploads",
	"upload.proxy":     "Proxy the uploads through the server",
	"upload.region":    "Region for the uploads",
	"upload.secret":    "Secret key for the uploads",
}

// Upload registers the flags of the upload section.
func Upload(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "upload", uploadTexts)
}
