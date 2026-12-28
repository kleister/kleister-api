package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var databaseTexts = map[string]string{
	"database.address":  "Address for the database",
	"database.driver":   "Driver for the database",
	"database.migrate":  "Apply pending database migrations when the server starts, turn it off when a migration job does it and with more than one replica",
	"database.name":     "Name of the database or path for local databases",
	"database.options":  "Options for the database connection",
	"database.password": "Password for the database",
	"database.port":     "Port for the database",
	"database.username": "Username for the database",
}

// Database registers the flags of the database section.
func Database(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "database", databaseTexts)
}
