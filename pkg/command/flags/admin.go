package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var adminTexts = map[string]string{
	"admin.create":          "Create the bootstrap admin",
	"admin.demo":            "Create demo data",
	"admin.email":           "Initial admin email",
	"admin.emails":          "E-mails of platform admins",
	"admin.groups":          "Groups of platform admins",
	"admin.password":        "Initial admin password",
	"admin.password_policy": "Bootstrap admin password policy, initial or enforce",
	"admin.subjects":        "Subjects of platform admins",
	"admin.username":        "Initial admin username",
}

// Admin registers the flags of the admin section.
func Admin(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "admin", adminTexts)
}
