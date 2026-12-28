package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var authTexts = map[string]string{
	"auth.config":                      "Optional file with providers and connectors, a path, file:///path or base64://content",
	"auth.dex.development":             "Enable Dex development mode",
	"auth.dex.local_users":             "Enable Dex local password users",
	"auth.dex.storage.address":         "Address of the Dex storage",
	"auth.dex.storage.driver":          "Driver of the Dex storage, empty uses the main database",
	"auth.dex.storage.name":            "Name of the Dex storage",
	"auth.dex.storage.options":         "Options of the Dex storage connection",
	"auth.dex.storage.password":        "Password of the Dex storage",
	"auth.dex.storage.port":            "Port of the Dex storage",
	"auth.dex.storage.username":        "Username of the Dex storage",
	"auth.dex.expiry.id_tokens":        "Lifetime of an ID token of the embedded Dex, the web interface renews it (ignored with auth.mode=external)",
	"auth.dex.expiry.refresh_idle":     "A refresh token unused for this long ends the session of the embedded Dex (ignored with auth.mode=external)",
	"auth.dex.expiry.refresh_absolute": "The longest a session of the embedded Dex lives (ignored with auth.mode=external)",
	"auth.dex.theme.favicon":           "Favicon of the Dex login pages",
	"auth.dex.theme.logo":              "Logo of the Dex login pages",
	"auth.dex.theme.name":              "Theme of the Dex login pages",
	"auth.link_by":                     "Ordered attributes to link a login to a user: sub, email, username, upn",
	"auth.mode":                        "Authentication mode, embedded (Dex in process) or external (auth.providers)",
	"auth.provision":                   "User provisioning, allow or require-preprovisioned",
	"auth.token.max_lifetime":          "Longest lifetime of an access token",
}

// Auth registers the flags of the auth section.
func Auth(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "auth", authTexts)
}
